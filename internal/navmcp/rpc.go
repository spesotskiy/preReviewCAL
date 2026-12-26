package navmcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"sync"

	"prereviewcal/internal/i18n"
	"prereviewcal/internal/version"
)

// legacyVersion is the initialize-based revision (MCP 2025-11-25). modernVersion
// is the stateless revision (MCP 2026-07-28), selected per request by _meta.
const (
	legacyVersion   = "2025-11-25"
	modernVersion   = "2026-07-28"
	maxMessageBytes = 1 << 20
	maxInflight     = 32
	keyVersion      = "io.modelcontextprotocol/protocolVersion"
	keyCapabilities = "io.modelcontextprotocol/clientCapabilities"
	keyServerInfo   = "io.modelcontextprotocol/serverInfo"
)

const (
	errParse        = -32700
	errInvalidReq   = -32600
	errNoMethod     = -32601
	errInvalidParam = -32602
	errBusy         = -32000
	errUnsupported  = -32022
)

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcNotification struct {
	JSONRPC string `json:"jsonrpc"`
	Method  string `json:"method"`
	Params  any    `json:"params"`
}

// inflight is a tool call that has not answered yet. cancelled is guarded by
// server.imu.
type inflight struct {
	cancel    context.CancelFunc
	cancelled bool
}

// server speaks newline-delimited JSON-RPC on stdin and stdout. Tool calls run
// in their own goroutines so that cancellation and pings are read promptly. A
// call is registered on the reader goroutine before its worker starts, so a
// cancellation that follows it at once always finds it.
type server struct {
	h    *host
	out  io.Writer
	stop context.CancelFunc

	wmu  sync.Mutex
	werr error

	imu    sync.Mutex
	active map[string]*inflight

	// Legacy session state. Only the reader goroutine touches these fields.
	inited bool
	ready  bool
}

// serve processes messages until in ends. It then waits for running tool calls
// and returns the first read or write error, if any.
func serve(ctx context.Context, h *host, in io.Reader, out io.Writer) error {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	s := &server{h: h, out: out, stop: stop, active: map[string]*inflight{}}
	h.notify = s.notify
	var wg sync.WaitGroup
	br := bufio.NewReaderSize(in, 64<<10)
	var readErr error
	for ctx.Err() == nil {
		line, tooLong, err := readLine(br, maxMessageBytes)
		if tooLong {
			s.reply(nil, nil, &rpcError{Code: errInvalidReq, Message: "message is larger than 1 MiB"})
		} else if line = bytes.TrimSpace(line); len(line) > 0 {
			s.dispatch(ctx, &wg, line)
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				readErr = err
			}
			break
		}
	}
	if readErr != nil {
		stop()
	}
	wg.Wait()
	s.wmu.Lock()
	werr := s.werr
	s.wmu.Unlock()
	if readErr != nil {
		return readErr
	}
	return werr
}

// readLine returns the next line with its terminator. A line longer than limit
// is drained without being kept, so memory stays bounded and the session goes on.
// The error is io.EOF after the last line.
func readLine(r *bufio.Reader, limit int) (line []byte, tooLong bool, err error) {
	for {
		chunk, rerr := r.ReadSlice('\n')
		if !tooLong {
			if len(line)+len(chunk) > limit {
				tooLong, line = true, nil
			} else {
				line = append(line, chunk...)
			}
		}
		if rerr == bufio.ErrBufferFull {
			continue
		}
		return line, tooLong, rerr
	}
}

// dispatch validates one message as a JSON-RPC 2.0 request or notification.
// Invalid messages are answered with -32600 and, when the id is usable, that id.
func (s *server) dispatch(ctx context.Context, wg *sync.WaitGroup, line []byte) {
	if line[0] == '[' {
		s.reply(nil, nil, &rpcError{Code: errInvalidReq, Message: "batch requests are not supported"})
		return
	}
	if line[0] != '{' {
		s.reply(nil, nil, &rpcError{Code: errInvalidReq, Message: "message must be a JSON object"})
		return
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(line, &fields); err != nil {
		s.reply(nil, nil, &rpcError{Code: errParse, Message: "parse error"})
		return
	}
	var id json.RawMessage
	key, hasID := "", false
	if rawID, ok := fields["id"]; ok {
		k, valid := canonicalID(rawID)
		if !valid {
			s.reply(nil, nil, &rpcError{Code: errInvalidReq, Message: "request id must be a string or integer"})
			return
		}
		hasID, key, id = true, k, rawID
	}
	var ver string
	if json.Unmarshal(fields["jsonrpc"], &ver) != nil || ver != "2.0" {
		s.reply(id, nil, &rpcError{Code: errInvalidReq, Message: `jsonrpc must be "2.0"`})
		return
	}
	rawMethod, hasMethod := fields["method"]
	if !hasMethod {
		_, isResult := fields["result"]
		_, isError := fields["error"]
		if isResult || isError {
			// A response to a request this server never sends. Nothing to do.
			return
		}
		s.reply(id, nil, &rpcError{Code: errInvalidReq, Message: "method is required"})
		return
	}
	var method string
	if json.Unmarshal(rawMethod, &method) != nil || method == "" {
		s.reply(id, nil, &rpcError{Code: errInvalidReq, Message: "method must be a non-empty string"})
		return
	}
	params := fields["params"]
	if !hasID {
		s.notification(method, params)
		return
	}
	s.request(ctx, wg, id, key, method, params)
}

// canonicalID maps a request id or progress token to a comparison key. Only a
// JSON string or an integer is valid. Escapes are decoded first, so "\u0031"
// and "1" name the same string id, while the number 1 is a different id.
func canonicalID(raw json.RawMessage) (string, bool) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return "", false
	}
	switch {
	case raw[0] == '"':
		var s string
		if json.Unmarshal(raw, &s) != nil {
			return "", false
		}
		return "s:" + s, true
	case raw[0] == '-' || raw[0] >= '0' && raw[0] <= '9':
		var n json.Number
		if json.Unmarshal(raw, &n) != nil {
			return "", false
		}
		i, err := strconv.ParseInt(n.String(), 10, 64)
		if err != nil {
			return "", false
		}
		return "n:" + strconv.FormatInt(i, 10), true
	}
	return "", false
}

func (s *server) notification(method string, params json.RawMessage) {
	switch method {
	case "notifications/initialized":
		s.ready = s.inited
	case "notifications/cancelled":
		var p struct {
			RequestID json.RawMessage `json:"requestId"`
		}
		if json.Unmarshal(params, &p) != nil {
			return
		}
		if key, ok := canonicalID(p.RequestID); ok {
			s.cancel(key)
		}
	}
}

func (s *server) cancel(key string) {
	s.imu.Lock()
	defer s.imu.Unlock()
	if f, ok := s.active[key]; ok {
		f.cancelled = true
		f.cancel()
	}
}

func (s *server) request(ctx context.Context, wg *sync.WaitGroup, id json.RawMessage, key, method string, params json.RawMessage) {
	switch method {
	case "initialize":
		res, rerr := s.initialize(params)
		s.reply(id, res, rerr)
	case "ping":
		s.reply(id, raw(map[string]any{}), nil)
	case "server/discover":
		s.reply(id, s.discover(), nil)
	case "tools/list":
		modern, rerr := s.era(params)
		if rerr != nil {
			s.reply(id, nil, rerr)
			return
		}
		s.reply(id, s.h.listTools(modern), nil)
	case "tools/call":
		s.toolCall(ctx, wg, id, key, params)
	default:
		s.reply(id, nil, &rpcError{Code: errNoMethod, Message: "method not found"})
	}
}

func (s *server) initialize(params json.RawMessage) (json.RawMessage, *rpcError) {
	if s.inited {
		return nil, &rpcError{Code: errInvalidReq, Message: "session is already initialized"}
	}
	var p struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	if json.Unmarshal(params, &p) != nil || p.ProtocolVersion == "" {
		return nil, &rpcError{Code: errInvalidParam, Message: "protocolVersion is required"}
	}
	// Only one legacy revision exists here, so it is always the answer. A client
	// that cannot speak it disconnects, as the lifecycle rules require.
	s.inited = true
	return raw(map[string]any{
		"protocolVersion": legacyVersion,
		"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
		"serverInfo":      serverInfo(),
		"instructions":    i18n.Format(s.h.t.lang, i18n.MsgNavMCPInstructions),
	}), nil
}

func (s *server) discover() json.RawMessage {
	return envelope(true, map[string]any{
		"supportedVersions": []string{modernVersion},
		"capabilities":      map[string]any{"tools": map[string]any{}},
		"instructions":      i18n.Format(s.h.t.lang, i18n.MsgNavMCPInstructions),
	})
}

// era selects the revision of a tools request. Per-request metadata selects the
// stateless revision; otherwise the legacy session from initialize must be ready.
func (s *server) era(params json.RawMessage) (bool, *rpcError) {
	var p struct {
		Meta map[string]json.RawMessage `json:"_meta"`
	}
	if len(params) > 0 && json.Unmarshal(params, &p) != nil {
		return false, &rpcError{Code: errInvalidParam, Message: "invalid params"}
	}
	if v, ok := p.Meta[keyVersion]; ok {
		var ver string
		if json.Unmarshal(v, &ver) != nil {
			return false, &rpcError{Code: errInvalidParam, Message: "protocolVersion must be a string"}
		}
		if ver != modernVersion {
			return false, &rpcError{Code: errUnsupported, Message: "Unsupported protocol version", Data: map[string]any{"supported": []string{modernVersion}, "requested": ver}}
		}
		if !isObject(p.Meta[keyCapabilities]) {
			return false, &rpcError{Code: errInvalidParam, Message: "clientCapabilities must be a JSON object"}
		}
		return true, nil
	}
	if !s.ready {
		return false, &rpcError{Code: errInvalidReq, Message: "session is not initialized"}
	}
	return false, nil
}

// isObject reports whether raw is a JSON object. Absent values, null and scalars are not.
func isObject(raw json.RawMessage) bool {
	t := bytes.TrimSpace(raw)
	return len(t) > 0 && t[0] == '{'
}

// toolCall validates a tools/call request and starts it. The call is registered
// here, on the reader goroutine, so that a later cancellation always finds it.
func (s *server) toolCall(ctx context.Context, wg *sync.WaitGroup, id json.RawMessage, key string, params json.RawMessage) {
	modern, rerr := s.era(params)
	if rerr != nil {
		s.reply(id, nil, rerr)
		return
	}
	var p struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
		Meta      struct {
			ProgressToken json.RawMessage `json:"progressToken"`
		} `json:"_meta"`
	}
	if json.Unmarshal(params, &p) != nil || p.Name == "" {
		s.reply(id, nil, &rpcError{Code: errInvalidParam, Message: "tool name is required"})
		return
	}
	t := s.h.find(p.Name)
	if t == nil {
		s.reply(id, nil, &rpcError{Code: errInvalidParam, Message: "Unknown tool: " + p.Name})
		return
	}
	// Only a string or an integer token can be echoed in progress notifications.
	token := p.Meta.ProgressToken
	if _, ok := canonicalID(token); !ok {
		token = nil
	}
	s.imu.Lock()
	if _, busy := s.active[key]; busy {
		s.imu.Unlock()
		s.reply(id, nil, &rpcError{Code: errInvalidReq, Message: "request id is already in flight"})
		return
	}
	if len(s.active) >= maxInflight {
		s.imu.Unlock()
		s.reply(id, nil, &rpcError{Code: errBusy, Message: "too many tool calls in progress"})
		return
	}
	rctx, cancel := context.WithCancel(ctx)
	f := &inflight{cancel: cancel}
	s.active[key] = f
	s.imu.Unlock()
	wg.Add(1)
	go func() {
		defer wg.Done()
		s.callTool(rctx, id, key, f, t, modern, p.Arguments, token)
	}()
}

func (s *server) callTool(ctx context.Context, id json.RawMessage, key string, f *inflight, t *tool, modern bool, args, token json.RawMessage) {
	result := s.safeCall(ctx, t, args, token)
	s.imu.Lock()
	delete(s.active, key)
	cancelled := f.cancelled
	s.imu.Unlock()
	f.cancel()
	// A cancelled request gets no response, as the cancellation rules require.
	if !cancelled {
		s.reply(id, envelope(modern, result), nil)
	}
}

// safeCall runs a tool and turns a panic into an INTERNAL tool failure, so that
// one faulty tool does not end the session.
func (s *server) safeCall(ctx context.Context, t *tool, args, token json.RawMessage) (result map[string]any) {
	defer func() {
		if r := recover(); r != nil {
			result = failureResult("INTERNAL", i18n.Format(s.h.t.lang, i18n.MsgNavMCPInternal))
		}
	}()
	return s.h.call(ctx, t, args, token)
}

func (s *server) reply(id, result json.RawMessage, rerr *rpcError) {
	s.write(rpcResponse{JSONRPC: "2.0", ID: id, Result: result, Error: rerr})
}

func (s *server) notify(method string, params any) {
	s.write(rpcNotification{JSONRPC: "2.0", Method: method, Params: params})
}

// write sends one message as a single line. A failed write is not retried,
// because tool calls have already run and must not be repeated. It also ends
// the session, since a client that cannot receive responses cannot be served.
func (s *server) write(v any) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	s.wmu.Lock()
	defer s.wmu.Unlock()
	if s.werr != nil {
		return
	}
	if _, err := s.out.Write(append(b, '\n')); err != nil {
		s.werr = err
		s.stop()
	}
}

func raw(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

// envelope adds the per-response protocol fields of the stateless revision.
func envelope(modern bool, v map[string]any) json.RawMessage {
	if modern {
		v["resultType"] = "complete"
		v["_meta"] = map[string]any{keyServerInfo: serverInfo()}
	}
	return raw(v)
}

func serverInfo() map[string]any {
	return map[string]any{"name": "prereviewcal-nav-sync", "version": version.Version}
}
