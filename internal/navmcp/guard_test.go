package navmcp

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"prereviewcal/internal/finsql"
	"prereviewcal/internal/navsync"
)

// backupFixture is a backup whose export target and DB-only restore both have
// worktree files. Only the export target may be replaced by restoreBackup.
func backupFixture(t *testing.T) (*host, *fakeCore) {
	t.Helper()
	f := &fakeCore{ops: map[string]navsync.Result{
		planB: {OperationID: planB, Mode: navsync.Export, Steps: []navsync.Step{
			{Key: finsql.ObjectKey{Type: "Codeunit", ID: 50000}, Path: "Codeunit 50000.txt", Action: "export", BackedUp: true},
			{Key: finsql.ObjectKey{Type: "Table", ID: 50001}, Path: "Table 50001.txt", Action: "restore", BackedUp: true},
		}},
	}}
	h := testHost(t, navsync.Full, f)
	for _, name := range []string{"Codeunit 50000.txt", "Table 50001.txt"} {
		if err := os.WriteFile(filepath.Join(h.t.workspace, name), []byte("local"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return h, f
}

// guardedPlan mimics navsync.Plan: every action with a path is checked with the
// host guard, and a vetoed action is not selected.
func guardedPlan(h *host, mode string, actions []navsync.Action) navsync.Plan {
	p := navsync.Plan{Request: navsync.Request{Mode: mode}}
	for _, a := range actions {
		if a.Path != "" && h.guard(filepath.Join(h.t.workspace, filepath.FromSlash(a.Path))) != nil {
			a.Code, a.Selected = "UNSAVED_DOCUMENT", false
		}
		p.CanApply = p.CanApply || a.Selected
		p.Actions = append(p.Actions, a)
	}
	return p
}

func backupActions(steps []navsync.Step) []navsync.Action {
	var out []navsync.Action
	for _, s := range steps {
		out = append(out, navsync.Action{Key: s.Key, Path: s.Path, Action: s.Action, Selected: true})
	}
	return out
}

func TestRestoreBackupVetoesOnlyExportTargets(t *testing.T) {
	h, f := backupFixture(t)
	f.onPlan = func(context.Context) error {
		f.list = guardedPlan(h, navsync.Backup, backupActions(f.ops[planB].Steps))
		return nil
	}
	msgs := session(t, h, initReq, initDone,
		call("p", "nav_plan_sync", `{"mode":"restoreBackup","backupId":"`+planB+`"}`))
	sc, isErr := toolResult(t, msgs, "p")
	if isErr {
		t.Fatalf("plan failed: %v", sc)
	}
	if sc["canApply"] != false {
		t.Fatalf("plan with a vetoed export target must not be applicable: %v", sc)
	}
	counts := sc["counts"].(map[string]any)
	if counts[codeOverwriteDenied] != float64(1) || counts["READY"] != float64(1) {
		t.Fatalf("counts %v: want one OVERWRITE_DENIED export and one READY restore", counts)
	}
	actions := sc["actions"].([]any)
	exp, rest := actions[0].(map[string]any), actions[1].(map[string]any)
	if exp["code"] != codeOverwriteDenied || rest["code"] != "" || rest["selected"] != true {
		t.Fatalf("restore must not be blocked by the export veto: export=%v restore=%v", exp, rest)
	}
}

func TestRestoreBackupWithOverwriteAllowedIsApplicable(t *testing.T) {
	h, f := backupFixture(t)
	h.t.allowOverwrite = true
	f.onPlan = func(context.Context) error {
		f.list = guardedPlan(h, navsync.Backup, backupActions(f.ops[planB].Steps))
		return nil
	}
	msgs := session(t, h, initReq, initDone,
		call("p", "nav_plan_sync", `{"mode":"restoreBackup","backupId":"`+planB+`"}`))
	sc, isErr := toolResult(t, msgs, "p")
	if isErr || sc["canApply"] != true {
		t.Fatalf("--allow-overwrite must keep the export applicable: %v", sc)
	}
	if counts := sc["counts"].(map[string]any); counts[codeOverwriteDenied] != nil {
		t.Fatalf("no target may be denied with --allow-overwrite: %v", counts)
	}
}

func TestRestoreBackupLockTimeGuardUsesExportTargets(t *testing.T) {
	h, f := backupFixture(t)
	// The saved plan does not flag the export, so the apply pre-check passes and
	// only the guard under the lock can refuse the replacement.
	f.plans = map[string]navsync.Plan{planA: {PlanID: planA, CanApply: true, Request: navsync.Request{Mode: navsync.Backup, BackupID: planB}, Actions: []navsync.Action{
		{Key: finsql.ObjectKey{Type: "Codeunit", ID: 50000}, Path: "Codeunit 50000.txt", Action: "export"},
		{Key: finsql.ObjectKey{Type: "Table", ID: 50001}, Path: "Table 50001.txt", Action: "restore", Selected: true},
	}}}
	var exportErr, restoreErr error
	f.onApply = func(context.Context) error {
		exportErr = h.guard(filepath.Join(h.t.workspace, "Codeunit 50000.txt"))
		restoreErr = h.guard(filepath.Join(h.t.workspace, "Table 50001.txt"))
		return nil
	}
	f.result = navsync.Result{OperationID: planA, Status: "succeeded", Mode: navsync.Backup}
	msgs := session(t, h, initReq, initDone, call("a", "nav_apply_plan", `{"planId":"`+planA+`"}`))
	if sc, isErr := toolResult(t, msgs, "a"); isErr || sc["status"] != "succeeded" {
		t.Fatalf("apply: %v", sc)
	}
	if exportErr != errOverwriteDenied {
		t.Fatalf("export target during apply: %v, want the overwrite veto", exportErr)
	}
	if restoreErr != nil {
		t.Fatalf("restore target during apply was vetoed: %v", restoreErr)
	}
}

func TestRestoreBackupApplyDeniesSelectedExportTarget(t *testing.T) {
	h, f := backupFixture(t)
	f.plans = map[string]navsync.Plan{planA: {PlanID: planA, CanApply: true, Request: navsync.Request{Mode: navsync.Backup, BackupID: planB}, Actions: []navsync.Action{
		{Key: finsql.ObjectKey{Type: "Codeunit", ID: 50000}, Path: "Codeunit 50000.txt", Action: "export", Selected: true},
	}}}
	msgs := session(t, h, initReq, initDone, call("a", "nav_apply_plan", `{"planId":"`+planA+`"}`))
	if sc, isErr := toolResult(t, msgs, "a"); !isErr || sc["code"] != codeOverwriteDenied {
		t.Fatalf("selected export over an existing file: %v", sc)
	}
	if f.count("Apply") != 0 {
		t.Fatal("apply ran although the export target exists")
	}
}

func TestRestoreBackupApplyMapsUnsavedToOverwriteDenied(t *testing.T) {
	h, f := backupFixture(t)
	f.plans = map[string]navsync.Plan{planA: {PlanID: planA, CanApply: true, Request: navsync.Request{Mode: navsync.Backup, BackupID: planB}}}
	f.applyErr = &navsync.Error{Code: "UNSAVED_DOCUMENT", Message: "unsaved"}
	msgs := session(t, h, initReq, initDone, call("a", "nav_apply_plan", `{"planId":"`+planA+`"}`))
	if sc, isErr := toolResult(t, msgs, "a"); !isErr || sc["code"] != codeOverwriteDenied {
		t.Fatalf("UNSAVED_DOCUMENT from a backup must be OVERWRITE_DENIED: %v", sc)
	}
}

func TestOperationRemapsUnsavedExportStepsOnly(t *testing.T) {
	op := navsync.Result{OperationID: planA, Mode: navsync.Backup, Steps: []navsync.Step{
		{Key: finsql.ObjectKey{Type: "Codeunit", ID: 50000}, Action: "export", Code: "UNSAVED_DOCUMENT"},
		{Key: finsql.ObjectKey{Type: "Table", ID: 50001}, Action: "restore", Code: "UNSAVED_DOCUMENT"},
	}}
	h := testHost(t, navsync.Full, &fakeCore{ops: map[string]navsync.Result{planA: op}})
	msgs := session(t, h, initReq, initDone, call("o", "nav_get_operation", `{"operationId":"`+planA+`"}`))
	sc, isErr := toolResult(t, msgs, "o")
	if isErr {
		t.Fatalf("operation: %v", sc)
	}
	steps := sc["steps"].([]any)
	if got := steps[0].(map[string]any)["code"]; got != codeOverwriteDenied {
		t.Fatalf("export step code %v, want OVERWRITE_DENIED", got)
	}
	if got := steps[1].(map[string]any)["code"]; got != "UNSAVED_DOCUMENT" {
		t.Fatalf("restore step code %v must keep its own code", got)
	}
}

func TestGuardVetoesOnlyListedPaths(t *testing.T) {
	h := testHost(t, navsync.Full, &fakeCore{})
	target := filepath.Join(h.t.workspace, "Codeunit 50000.txt")
	other := filepath.Join(h.t.workspace, "Table 50001.txt")
	for _, p := range []string{target, other} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	paths := h.exportPaths([]string{"Codeunit 50000.txt"})
	_ = h.withMode(navsync.Backup, paths, func() error {
		if h.guard(target) != errOverwriteDenied {
			t.Error("listed export target must be vetoed")
		}
		if err := h.guard(other); err != nil {
			t.Errorf("unlisted file vetoed: %v", err)
		}
		if err := h.guard(filepath.Join(h.t.workspace, "fresh.txt")); err != nil {
			t.Errorf("new file vetoed: %v", err)
		}
		return nil
	})
	if h.guard(target) != nil || h.guardPaths != nil {
		t.Fatal("guard scope leaked after withMode returned")
	}
	if runtime.GOOS == "windows" {
		upper := filepath.Join(h.t.workspace, "CODEUNIT 50000.TXT")
		_ = h.withMode(navsync.Backup, paths, func() error {
			if h.guard(upper) != errOverwriteDenied {
				t.Error("Windows paths must compare case-insensitively")
			}
			return nil
		})
	}
}
