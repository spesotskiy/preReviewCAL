package navmcp

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"prereviewcal/internal/finsql"
	"prereviewcal/internal/navsync"
)

// blockUntilCancelled holds the planning step until its request is cancelled.
// The fallback returns after a few seconds, so a missed cancellation shows up
// as a response instead of a hang.
func blockUntilCancelled(f *fakeCore) {
	f.onPlan = func(ctx context.Context) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(3 * time.Second):
			return nil
		}
	}
}

// responsesFor returns every message the server wrote with the given id.
func responsesFor(msgs []map[string]any, id any) []map[string]any {
	var out []map[string]any
	for _, m := range msgs {
		if m["id"] == id {
			out = append(out, m)
		}
	}
	return out
}

// errorCodesWithoutID returns the error code of every response without an id.
func errorCodesWithoutID(msgs []map[string]any) []float64 {
	var codes []float64
	for _, m := range msgs {
		if m["id"] == nil {
			codes = append(codes, m["error"].(map[string]any)["code"].(float64))
		}
	}
	return codes
}

func errorCode(t *testing.T, msgs []map[string]any, id string) float64 {
	t.Helper()
	rs := responsesFor(msgs, id)
	if len(rs) != 1 {
		t.Fatalf("want one response for %q, got %v", id, rs)
	}
	e, ok := rs[0]["error"].(map[string]any)
	if !ok {
		t.Fatalf("response %q is not an error: %v", id, rs[0])
	}
	return e["code"].(float64)
}

func TestCancelMatchesEscapedStringIDAtOnce(t *testing.T) {
	f := &fakeCore{}
	blockUntilCancelled(f)
	h := testHost(t, navsync.ReadOnly, f)
	msgs := session(t, h, initReq, initDone,
		call("1", "nav_plan_sync", `{"mode":"importBranch","allEligible":true}`),
		`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":"\u0031"}}`,
		`{"jsonrpc":"2.0","id":"p1","method":"ping"}`,
	)
	if rs := responsesFor(msgs, "1"); len(rs) != 0 {
		t.Fatalf("cancelled call was answered: %v", rs)
	}
	if rs := responsesFor(msgs, "p1"); len(rs) != 1 {
		t.Fatal("ping after the cancellation was not answered")
	}
}

func TestDuplicateInFlightIDIsRejected(t *testing.T) {
	f := &fakeCore{}
	blockUntilCancelled(f)
	h := testHost(t, navsync.ReadOnly, f)
	msgs := session(t, h, initReq, initDone,
		call("d", "nav_plan_sync", `{"mode":"importBranch","allEligible":true}`),
		call("d", "nav_plan_sync", `{"mode":"importBranch","allEligible":true}`),
		`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":"d"}}`,
	)
	if code := errorCode(t, msgs, "d"); code != errInvalidReq {
		t.Fatalf("duplicate in-flight id: code %v, want %d", code, errInvalidReq)
	}
}

func TestSameNumberAsStringAndIntegerAreDifferentIDs(t *testing.T) {
	h := testHost(t, navsync.ReadOnly, &fakeCore{})
	msgs := session(t, h, initReq, initDone,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"nav_get_status","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":"1","method":"tools/call","params":{"name":"nav_get_status","arguments":{}}}`,
	)
	for _, id := range []any{float64(1), "1"} {
		if rs := responsesFor(msgs, id); len(rs) != 1 || rs[0]["error"] != nil {
			t.Fatalf("id %v: %v", id, rs)
		}
	}
}

func TestInvalidRequestIDsAreRejected(t *testing.T) {
	h := testHost(t, navsync.ReadOnly, &fakeCore{})
	msgs := session(t, h, initReq, initDone,
		`{"jsonrpc":"2.0","id":true,"method":"ping"}`,
		`{"jsonrpc":"2.0","id":{},"method":"ping"}`,
		`{"jsonrpc":"2.0","id":1.5,"method":"ping"}`,
		`{"jsonrpc":"2.0","id":[1],"method":"ping"}`,
	)
	codes := errorCodesWithoutID(msgs)
	if fmt.Sprint(codes) != fmt.Sprint([]float64{errInvalidReq, errInvalidReq, errInvalidReq, errInvalidReq}) {
		t.Fatalf("invalid ids: codes %v", codes)
	}
}

func TestInvalidEnvelopesAreRejected(t *testing.T) {
	h := testHost(t, navsync.ReadOnly, &fakeCore{})
	msgs := session(t, h, initReq, initDone,
		`null`,
		`[]`,
		`"text"`,
		`1`,
		`{"id":"m","method":"ping"}`,
		`{"jsonrpc":"1.0","id":"v","method":"ping"}`,
		`{"jsonrpc":"2.0","id":"n"}`,
		`{"jsonrpc":"2.0","id":"k","result":{}}`,
	)
	codes := errorCodesWithoutID(msgs)
	if fmt.Sprint(codes) != fmt.Sprint([]float64{errInvalidReq, errInvalidReq, errInvalidReq, errInvalidReq}) {
		t.Fatalf("envelopes without id: codes %v", codes)
	}
	for _, id := range []string{"m", "v", "n"} {
		if code := errorCode(t, msgs, id); code != errInvalidReq {
			t.Fatalf("id %s: code %v", id, code)
		}
	}
	if rs := responsesFor(msgs, "k"); len(rs) != 0 {
		t.Fatalf("a response from the client was answered: %v", rs)
	}
}

func TestProgressTokenMustBeStringOrInteger(t *testing.T) {
	f := &fakeCore{}
	h := testHost(t, navsync.ReadOnly, f)
	key := finsql.ObjectKey{Type: "Codeunit", ID: 50000}
	f.onPlan = func(context.Context) error {
		h.progress(0, 2, key, "plan")
		h.progress(1, 2, key, "plan")
		return nil
	}
	progressCall := func(id, token string) string {
		return fmt.Sprintf(`{"jsonrpc":"2.0","id":%q,"method":"tools/call","params":{"name":"nav_plan_sync","arguments":{"mode":"importBranch","allEligible":true},"_meta":{"progressToken":%s}}}`, id, token)
	}
	msgs := session(t, h, initReq, initDone, progressCall("n", `null`))
	for _, m := range msgs {
		if m["method"] == "notifications/progress" {
			t.Fatalf("progress sent for a null token: %v", m)
		}
	}
	response(t, msgs, "n")

	msgs = session(t, h, initReq, initDone, progressCall("i", `7`))
	var tokens []any
	for _, m := range msgs {
		if m["method"] == "notifications/progress" {
			tokens = append(tokens, m["params"].(map[string]any)["progressToken"])
		}
	}
	if fmt.Sprint(tokens) != "[7 7]" {
		t.Fatalf("integer token progress: %v", tokens)
	}
}

func TestClientCapabilitiesMustBeAnObject(t *testing.T) {
	h := testHost(t, navsync.ReadOnly, &fakeCore{})
	base := `"io.modelcontextprotocol/protocolVersion":"2026-07-28",`
	msgs := session(t, h,
		`{"jsonrpc":"2.0","id":"a","method":"tools/list","params":{"_meta":{`+base+`"io.modelcontextprotocol/clientCapabilities":null}}}`,
		`{"jsonrpc":"2.0","id":"b","method":"tools/list","params":{"_meta":{`+base+`"io.modelcontextprotocol/clientCapabilities":5}}}`,
		`{"jsonrpc":"2.0","id":"c","method":"tools/list","params":{"_meta":{`+base+`"io.modelcontextprotocol/clientCapabilities":{}}}}`,
	)
	for _, id := range []string{"a", "b"} {
		if code := errorCode(t, msgs, id); code != errInvalidParam {
			t.Fatalf("clientCapabilities for %s: code %v", id, code)
		}
	}
	if rs := responsesFor(msgs, "c"); len(rs) != 1 || rs[0]["error"] != nil {
		t.Fatalf("an object clientCapabilities must be accepted: %v", rs)
	}
}

func TestOversizedLineIsDrainedAndReported(t *testing.T) {
	h := testHost(t, navsync.ReadOnly, &fakeCore{})
	big := `{"jsonrpc":"2.0","id":"big","method":"ping","params":{"x":"` + strings.Repeat("a", maxMessageBytes) + `"}}`
	msgs := session(t, h, initReq, initDone, big, `{"jsonrpc":"2.0","id":"after","method":"ping"}`)
	codes := errorCodesWithoutID(msgs)
	if fmt.Sprint(codes) != fmt.Sprint([]float64{errInvalidReq}) {
		t.Fatalf("oversized line: codes %v", codes)
	}
	if rs := responsesFor(msgs, "after"); len(rs) != 1 {
		t.Fatal("the session did not continue after an oversized line")
	}
}

func TestPanicInToolIsContained(t *testing.T) {
	f := &fakeCore{}
	f.onPlan = func(context.Context) error {
		if f.count("Plan:") == 1 {
			panic("boom")
		}
		return nil
	}
	h := testHost(t, navsync.ReadOnly, f)
	msgs := session(t, h, initReq, initDone,
		call("p", "nav_plan_sync", `{"mode":"importBranch","allEligible":true}`),
		call("s", "nav_get_status", `{}`),
	)
	sc, isErr := toolResult(t, msgs, "p")
	if !isErr || sc["code"] != "INTERNAL" {
		t.Fatalf("panic must become INTERNAL: %v", sc)
	}
	if _, isErr := toolResult(t, msgs, "s"); isErr {
		t.Fatal("the session stopped working after a panic")
	}
	if len(h.sem) != 0 {
		t.Fatal("operation slot was not released after a panic")
	}
}

func TestToolCallsAreBoundedInFlight(t *testing.T) {
	f := &fakeCore{}
	blockUntilCancelled(f)
	h := testHost(t, navsync.ReadOnly, f)
	lines := []string{initReq, initDone}
	for i := 0; i < maxInflight; i++ {
		lines = append(lines, call(fmt.Sprintf("c%d", i), "nav_plan_sync", `{"mode":"importBranch","allEligible":true}`))
	}
	lines = append(lines, call("extra", "nav_plan_sync", `{"mode":"importBranch","allEligible":true}`))
	for i := 0; i < maxInflight; i++ {
		lines = append(lines, fmt.Sprintf(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":"c%d"}}`, i))
	}
	msgs := session(t, h, lines...)
	if code := errorCode(t, msgs, "extra"); code != errBusy {
		t.Fatalf("call over the in-flight cap: code %v, want %d", code, errBusy)
	}
	for i := 0; i < maxInflight; i++ {
		if rs := responsesFor(msgs, fmt.Sprintf("c%d", i)); len(rs) != 0 {
			t.Fatalf("cancelled call c%d was answered", i)
		}
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("closed") }

func TestWriteFailureEndsTheSession(t *testing.T) {
	h := testHost(t, navsync.ReadOnly, &fakeCore{})
	err := serve(context.Background(), h, strings.NewReader(initReq+"\n"+initDone+"\n"+call("p", "nav_get_status", `{}`)+"\n"), failingWriter{})
	if err == nil {
		t.Fatal("a failed write must end the session with an error")
	}
}
