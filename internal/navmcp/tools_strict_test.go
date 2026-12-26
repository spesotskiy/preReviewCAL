package navmcp

import (
	"fmt"
	"strings"
	"testing"

	"prereviewcal/internal/finsql"
	"prereviewcal/internal/navsync"
)

func TestSplitLinesDropsCarriageReturns(t *testing.T) {
	cases := map[string][]string{
		"a\r\nb\r\n": {"a", "b"},
		"a\r\nb":     {"a", "b"},
		"a\nb\n":     {"a", "b"},
		"a\n":        {"a"},
		"":           nil,
	}
	for in, want := range cases {
		got := splitLines(in)
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("splitLines(%q) = %q, want %q", in, got, want)
		}
		for _, line := range got {
			if strings.Contains(line, "\r") {
				t.Errorf("splitLines(%q) kept a carriage return in %q", in, line)
			}
		}
	}
}

func TestDiffObjectRejectsSourceArgument(t *testing.T) {
	f := &fakeCore{diff: navsync.Diff{Path: "a.txt", File: "a\n"}}
	h := testHost(t, navsync.ReadOnly, f)
	msgs := session(t, h, initReq, initDone,
		call("d", "nav_diff_object", `{"type":"Codeunit","id":50000,"source":"file"}`))
	if sc, isErr := toolResult(t, msgs, "d"); !isErr || sc["code"] != "INVALID_REQUEST" {
		t.Fatalf("nav_diff_object accepted source: %v", sc)
	}
	if f.count("DiffObject") != 0 {
		t.Fatal("core was called with an undeclared argument")
	}
}

func TestPlanIDCannotBeCombinedWithSelection(t *testing.T) {
	f := &fakeCore{plans: map[string]navsync.Plan{planA: {PlanID: planA, Request: navsync.Request{Mode: navsync.Export}}}}
	h := testHost(t, navsync.Full, f)
	conflicts := []string{
		`{"planId":"` + planA + `","modified":true}`,
		`{"planId":"` + planA + `","restoreModified":true}`,
		`{"planId":"` + planA + `","resolve":[{"type":"Codeunit","id":50000}]}`,
		`{"planId":"` + planA + `","backupId":"` + planB + `"}`,
	}
	lines := []string{initReq, initDone}
	for i, args := range conflicts {
		lines = append(lines, call(fmt.Sprintf("x%d", i), "nav_plan_sync", args))
	}
	msgs := session(t, h, lines...)
	for i := range conflicts {
		id := fmt.Sprintf("x%d", i)
		if sc, isErr := toolResult(t, msgs, id); !isErr || sc["code"] != "INVALID_REQUEST" {
			t.Errorf("%s: planId combined with a new selection accepted: %v", id, sc)
		}
	}
	if f.count("GetPlan") != 0 {
		t.Fatal("a conflicting request reached the core")
	}
	msgs = session(t, h, initReq, initDone, call("ok", "nav_plan_sync", `{"planId":"`+planA+`","limit":5}`))
	if sc, isErr := toolResult(t, msgs, "ok"); isErr {
		t.Fatalf("planId with paging alone must work: %v", sc)
	}
}

func TestExplicitZeroLimitIsRejected(t *testing.T) {
	f := &fakeCore{list: navsync.Plan{Request: navsync.Request{Mode: navsync.Export}, Actions: []navsync.Action{
		{Key: finsql.ObjectKey{Type: "Codeunit", ID: 50000}, Action: "export", Code: "MATCH"},
	}}}
	h := testHost(t, navsync.ReadOnly, f)
	msgs := session(t, h, initReq, initDone,
		call("l0", "nav_list_modified", `{"limit":0}`),
		call("ld", "nav_list_modified", `{}`),
		call("h0", "nav_get_history", `{"limit":0}`),
		call("g0", "nav_get_diagnostics", `{"operationId":"`+planA+`","limit":0}`),
		call("c0", "nav_compare_branch", `{"limit":0}`),
	)
	for _, id := range []string{"l0", "h0", "g0", "c0"} {
		if sc, isErr := toolResult(t, msgs, id); !isErr || sc["code"] != "INVALID_REQUEST" {
			t.Errorf("%s: explicit limit 0 accepted: %v", id, sc)
		}
	}
	if sc, isErr := toolResult(t, msgs, "ld"); isErr || sc["total"] != float64(1) {
		t.Fatalf("omitted limit must use the default: %v", sc)
	}
	if n := f.count("List:"); n != 1 {
		t.Fatalf("core List calls %d, want only the valid one", n)
	}
	if n := f.count("Plan:"); n != 0 {
		t.Fatalf("compare_branch with limit 0 reached the core %d times", n)
	}
}

func TestMalformedCursorIsRejectedBeforeNAV(t *testing.T) {
	f := &fakeCore{}
	h := testHost(t, navsync.ReadOnly, f)
	msgs := session(t, h, initReq, initDone,
		call("a", "nav_list_branch_changes", `{"cursor":"x"}`),
		call("b", "nav_compare_branch", `{"cursor":"-1"}`),
		call("c", "nav_list_uncompiled", `{"cursor":"99999999999"}`),
	)
	for _, id := range []string{"a", "b", "c"} {
		if sc, isErr := toolResult(t, msgs, id); !isErr || sc["code"] != "INVALID_REQUEST" {
			t.Errorf("%s: bad cursor accepted: %v", id, sc)
		}
	}
	if n := f.count("List:") + f.count("Plan:"); n != 0 {
		t.Fatalf("bad cursors reached the core %d times: %v", n, f.calls)
	}
}

func TestCompileExistingApplyNeedsWriteAccess(t *testing.T) {
	f := &fakeCore{plans: map[string]navsync.Plan{planA: {PlanID: planA, CanApply: true, Request: navsync.Request{Mode: navsync.Compile}}}}
	h := testHost(t, navsync.ExportAccess, f)
	msgs := session(t, h, initReq, initDone, call("a", "nav_apply_plan", `{"planId":"`+planA+`"}`))
	if sc, isErr := toolResult(t, msgs, "a"); !isErr || sc["code"] != "ACCESS_DENIED" {
		t.Fatalf("export access applying a compile plan: %v, want ACCESS_DENIED", sc)
	}
	h = testHost(t, navsync.Full, f)
	msgs = session(t, h, initReq, initDone, call("a", "nav_apply_plan", `{"planId":"`+planA+`"}`))
	if sc, isErr := toolResult(t, msgs, "a"); !isErr || sc["code"] != "INVALID_REQUEST" {
		t.Fatalf("write access applying a compile plan: %v, want INVALID_REQUEST", sc)
	}
	if f.count("Apply") != 0 {
		t.Fatal("a compile plan was applied through nav_apply_plan")
	}
}

func TestArgumentErrorsFollowHostLanguage(t *testing.T) {
	h := testHost(t, navsync.Full, &fakeCore{})
	h.t.lang = "rus"
	msgs := session(t, h, initReq, initDone,
		call("u", "nav_get_status", `{"sql":"DROP"}`),
		call("c", "nav_plan_sync", `{"planId":"`+planA+`","mode":"importBranch"}`),
	)
	unknown, _ := toolResult(t, msgs, "u")
	msg, _ := unknown["message"].(string)
	if !strings.Contains(msg, "неизвестное поле") || strings.Contains(msg, "json:") {
		t.Fatalf("unknown field message not localized: %q", msg)
	}
	conflict, _ := toolResult(t, msgs, "c")
	msg, _ = conflict["message"].(string)
	if !strings.Contains(msg, "planId нельзя сочетать") {
		t.Fatalf("planId conflict message not localized: %q", msg)
	}
}
