package testaudit

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"ripside/internal/config"
	"ripside/internal/objectfile"
	"ripside/internal/rules"
)

const (
	depServicePath  = "objects/c51000 - Service.txt"
	depConsumerPath = "objects/c51001 - Consumer.txt"
	depHelperPath   = "objects/c51002 - Helper.txt"
	depExtraPath    = "objects/c51005 - Extra.txt"
	depNotesPath    = "docs/notes.md"
)

const (
	depPostEntry = `    PROCEDURE PostEntry@1(AmountP@1000 : Decimal);
    BEGIN
    END;

`
	depHelperProc = `    PROCEDURE HelperProc@2();
    BEGIN
    END;

`
	depHelperCaller = `    PROCEDURE RunHelper@1();
    VAR
      ServiceL@1000 : Codeunit 51000;
    BEGIN
      ServiceL.HelperProc();
    END;

`
)

// depObject renders a NAV 2017 text export of one object. code holds the
// procedure declarations of its CODE section, indented as in the export.
func depObject(objType string, id int, name, code string) string {
	head := fmt.Sprintf("OBJECT %s %d %s\n{\n  OBJECT-PROPERTIES\n  {\n    Date=01.01.26;\n    Time=12:00:00;\n  }\n  PROPERTIES\n  {\n  }\n  CODE\n  {\n", objType, id, name)
	tail := "    BEGIN\n    END.\n  }\n}\n"
	return strings.ReplaceAll(head+code+tail, "\n", "\r\n")
}

// depLineOf returns the 1-based line of needle in text.
func depLineOf(t *testing.T, text, needle string) int {
	t.Helper()
	idx := strings.Index(text, needle)
	if idx < 0 {
		t.Fatalf("needle %q not found", needle)
	}
	return strings.Count(text[:idx], "\n") + 1
}

// depCommitPair writes the master tree and then the TEST tree into one
// repository and returns both commits.
func depCommitPair(t *testing.T, master, test map[string]string) (*testRepo, string, string) {
	t.Helper()
	r := newTestRepo(t)
	for p, text := range master {
		r.write(p, text)
	}
	masterSHA := r.commit("master")
	for p := range master {
		if _, ok := test[p]; !ok {
			r.remove(p)
		}
	}
	for p, text := range test {
		r.write(p, text)
	}
	testSHA := r.commit("test")
	return r, masterSHA, testSHA
}

func depRun(t *testing.T, r *testRepo, masterSHA, testSHA string, reset, del []string) *DepCheckResult {
	t.Helper()
	res, err := CheckCandidateDependencies(context.Background(), DepCheckOptions{
		RepoDir:      r.dir,
		MasterCommit: masterSHA,
		TestCommit:   testSHA,
		ResetPaths:   reset,
		DeletePaths:  del,
	})
	if err != nil {
		t.Fatalf("CheckCandidateDependencies: %v", err)
	}
	return res
}

func depWantStrings(t *testing.T, name string, got, want []string) {
	t.Helper()
	if fmt.Sprintf("%q", got) != fmt.Sprintf("%q", want) {
		t.Fatalf("%s = %q, want %q", name, got, want)
	}
}

func depRequireReason(t *testing.T, reasons []string, prefix string) {
	t.Helper()
	for _, r := range reasons {
		if strings.HasPrefix(r, prefix) {
			return
		}
	}
	t.Fatalf("no reason with prefix %q in %q", prefix, reasons)
}

// depWantBlocked checks that exactly one candidate is blocked, with the given
// dependents and a reason that starts with wantPrefix.
func depWantBlocked(t *testing.T, res *DepCheckResult, wantPath string, wantDeps []string, wantPrefix string) {
	t.Helper()
	if len(res.Blocked) != 1 {
		t.Fatalf("Blocked = %+v, want exactly one entry for %s", res.Blocked, wantPath)
	}
	b := res.Blocked[0]
	if b.Path != wantPath {
		t.Fatalf("Blocked path = %q, want %q", b.Path, wantPath)
	}
	depWantStrings(t, "Blocked dependents", b.Dependents, wantDeps)
	depRequireReason(t, b.Reasons, wantPrefix)
}

func TestCheckCandidateDependenciesFastPathSkipsUnchangedInterface(t *testing.T) {
	service := depObject("Codeunit", 51000, "Service", depPostEntry)
	serviceTest := depObject("Codeunit", 51000, "Service", `    PROCEDURE PostEntry@1(AmountP@1000 : Decimal);
    VAR
      LogL@1000 : Integer;
    BEGIN
      // Keep a trace of every posting for the audit.
      LogL := 1;
    END;

`)
	consumer := depObject("Codeunit", 51001, "Consumer", `    PROCEDURE RunPost@1();
    VAR
      ServiceL@1000 : Codeunit 51000;
    BEGIN
      ServiceL.PostEntry(1);
    END;

`)
	r, masterSHA, testSHA := depCommitPair(t,
		map[string]string{depServicePath: service, depConsumerPath: consumer, depNotesPath: "old notes\n"},
		map[string]string{depServicePath: serviceTest, depConsumerPath: consumer, depNotesPath: "new notes\n"},
	)

	res := depRun(t, r, masterSHA, testSHA, []string{depServicePath, depNotesPath}, nil)

	depWantStrings(t, "SafeReset", res.SafeReset, []string{depNotesPath, depServicePath})
	depWantStrings(t, "SafeDelete", res.SafeDelete, nil)
	if res.Blocked != nil {
		t.Fatalf("Blocked = %+v, want nil", res.Blocked)
	}
	if res.CheckedDependents != 0 {
		t.Fatalf("CheckedDependents = %d, want 0", res.CheckedDependents)
	}
}

func TestCheckCandidateDependenciesBlocksRemovedProcedure(t *testing.T) {
	service := depObject("Codeunit", 51000, "Service", depPostEntry)
	serviceTest := depObject("Codeunit", 51000, "Service", depPostEntry+depHelperProc)
	consumer := depObject("Codeunit", 51001, "Consumer", depHelperCaller)
	r, masterSHA, testSHA := depCommitPair(t,
		map[string]string{depServicePath: service},
		map[string]string{depServicePath: serviceTest, depConsumerPath: consumer},
	)

	res := depRun(t, r, masterSHA, testSHA, []string{depServicePath}, nil)

	depWantStrings(t, "SafeReset", res.SafeReset, nil)
	line := depLineOf(t, consumer, "ServiceL.HelperProc();")
	depWantBlocked(t, res, depServicePath, []string{depConsumerPath},
		fmt.Sprintf("%s:%d [CAL080] ", depConsumerPath, line))
	if res.CheckedDependents != 1 {
		t.Fatalf("CheckedDependents = %d, want 1", res.CheckedDependents)
	}
}

func TestCheckCandidateDependenciesBlocksChangedSignature(t *testing.T) {
	service := depObject("Codeunit", 51000, "Service", depPostEntry)
	serviceTest := depObject("Codeunit", 51000, "Service", `    PROCEDURE PostEntry@1(AmountP@1000 : Decimal; ForceP@1001 : Boolean);
    BEGIN
    END;

`)
	consumer := depObject("Codeunit", 51001, "Consumer", `    PROCEDURE RunPost@1();
    VAR
      ServiceL@1000 : Codeunit 51000;
    BEGIN
      ServiceL.PostEntry(1, TRUE);
    END;

`)
	r, masterSHA, testSHA := depCommitPair(t,
		map[string]string{depServicePath: service},
		map[string]string{depServicePath: serviceTest, depConsumerPath: consumer},
	)

	res := depRun(t, r, masterSHA, testSHA, []string{depServicePath}, nil)

	depWantStrings(t, "SafeReset", res.SafeReset, nil)
	line := depLineOf(t, consumer, "ServiceL.PostEntry(1, TRUE);")
	depWantBlocked(t, res, depServicePath, []string{depConsumerPath},
		fmt.Sprintf("%s:%d [CAL081] ", depConsumerPath, line))
}

func TestCheckCandidateDependenciesBlocksDeletedNewObject(t *testing.T) {
	service := depObject("Codeunit", 51000, "Service", depPostEntry)
	helper := depObject("Codeunit", 51002, "Helper", `    PROCEDURE DoWork@1();
    BEGIN
    END;

`)
	consumer := depObject("Codeunit", 51001, "Consumer", `    PROCEDURE RunDo@1();
    VAR
      HelperL@1000 : Codeunit 51002;
    BEGIN
      HelperL.DoWork();
    END;

`)
	r, masterSHA, testSHA := depCommitPair(t,
		map[string]string{depServicePath: service},
		map[string]string{depServicePath: service, depHelperPath: helper, depConsumerPath: consumer},
	)

	res := depRun(t, r, masterSHA, testSHA, nil, []string{depHelperPath})

	depWantStrings(t, "SafeDelete", res.SafeDelete, nil)
	line := depLineOf(t, consumer, "HelperL.DoWork();")
	depWantBlocked(t, res, depHelperPath, []string{depConsumerPath},
		fmt.Sprintf("%s:%d [CAL080] ", depConsumerPath, line))
}

// A reset that changes a procedure compatibly (parameter type Integer to
// Decimal) makes the consumer a dependent. Its pre-existing CAL080 error is in
// TEST as well, so it must not be attributed to the candidate.
func TestCheckCandidateDependenciesIgnoresPreexistingErrors(t *testing.T) {
	service := depObject("Codeunit", 51000, "Service", `    PROCEDURE PostEntry@1(AmountP@1000 : Integer);
    BEGIN
    END;

`)
	serviceTest := depObject("Codeunit", 51000, "Service", `    PROCEDURE PostEntry@1(AmountP@1000 : Decimal);
    BEGIN
    END;

    PROCEDURE UnrelatedProc@3();
    BEGIN
    END;

`)
	consumer := depObject("Codeunit", 51001, "Consumer", `    PROCEDURE RunPost@1();
    VAR
      ServiceL@1000 : Codeunit 51000;
    BEGIN
      LegacyBrokenVar := 1;
      ServiceL.PostEntry(1);
    END;

`)

	ws := objectfile.NewWorkspaceIndex("", config.Default().FileNaming)
	for _, text := range []string{serviceTest, consumer} {
		obj, err := objectfile.Parse([]byte(text))
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		ws.RegisterObject(obj)
	}
	precheck := config.AllDisabled()
	precheck.SetRuleEnabled(config.RuleUnresolvedIdent, true)
	pre, err := rules.ProcessWithOptions([]byte(consumer), precheck, ws, rules.ProcessOptions{Mode: rules.ModeAnalyze})
	if err != nil {
		t.Fatalf("precondition process: %v", err)
	}
	preexisting := false
	for _, d := range pre.Diagnostics {
		if d.Rule == config.RuleUnresolvedIdent {
			preexisting = true
		}
	}
	if !preexisting {
		t.Fatalf("precondition: consumer must already have CAL080 in TEST, got %+v", pre.Diagnostics)
	}

	r, masterSHA, testSHA := depCommitPair(t,
		map[string]string{depServicePath: service},
		map[string]string{depServicePath: serviceTest, depConsumerPath: consumer},
	)

	res := depRun(t, r, masterSHA, testSHA, []string{depServicePath}, nil)

	depWantStrings(t, "SafeReset", res.SafeReset, []string{depServicePath})
	if res.Blocked != nil {
		t.Fatalf("Blocked = %+v, want nil: pre-existing error must not block", res.Blocked)
	}
	if res.CheckedDependents != 1 {
		t.Fatalf("CheckedDependents = %d, want 1 so the differential path ran", res.CheckedDependents)
	}
}

func TestCheckCandidateDependenciesBlocksOnlyBreakingCandidate(t *testing.T) {
	service := depObject("Codeunit", 51000, "Service", depPostEntry)
	serviceTest := depObject("Codeunit", 51000, "Service", depPostEntry+depHelperProc)
	extra := depObject("Codeunit", 51005, "Extra", "")
	extraTest := depObject("Codeunit", 51005, "Extra", `    PROCEDURE ExtraProc@1();
    BEGIN
    END;

`)
	consumer := depObject("Codeunit", 51001, "Consumer", depHelperCaller)
	r, masterSHA, testSHA := depCommitPair(t,
		map[string]string{depServicePath: service, depExtraPath: extra},
		map[string]string{depServicePath: serviceTest, depExtraPath: extraTest, depConsumerPath: consumer},
	)

	res := depRun(t, r, masterSHA, testSHA, []string{depServicePath, depExtraPath}, nil)

	depWantStrings(t, "SafeReset", res.SafeReset, []string{depExtraPath})
	line := depLineOf(t, consumer, "ServiceL.HelperProc();")
	depWantBlocked(t, res, depServicePath, []string{depConsumerPath},
		fmt.Sprintf("%s:%d [CAL080] ", depConsumerPath, line))
}

// Both objects are reset together. The consumer's call to NewProc disappears
// with the consumer itself, so neither candidate breaks a remaining object.
func TestCheckCandidateDependenciesMutualPairIsSafe(t *testing.T) {
	service := depObject("Codeunit", 51000, "Service", depPostEntry)
	serviceTest := depObject("Codeunit", 51000, "Service", depPostEntry+`    PROCEDURE NewProc@2();
    BEGIN
    END;

`)
	consumerMaster := depObject("Codeunit", 51001, "Consumer", `    PROCEDURE RunPost@1();
    BEGIN
    END;

`)
	consumerTest := depObject("Codeunit", 51001, "Consumer", `    PROCEDURE RunPost@1();
    VAR
      ServiceL@1000 : Codeunit 51000;
    BEGIN
      ServiceL.NewProc();
    END;

`)
	r, masterSHA, testSHA := depCommitPair(t,
		map[string]string{depServicePath: service, depConsumerPath: consumerMaster},
		map[string]string{depServicePath: serviceTest, depConsumerPath: consumerTest},
	)

	res := depRun(t, r, masterSHA, testSHA, []string{depConsumerPath, depServicePath}, nil)

	depWantStrings(t, "SafeReset", res.SafeReset, []string{depServicePath, depConsumerPath})
	depWantStrings(t, "SafeDelete", res.SafeDelete, nil)
	if res.Blocked != nil {
		t.Fatalf("Blocked = %+v, want nil", res.Blocked)
	}
}

func TestCheckCandidateDependenciesNoCandidatesSkipsGit(t *testing.T) {
	res, err := CheckCandidateDependencies(context.Background(), DepCheckOptions{
		RepoDir:      filepath.Join(t.TempDir(), "missing"),
		MasterCommit: "not-a-commit",
		TestCommit:   "not-a-commit",
	})
	if err != nil {
		t.Fatalf("CheckCandidateDependencies: %v", err)
	}
	if res.SafeReset == nil || res.SafeDelete == nil {
		t.Fatalf("safe sets must be non-nil: %+v", res)
	}
	depWantStrings(t, "SafeReset", res.SafeReset, nil)
	depWantStrings(t, "SafeDelete", res.SafeDelete, nil)
	if res.Blocked != nil || res.CheckedDependents != 0 {
		t.Fatalf("result = %+v, want no blocked files and no checked dependents", res)
	}
}

func TestCheckCandidateDependenciesRejectsPathInBothLists(t *testing.T) {
	_, err := CheckCandidateDependencies(context.Background(), DepCheckOptions{
		ResetPaths:  []string{depServicePath},
		DeletePaths: []string{depServicePath},
	})
	if err == nil || !strings.Contains(err.Error(), "both reset and delete") {
		t.Fatalf("err = %v, want rejection of a path listed as both reset and delete", err)
	}
}
