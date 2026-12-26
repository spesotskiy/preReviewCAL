package navmcp

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"prereviewcal/internal/finsql"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/navsync"
)

// sleepingReader delays the phrase, as a person typing after the deadline would.
type sleepingReader struct {
	r     io.Reader
	delay time.Duration
}

func (s sleepingReader) Read(p []byte) (int, error) {
	time.Sleep(s.delay)
	return s.r.Read(p)
}

func TestApprovalRechecksExpiryAfterPrompt(t *testing.T) {
	now := time.Now()
	p := samplePlan(now)
	p.Expires = now.Add(200 * time.Millisecond)
	f := &fakeCore{plans: map[string]navsync.Plan{planA: p}}
	store := approvalStore{dir: t.TempDir()}
	var errb bytes.Buffer
	in := sleepingReader{r: strings.NewReader("APPROVE " + planA + "\n"), delay: 300 * time.Millisecond}
	if code := exitCodeOf(approve(f, store, planA, in, &errb, "enu", true)); code != ExitNotApproved {
		t.Fatalf("approval after the deadline: exit %d, want %d", code, ExitNotApproved)
	}
	if store.allows(p, time.Now()) {
		t.Fatal("approval saved after the plan expired")
	}
}

func TestApprovalRefusesExecutedPlan(t *testing.T) {
	now := time.Now()
	p := samplePlan(now)
	f := &fakeCore{
		plans: map[string]navsync.Plan{planA: p},
		ops:   map[string]navsync.Result{planA: {OperationID: planA, PlanID: planA, Status: "succeeded"}},
	}
	store := approvalStore{dir: t.TempDir()}
	var errb bytes.Buffer
	err := approve(f, store, planA, strings.NewReader("APPROVE "+planA+"\n"), &errb, "enu", true)
	if code := exitCodeOf(err); code != ExitNotApproved {
		t.Fatalf("executed plan: exit %d, want %d", code, ExitNotApproved)
	}
	if err.Error() != i18n.Format("enu", i18n.MsgNavMCPApproveExecuted) {
		t.Fatalf("executed plan refusal: %q", err.Error())
	}
	if store.allows(p, now) {
		t.Fatal("approval saved for an executed plan")
	}
}

func TestPrintPlanShowsReviewFieldsAndEscapesControls(t *testing.T) {
	now := time.Now()
	p := samplePlan(now)
	p.Request.BackupID = planB
	p.Request.Resolve = []finsql.ObjectKey{{Type: "Codeunit", ID: 50000}}
	p.Actions = []navsync.Action{
		{Key: finsql.ObjectKey{Type: "Codeunit", ID: 50000}, Name: "Evil\x1b[2J\u202ePayload", Path: "c.txt", Action: "export", Code: "MATCH", Selected: true, IndexDiff: true, OutsideBranch: true},
		{Key: finsql.ObjectKey{Type: "Table", ID: 50001}, Name: "Other", Action: "restore", Selected: true},
	}
	var out bytes.Buffer
	printPlan(&out, "enu", p)
	text := out.String()
	if strings.Contains(text, "\x1b") || strings.Contains(text, "\u202e") {
		t.Fatalf("raw control characters reached the terminal: %q", text)
	}
	for _, want := range []string{`name="Evil\x1b[2J\u202ePayload"`, "indexDiff=true", "outsideBranch=true", "backupId=" + planB, "resolveForced=true", "resolve=1"} {
		if !strings.Contains(text, want) {
			t.Errorf("plan output lacks %q:\n%s", want, text)
		}
	}
	if !strings.Contains(text, "Table 50001  restore") || strings.Count(text, "resolveForced=true") != 1 {
		t.Errorf("only the forced key may be marked:\n%s", text)
	}
}

func TestApprovalStoreRemovesExpiredAndUnreadableRecords(t *testing.T) {
	now := time.Now()
	dir := t.TempDir()
	store := approvalStore{dir: dir}
	expired := samplePlan(now)
	expired.PlanID = planB
	expired.Expires = now.Add(-time.Hour)
	if err := store.grant(expired, now.Add(-2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, planA+".json.bad"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, strings.Repeat("c", 32)+".json"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := store.grant(samplePlan(now), now); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, planB+".json")); !os.IsNotExist(err) {
		t.Fatalf("expired record kept: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, strings.Repeat("c", 32)+".json")); !os.IsNotExist(err) {
		t.Fatalf("unreadable record kept: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, planA+".json.bad")); err != nil {
		t.Fatalf("file outside the record pattern was removed: %v", err)
	}
	if !store.allows(samplePlan(now), now) {
		t.Fatal("live approval was pruned")
	}
}

func TestApprovalHintNamesWorkspaceAndConfig(t *testing.T) {
	for _, lang := range []string{"enu", "rus"} {
		hint := i18n.Format(lang, i18n.MsgNavMCPApprovalHint, planA, planA)
		for _, want := range []string{"--workspace", "--config", "--approve-plan " + planA} {
			if !strings.Contains(hint, want) {
				t.Errorf("%s hint lacks %q: %s", lang, want, hint)
			}
		}
	}
}
