package navmcp

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	"prereviewcal/internal/finsql"
	"prereviewcal/internal/navsync"
)

func exitCodeOf(err error) int {
	var ee exitError
	if errors.As(err, &ee) {
		return ee.code
	}
	return -1
}

func samplePlan(now time.Time) navsync.Plan {
	return navsync.Plan{
		Status:   navsync.Status{Workspace: "/repo", Database: "NAV"},
		PlanID:   planA,
		Expires:  now.Add(time.Hour),
		CanApply: true,
		Request:  navsync.Request{Mode: navsync.Import, AllEligible: true},
		Actions:  []navsync.Action{{Key: finsql.ObjectKey{Type: "Codeunit", ID: 50000}, Action: "import", Selected: true}},
	}
}

func TestApprovalBindsExactPlan(t *testing.T) {
	now := time.Now()
	store := approvalStore{dir: t.TempDir()}
	p := samplePlan(now)
	if store.allows(p, now) {
		t.Fatal("plan allowed without an approval record")
	}
	if err := store.grant(p, now); err != nil {
		t.Fatal(err)
	}
	if !store.allows(p, now) {
		t.Fatal("approved plan refused")
	}

	changedAction := samplePlan(now)
	changedAction.Actions[0].Key.ID = 50001
	changedFlag := samplePlan(now)
	changedFlag.Actions[0].Selected = false
	otherWorkspace := samplePlan(now)
	otherWorkspace.Workspace = "/other"
	otherMode := samplePlan(now)
	otherMode.Request.Mode = navsync.Export
	notApplicable := samplePlan(now)
	notApplicable.CanApply = false
	cases := map[string]navsync.Plan{
		"changed action":    changedAction,
		"changed selection": changedFlag,
		"other workspace":   otherWorkspace,
		"other mode":        otherMode,
		"not applicable":    notApplicable,
	}
	for name, plan := range cases {
		if store.allows(plan, now) {
			t.Errorf("%s: approval reused for a different plan", name)
		}
	}
	if store.allows(p, now.Add(2*time.Hour)) {
		t.Error("approval survived plan expiry")
	}
}

func TestApproveRequiresExactPhraseOnTerminal(t *testing.T) {
	now := time.Now()
	p := samplePlan(now)
	f := &fakeCore{plans: map[string]navsync.Plan{planA: p}}
	store := approvalStore{dir: t.TempDir()}
	var errb bytes.Buffer

	if code := exitCodeOf(approve(f, store, planA, strings.NewReader("APPROVE "+planA+"\n"), &errb, "enu", false)); code != ExitUsage {
		t.Fatalf("piped stdin must not approve, exit %d", code)
	}
	if store.allows(p, now) {
		t.Fatal("approval saved without a terminal")
	}

	if code := exitCodeOf(approve(f, store, planA, strings.NewReader("yes\n"), &errb, "enu", true)); code != ExitNotApproved {
		t.Fatalf("wrong phrase: exit %d", code)
	}
	if store.allows(p, now) {
		t.Fatal("approval saved for a wrong phrase")
	}

	if err := approve(f, store, planA, strings.NewReader("APPROVE "+planA+"\r\n"), &errb, "enu", true); err != nil {
		t.Fatal(err)
	}
	if !store.allows(p, now) {
		t.Fatal("approval for the typed phrase was not saved")
	}
	if !strings.Contains(errb.String(), planA) || !strings.Contains(errb.String(), "Codeunit 50000") {
		t.Fatalf("plan was not shown on stderr: %q", errb.String())
	}
}

func TestApproveRefusesPlansThatCannotRun(t *testing.T) {
	now := time.Now()
	p := samplePlan(now)
	p.CanApply = false
	f := &fakeCore{plans: map[string]navsync.Plan{planA: p}}
	store := approvalStore{dir: t.TempDir()}
	var errb bytes.Buffer
	if code := exitCodeOf(approve(f, store, planA, strings.NewReader("APPROVE "+planA+"\n"), &errb, "enu", true)); code != ExitNotApproved {
		t.Fatalf("canApply=false approved with exit %d", code)
	}
	if store.allows(p, time.Now()) {
		t.Fatal("record saved for a plan that cannot run")
	}
	if code := exitCodeOf(approve(f, store, planB, strings.NewReader("APPROVE "+planB+"\n"), &errb, "enu", true)); code != ExitUsage {
		t.Fatalf("unknown plan: exit %d", code)
	}
}
