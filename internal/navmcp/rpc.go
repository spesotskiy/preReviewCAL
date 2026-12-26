package navmcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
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
	keyVersion      = "io.modelcontextprotocol/protocolVersion"
	keyCapabilities = "io.modelcontextprotocol/clientCapabilities"
	keyServerInfo   = "io.modelcontextprotocol/serverInfo"
)

const (
	errParse        = -32700
	errInvalidReq   = -32600
	errNoMethod     = -32601
	errInvalidParam = -32602
	errUnsupported  = -32022
)

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

type rpcMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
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

type inflight struct {
	cancel    context.CancelFunc
	cancelled bool
}

// server speaks newline-delimited JSON-RPC on stdin and stdout. Tool calls run
// in their own goroutines so that cancellation and pings are read promptly.
type server struct {
	h   *host
	out io.Writer
	wmu sync.Mutex

	imu    sync.Mutex
	active map[string]*inflight

	// Legacy session state. Only the reader goroutine touches these fields.
	inited bool
	ready  bool
}

// serve processes messages until in ends. It then waits for running tool calls
// and returns the first read error, if any.
func serve(ctx context.Context, h *host, in io.Reader, out io.Writer) error {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	s := &server{h: h, out: out, active: map[string]*inflight{}}
	h.notify = s.notify
	var wg sync.WaitGroup
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 64<<10), maxMessageBytes)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		s.dispatch(ctx, &wg, append([]byte(nil), line...))
	}
	err := sc.Err()
	if err != nil {
		stop()
	}
	wg.Wait()
	return err
}

func (s *server) dispatch(ctx context.Context, wg *sync.WaitGroup, line []byte) {
	if line[0] == '[' {
		s.reply(nil, nil, &rpcError{Code: errInvalidReq, Message: "batch requests are not supported"})
		return
	}
	var m rpcMessage
	if err := json.Unmarshal(line, &m); err != nil {
		s.reply(nil, nil, &rpcError{Code: errParse, Message: "parse error"})
		return
	}
	if m.Method == "" {
		return
	}
	if len(m.ID) == 0 {
		s.notification(m)
		return
	}
	if string(m.ID) == "null" {
		s.reply(nil, nil, &rpcError{Code: errInvalidReq, Message: "request id must not be null"})
		return
	}
	s.request(ctx, wg, m)
}

func (s *server) notification(m rpcMessage) {
	switch m.Method {
	case "notifications/initialized":
		s.ready = s.inited
	case "notifications/cancelled":
		var p struct {
			RequestID json.RawMessage `json:"requestId"`
		}
		if json.Unmarshal(m.Params, &p) == nil {
			s.cancel(string(p.RequestID))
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

func (s *server) request(ctx context.Context, wg *sync.WaitGroup, m rpcMessage) {
	switch m.Method {
	case "initialize":
		res, rerr := s.initialize(m.Params)
		s.reply(m.ID, res, rerr)
	case "ping":
		s.reply(m.ID, raw(map[string]any{}), nil)
	case "server/discover":
		s.reply(m.ID, s.discover(), nil)
	case "tools/list", "tools/call":
		modern, rerr := s.era(m.Params)
		if rerr != nil {
			s.reply(m.ID, nil, rerr)
			return
		}
		if m.Method == "tools/list" {
			s.reply(m.ID, s.h.listTools(modern), nil)
			return
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.callTool(ctx, m.ID, modern, m.Params)
		}()
	default:
		s.reply(m.ID, nil, &rpcError{Code: errNoMethod, Message: "method not found"})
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
		if _, ok := p.Meta[keyCapabilities]; !ok {
			return false, &rpcError{Code: errInvalidParam, Message: "clientCapabilities is required"}
		}
		return true, nil
	}
	if !s.ready {
		return false, &rpcError{Code: errInvalidReq, Message: "session is not initialized"}
	}
	return false, nil
}

func (s *server) callTool(ctx context.Context, id json.RawMessage, modern bool, params json.RawMessage) {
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
	rctx, cancel := context.WithCancel(ctx)
	defer cancel()
	key := string(id)
	f := &inflight{cancel: cancel}
	s.imu.Lock()
	s.active[key] = f
	s.imu.Unlock()

	result := s.h.call(rctx, t, p.Arguments, p.Meta.ProgressToken)

	s.imu.Lock()
	delete(s.active, key)
	cancelled := f.cancelled
	s.imu.Unlock()
	// A cancelled request gets no response, as the cancellation rules require.
	if !cancelled {
		s.reply(id, envelope(modern, result), nil)
	}
}

func (s *server) reply(id, result json.RawMessage, rerr *rpcError) {
	s.write(rpcResponse{JSONRPC: "2.0", ID: id, Result: result, Error: rerr})
}

func (s *server) notify(method string, params any) {
	s.write(rpcNotification{JSONRPC: "2.0", Method: method, Params: params})
}

// write sends one message as a single line. A failed write is not retried,
// because tool calls have already run and must not be repeated.
func (s *server) write(v any) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	s.wmu.Lock()
	defer s.wmu.Unlock()
	_, _ = s.out.Write(append(b, '\n'))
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
