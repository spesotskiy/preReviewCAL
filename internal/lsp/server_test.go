package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"prereviewcal/internal/version"
)

const waitTimeout = 10 * time.Second

type clientMessage struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  *ResponseError  `json:"error"`
}

// testClient drives a Server over io.Pipe. A pump goroutine drains server
// output so that writes from either side never deadlock.
type testClient struct {
	t    *testing.T
	w    *MessageWriter
	in   *io.PipeWriter
	msgs chan clientMessage
	exit chan int
}

func startServer(t *testing.T, configure func(*Server)) *testClient {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	srv := NewServer(outW, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if configure != nil {
		configure(srv)
	}

	c := &testClient{
		t:    t,
		w:    NewMessageWriter(inW),
		in:   inW,
		msgs: make(chan clientMessage, 64),
		exit: make(chan int, 1),
	}
	go func() {
		code := srv.Serve(inR)
		outW.Close()
		c.exit <- code
	}()
	go func() {
		defer close(c.msgs)
		r := NewMessageReader(outR)
		for {
			body, err := r.ReadMessage()
			if err != nil {
				return
			}
			var m clientMessage
			if err := json.Unmarshal(body, &m); err != nil {
				t.Errorf("server sent invalid JSON: %v", err)
				return
			}
			c.msgs <- m
		}
	}()
	t.Cleanup(func() { inW.Close() })
	return c
}

func (c *testClient) send(msg any) {
	c.t.Helper()
	if err := c.w.WriteMessage(msg); err != nil {
		c.t.Fatalf("send: %v", err)
	}
}

func (c *testClient) sendRaw(body string) {
	c.t.Helper()
	frame := fmt.Sprintf("Content-Length: %d\r\n\r\n%s", len(body), body)
	if _, err := c.in.Write([]byte(frame)); err != nil {
		c.t.Fatalf("sendRaw: %v", err)
	}
}

func (c *testClient) request(id any, method string, params any) {
	c.send(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
}

func (c *testClient) notify(method string, params any) {
	c.send(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
}

func (c *testClient) recv() clientMessage {
	c.t.Helper()
	select {
	case m, ok := <-c.msgs:
		if !ok {
			c.t.Fatal("server closed the output stream")
		}
		return m
	case <-time.After(waitTimeout):
		c.t.Fatal("timed out waiting for a server message")
	}
	return clientMessage{}
}

func (c *testClient) waitExit() int {
	c.t.Helper()
	select {
	case code := <-c.exit:
		return code
	case <-time.After(waitTimeout):
		c.t.Fatal("timed out waiting for Serve to return")
	}
	return -1
}

func (c *testClient) initialize(encodings []string) InitializeResult {
	c.t.Helper()
	caps := map[string]any{}
	if encodings != nil {
		caps["general"] = map[string]any{"positionEncodings": encodings}
	}
	c.request(1, "initialize", map[string]any{
		"clientInfo":   map[string]any{"name": "test-client"},
		"capabilities": caps,
	})
	m := c.recv()
	if m.Error != nil {
		c.t.Fatalf("initialize failed: %+v", m.Error)
	}
	var res InitializeResult
	if err := json.Unmarshal(m.Result, &res); err != nil {
		c.t.Fatalf("decode initialize result: %v", err)
	}
	return res
}

func (c *testClient) shutdown(id any) {
	c.t.Helper()
	c.request(id, "shutdown", nil)
	m := c.recv()
	if m.Error != nil || string(m.Result) != "null" {
		c.t.Fatalf("shutdown response = result %s, error %+v; want null result", m.Result, m.Error)
	}
}

func expectError(t *testing.T, m clientMessage, code int) {
	t.Helper()
	if m.Error == nil {
		t.Fatalf("expected error %d, got result %s", code, m.Result)
	}
	if m.Error.Code != code {
		t.Fatalf("error code = %d (%s), want %d", m.Error.Code, m.Error.Message, code)
	}
}

func TestLifecycle(t *testing.T) {
	tests := []struct {
		name      string
		encodings []string
		want      PositionEncoding
	}{
		{"prefers utf-8", []string{"utf-16", "utf-8"}, PositionEncodingUTF8},
		{"falls back to utf-16", []string{"utf-32", "utf-16"}, PositionEncodingUTF16},
		{"no encodings offered", nil, PositionEncodingUTF16},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := startServer(t, nil)
			res := c.initialize(tt.encodings)
			if res.Capabilities.PositionEncoding != tt.want {
				t.Fatalf("positionEncoding = %q, want %q", res.Capabilities.PositionEncoding, tt.want)
			}
			if res.ServerInfo == nil || res.ServerInfo.Name != "prereviewcal" || res.ServerInfo.Version != version.Version {
				t.Fatalf("serverInfo = %+v", res.ServerInfo)
			}
			c.notify("initialized", map[string]any{})
			c.shutdown(2)
			c.notify("exit", nil)
			if code := c.waitExit(); code != 0 {
				t.Fatalf("exit code = %d, want 0", code)
			}
		})
	}
}

func TestExitWithoutShutdownReturnsOne(t *testing.T) {
	c := startServer(t, nil)
	c.initialize([]string{"utf-8"})
	c.notify("exit", nil)
	if code := c.waitExit(); code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
}

func TestRequestBeforeInitialize(t *testing.T) {
	c := startServer(t, nil)
	c.request(1, "textDocument/hover", map[string]any{})
	expectError(t, c.recv(), CodeServerNotInitialized)

	c.request(2, "shutdown", nil)
	expectError(t, c.recv(), CodeServerNotInitialized)

	c.notify("exit", nil)
	if code := c.waitExit(); code != 1 {
		t.Fatalf("exit code = %d, want 1 (no shutdown)", code)
	}
}

func TestRequestAfterShutdown(t *testing.T) {
	c := startServer(t, nil)
	c.initialize(nil)
	c.shutdown(2)

	c.request(3, "textDocument/hover", map[string]any{})
	expectError(t, c.recv(), CodeInvalidRequest)

	c.request(4, "initialize", map[string]any{})
	expectError(t, c.recv(), CodeInvalidRequest)

	c.notify("exit", nil)
	if code := c.waitExit(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
}

func TestUnknownMethodAndNotification(t *testing.T) {
	c := startServer(t, nil)
	c.initialize(nil)

	c.request(2, "textDocument/unknown", map[string]any{})
	expectError(t, c.recv(), CodeMethodNotFound)

	c.notify("custom/unknownNotification", map[string]any{"x": 1})
	c.shutdown(3)

	c.notify("exit", nil)
	if code := c.waitExit(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
}

func TestBrokenJSONDoesNotStopServer(t *testing.T) {
	c := startServer(t, nil)
	c.initialize(nil)

	c.sendRaw("{not json")
	m := c.recv()
	expectError(t, m, CodeParseError)
	if string(m.ID) != "null" {
		t.Fatalf("parse error id = %s, want null", m.ID)
	}

	c.sendRaw(`{"jsonrpc":"2.0","id":5,"method":5}`)
	expectError(t, c.recv(), CodeInvalidRequest)

	c.sendRaw(`[{"jsonrpc":"2.0","id":6,"method":"shutdown"}]`)
	expectError(t, c.recv(), CodeInvalidRequest)

	c.shutdown(7)
	c.notify("exit", nil)
	if code := c.waitExit(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
}

func TestCancelRequest(t *testing.T) {
	ids := map[string]json.RawMessage{
		"numeric id": json.RawMessage(`7`),
		"string id":  json.RawMessage(`"req-7"`),
	}
	for name, id := range ids {
		t.Run(name, func(t *testing.T) {
			started := make(chan struct{}, 1)
			c := startServer(t, func(s *Server) {
				s.HandleRequest("test/block", func(ctx context.Context, _ json.RawMessage) (any, error) {
					started <- struct{}{}
					<-ctx.Done()
					return nil, ctx.Err()
				})
			})
			c.initialize(nil)

			c.request(id, "test/block", nil)
			select {
			case <-started:
			case <-time.After(waitTimeout):
				t.Fatal("handler did not start")
			}

			c.notify("$/cancelRequest", map[string]any{"id": id})
			m := c.recv()
			expectError(t, m, CodeRequestCancelled)
			if string(m.ID) != string(id) {
				t.Fatalf("cancelled response id = %s, want %s", m.ID, id)
			}

			c.notify("$/cancelRequest", map[string]any{"id": 999})
			c.shutdown(8)
			c.notify("exit", nil)
			if code := c.waitExit(); code != 0 {
				t.Fatalf("exit code = %d, want 0", code)
			}
		})
	}
}

func TestRequestHandlersAndNotify(t *testing.T) {
	c := startServer(t, func(s *Server) {
		s.HandleRequest("test/echo", func(_ context.Context, params json.RawMessage) (any, error) {
			return params, nil
		})
		s.HandleRequest("test/ping", func(_ context.Context, _ json.RawMessage) (any, error) {
			if err := s.Notify("test/event", map[string]int{"n": 1}); err != nil {
				return nil, err
			}
			return "pong", nil
		})
		s.HandleRequest("test/panic", func(_ context.Context, _ json.RawMessage) (any, error) {
			panic("boom")
		})
		s.HandleRequest("test/bad", func(_ context.Context, _ json.RawMessage) (any, error) {
			return nil, &ResponseError{Code: CodeInvalidParams, Message: "bad params"}
		})
	})
	c.initialize([]string{"utf-8"})

	c.request(2, "test/echo", map[string]any{"x": 1})
	m := c.recv()
	if m.Error != nil || string(m.Result) != `{"x":1}` {
		t.Fatalf("echo response = result %s, error %+v", m.Result, m.Error)
	}

	c.request(3, "test/ping", nil)
	ev := c.recv()
	if ev.Method != "test/event" || string(ev.Params) != `{"n":1}` {
		t.Fatalf("notification = %+v, want test/event before the response", ev)
	}
	m = c.recv()
	if m.Error != nil || string(m.Result) != `"pong"` {
		t.Fatalf("ping response = result %s, error %+v", m.Result, m.Error)
	}

	c.request(4, "test/panic", nil)
	expectError(t, c.recv(), CodeInternalError)

	c.request(5, "test/bad", nil)
	expectError(t, c.recv(), CodeInvalidParams)

	c.shutdown(6)
	c.notify("exit", nil)
	if code := c.waitExit(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
}

func TestInvalidFramingEndsServeWithParseError(t *testing.T) {
	c := startServer(t, nil)
	c.in.Write([]byte("Content-Length: -5\r\n\r\n"))
	expectError(t, c.recv(), CodeParseError)
	if code := c.waitExit(); code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
}

func TestEndOfInputReturnsExitCode(t *testing.T) {
	c := startServer(t, nil)
	c.initialize(nil)
	c.shutdown(2)
	c.in.Close()
	if code := c.waitExit(); code != 0 {
		t.Fatalf("exit code after EOF = %d, want 0", code)
	}
}

func TestNewServerNilLoggerAndEncodingDefault(t *testing.T) {
	var out strings.Builder
	srv := NewServer(&out, nil)
	if got := srv.PositionEncoding(); got != PositionEncodingUTF16 {
		t.Fatalf("default encoding = %q, want utf-16", got)
	}
}
