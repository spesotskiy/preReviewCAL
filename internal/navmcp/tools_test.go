package navmcp

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"prereviewcal/internal/finsql"
	"prereviewcal/internal/navsync"
)

func TestApplyDeniesReplacingExistingFileUntilAllowed(t *testing.T) {
	plan := navsync.Plan{
		PlanID:   planA,
		CanApply: true,
		Request:  navsync.Request{Mode: navsync.Export},
		Actions:  []navsync.Action{{Key: finsql.ObjectKey{Type: "Codeunit", ID: 50000}, Action: "export", Path: "Codeunit 50000.txt", Selected: true}},
	}
	f := &fakeCore{plans: map[string]navsync.Plan{planA: plan}}
	h := testHost(t, navsync.Full, f)
	target := filepath.Join(h.t.workspace, "Codeunit 50000.txt")
	if err := os.WriteFile(target, []byte("local edit"), 0o600); err != nil {
		t.Fatal(err)
	}
	msgs := session(t, h, initReq, initDone, call("a", "nav_apply_plan", `{"planId":"`+planA+`"}`))
	sc, isErr := toolResult(t, msgs, "a")
	if !isErr || sc["code"] != codeOverwriteDenied {
		t.Fatalf("want OVERWRITE_DENIED, got %v", sc)
	}
	if f.count("Apply") != 0 {
		t.Fatal("apply ran although the overwrite was denied")
	}
	if data, _ := os.ReadFile(target); string(data) != "local edit" {
		t.Fatalf("file changed on denial: %q", data)
	}

	h.t.allowOverwrite = true
	f.result = navsync.Result{OperationID: planA, Status: "succeeded"}
	msgs = session(t, h, initReq, initDone, call("a", "nav_apply_plan", `{"planId":"`+planA+`"}`))
	if sc, isErr := toolResult(t, msgs, "a"); isErr || sc["status"] != "succeeded" {
		t.Fatalf("apply with --allow-overwrite: %v", sc)
	}
}

func TestPlanReportsOverwriteAsDenied(t *testing.T) {
	f := &fakeCore{list: navsync.Plan{
		Request: navsync.Request{Mode: navsync.Export},
		Actions: []navsync.Action{{Key: finsql.ObjectKey{Type: "Table", ID: 1}, Action: "export", Code: "UNSAVED_DOCUMENT"}},
	}}
	h := testHost(t, navsync.ExportAccess, f)
	msgs := session(t, h, initReq, initDone, call("p", "nav_plan_sync", `{"mode":"exportModified","allEligible":true}`))
	sc, isErr := toolResult(t, msgs, "p")
	if isErr || sc["counts"].(map[string]any)[codeOverwriteDenied] != float64(1) {
		t.Fatalf("plan must report OVERWRITE_DENIED: %v", sc)
	}
}

func TestApplyWithoutApprovalAsksForHuman(t *testing.T) {
	f := &fakeCore{
		plans:    map[string]navsync.Plan{planA: {PlanID: planA, Request: navsync.Request{Mode: navsync.Import}, CanApply: true}},
		applyErr: &navsync.Error{Code: "APPROVAL_REQUIRED", Message: "approval required"},
	}
	h := testHost(t, navsync.Full, f)
	msgs := session(t, h, initReq, initDone, call("a", "nav_apply_plan", `{"planId":"`+planA+`"}`))
	sc, isErr := toolResult(t, msgs, "a")
	if !isErr || sc["code"] != "APPROVAL_REQUIRED" || !strings.Contains(sc["message"].(string), "--approve-plan "+planA) {
		t.Fatalf("approval hint: %v", sc)
	}
}

func TestCoreErrorsAreMappedWithoutLeaks(t *testing.T) {
	f := &fakeCore{opErr: &navsync.Error{Code: "NOT_FOUND", Message: "not found"}}
	h := testHost(t, navsync.ReadOnly, f)
	msgs := session(t, h, initReq, initDone, call("n", "nav_get_operation", `{"operationId":"`+planA+`"}`))
	if sc, isErr := toolResult(t, msgs, "n"); !isErr || sc["code"] != "NOT_FOUND" {
		t.Fatalf("navsync error: %v", sc)
	}

	f.opErr = errors.New(`secret at C:\Users\me\.env`)
	msgs = session(t, h, initReq, initDone, call("e2", "nav_get_operation", `{"operationId":"`+planA+`"}`))
	sc, isErr := toolResult(t, msgs, "e2")
	if !isErr || sc["code"] != "INTERNAL" || strings.Contains(sc["message"].(string), "secret") {
		t.Fatalf("unexpected error leaked: %v", sc)
	}
}

func TestObjectTextIsBoundedAndSourceChecked(t *testing.T) {
	big := strings.Repeat("é", 200000)
	f := &fakeCore{diff: navsync.Diff{Path: "x.txt", File: big}}
	h := testHost(t, navsync.ReadOnly, f)
	msgs := session(t, h, initReq, initDone,
		call("o", "nav_get_object", `{"type":"Codeunit","id":50000,"source":"file"}`),
		call("b", "nav_get_object", `{"type":"Codeunit","id":50000,"source":"sql"}`),
	)
	sc, isErr := toolResult(t, msgs, "o")
	text := sc["text"].(string)
	if isErr || sc["truncated"] != true || sc["size"] != float64(len(big)) || len(text) > maxTextBytes || !utf8.ValidString(text) {
		t.Fatalf("bounded object: truncated=%v size=%v len=%d", sc["truncated"], sc["size"], len(text))
	}
	if _, isErr := toolResult(t, msgs, "b"); !isErr || f.count("DiffObject") != 1 {
		t.Fatal("unknown source must be refused before reading NAV")
	}
}

func TestDiffObjectListsChanges(t *testing.T) {
	f := &fakeCore{diff: navsync.Diff{Path: "a.txt", File: "a\nb\nc\n", DB: "a\nX\nc\n"}}
	h := testHost(t, navsync.ReadOnly, f)
	msgs := session(t, h, initReq, initDone, call("d", "nav_diff_object", `{"type":"Codeunit","id":50000}`))
	sc, isErr := toolResult(t, msgs, "d")
	changes := sc["changes"].([]any)
	if isErr || sc["added"] != float64(1) || sc["removed"] != float64(1) || len(changes) != 2 {
		t.Fatalf("diff: %v", sc)
	}
	seen := map[string]bool{}
	for _, c := range changes {
		ch := c.(map[string]any)
		seen[ch["op"].(string)+":"+ch["text"].(string)] = true
	}
	if !seen["delete:b"] || !seen["insert:X"] {
		t.Fatalf("changes %v", changes)
	}
}

func TestGuardOnlyVetoesReplacementInExportModes(t *testing.T) {
	h := testHost(t, navsync.Full, &fakeCore{})
	existing := filepath.Join(h.t.workspace, "a.txt")
	fresh := filepath.Join(h.t.workspace, "b.txt")
	if err := os.WriteFile(existing, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := h.guard(existing); err != nil {
		t.Fatal("guard outside file modes must not veto")
	}
	_ = h.withMode(navsync.Export, nil, func() error {
		if h.guard(existing) == nil {
			t.Error("export must not replace an existing file")
		}
		if err := h.guard(fresh); err != nil {
			t.Errorf("export of a new file vetoed: %v", err)
		}
		return nil
	})
	_ = h.withMode(navsync.Import, nil, func() error {
		if err := h.guard(existing); err != nil {
			t.Errorf("import reads files and must not be vetoed: %v", err)
		}
		return nil
	})
	h.t.allowOverwrite = true
	_ = h.withMode(navsync.Export, nil, func() error {
		if err := h.guard(existing); err != nil {
			t.Errorf("--allow-overwrite must lift the veto: %v", err)
		}
		return nil
	})
}

func TestPlanIDsAreStrict(t *testing.T) {
	h := testHost(t, navsync.Full, &fakeCore{})
	msgs := session(t, h, initReq, initDone,
		call("a", "nav_apply_plan", `{"planId":"../../secret"}`),
		call("b", "nav_plan_sync", `{"planId":"`+strings.ToUpper(planA)+`"}`),
		call("c", "nav_plan_sync", `{"planId":"`+planA+`","mode":"importBranch"}`),
	)
	for _, id := range []string{"a", "b", "c"} {
		if _, isErr := toolResult(t, msgs, id); !isErr {
			t.Errorf("call %s with a malformed selection was accepted", id)
		}
	}
	if h.core.(*fakeCore).count("GetPlan") != 0 {
		t.Fatal("malformed plan id reached the core")
	}
}
