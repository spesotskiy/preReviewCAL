package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"prereviewcal/internal/finsql"
	"prereviewcal/internal/navsync"
)

type fakeNavService struct {
	status     navsync.Status
	statusErr  error
	listResult navsync.ListResult
	listErr    error
	diff       navsync.Diff
	diffErr    error
	runResult  navsync.RunResult
	runErr     error
	newErr     error

	ctorCalls   int
	statusCalls int
	listCalls   int
	runCalls    int
	diffCalls   int

	opts          navsync.Options
	lastBase      navsync.Base
	lastListReq   navsync.ListRequest
	lastDiffKey   finsql.ObjectKey
	lastDiffBase  navsync.Base
	lastRunReq    navsync.RunRequest
	lastStatusReq navsync.Base
}

func (f *fakeNavService) Status(_ context.Context, base navsync.Base) (navsync.Status, error) {
	f.statusCalls++
	f.lastStatusReq = base
	f.lastBase = base
	return f.status, f.statusErr
}

func (f *fakeNavService) List(_ context.Context, req navsync.ListRequest) (navsync.ListResult, error) {
	f.listCalls++
	f.lastListReq = req
	f.lastBase = req.Base
	return f.listResult, f.listErr
}

func (f *fakeNavService) DiffObject(_ context.Context, key finsql.ObjectKey, base navsync.Base) (navsync.Diff, error) {
	f.diffCalls++
	f.lastDiffKey = key
	f.lastDiffBase = base
	f.lastBase = base
	return f.diff, f.diffErr
}

func (f *fakeNavService) Run(_ context.Context, req navsync.RunRequest) (navsync.RunResult, error) {
	f.runCalls++
	f.lastRunReq = req
	f.lastBase = req.Base
	return f.runResult, f.runErr
}

func installFakeNav(t *testing.T, fake *fakeNavService) {
	t.Helper()
	orig := newNavService
	newNavService = func(opts navsync.Options) (navService, error) {
		fake.ctorCalls++
		fake.opts = opts
		if fake.newErr != nil {
			return nil, fake.newErr
		}
		return fake, nil
	}
	t.Cleanup(func() { newNavService = orig })
}

func runNav(t *testing.T, fake *fakeNavService, args ...string) (int, string, string) {
	t.Helper()
	installFakeNav(t, fake)
	var stdout, stderr bytes.Buffer
	code := runNavCommand(args, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func navSampleStatus() navsync.Status {
	return navsync.Status{
		Workspace:  "ws",
		Server:     "srv",
		Database:   "db1",
		Branch:     "feature/x",
		BaseRef:    "master",
		BaseTipSHA: "base123",
		HeadSHA:    "head456",
	}
}

func navSampleList(mode string) navsync.ListResult {
	return navsync.ListResult{
		Status: navSampleStatus(),
		Mode:   mode,
		Items: []navsync.Item{
			{Key: finsql.ObjectKey{Type: "Codeunit", ID: 50000}, Name: "Sales Helper", Path: "c50000 - Sales Helper.txt", Action: "import", Warning: "DB_MODIFIED", Selectable: true},
			{Key: finsql.ObjectKey{Type: "Table", ID: 50001}, Name: "Customer", Path: "t50001 - Customer.txt", Action: "import", Selectable: true},
		},
	}
}

func navSampleRunOK(mode string) navsync.RunResult {
	return navsync.RunResult{
		Status:    "succeeded",
		Mode:      mode,
		Branch:    "feature/x",
		Succeeded: 1,
		Failed:    0,
		Steps: []navsync.Step{
			{Key: finsql.ObjectKey{Type: "Codeunit", ID: 50000}, Path: "c50000.txt", Action: "import", OK: true},
		},
	}
}

func boolVal(p *bool) (bool, bool) {
	if p == nil {
		return false, false
	}
	return *p, true
}

func TestNavHelp(t *testing.T) {
	for _, args := range [][]string{
		{"--help"},
		{"help"},
		{"-h"},
		{"import", "--help"},
		{"status", "-h"},
		{"diff", "--help"},
	} {
		fake := &fakeNavService{}
		code, out, _ := runNav(t, fake, args...)
		if code != 0 {
			t.Fatalf("%v: exit = %d, want 0", args, code)
		}
		if strings.TrimSpace(out) == "" {
			t.Fatalf("%v: empty stdout", args)
		}
		for _, want := range []string{"nav status", "nav list", "nav diff", "nav import", "nav restore", "nav export", "nav compile", "--key", "--json"} {
			if !strings.Contains(out, want) {
				t.Fatalf("%v: usage missing %q:\n%s", args, want, out)
			}
		}
		if fake.ctorCalls != 0 || fake.statusCalls+fake.listCalls+fake.runCalls+fake.diffCalls != 0 {
			t.Fatalf("%v: service must not be called for help", args)
		}
	}
}

func TestNavStatus(t *testing.T) {
	ws := t.TempDir()

	t.Run("json", func(t *testing.T) {
		fake := &fakeNavService{status: navSampleStatus()}
		code, out, errOut := runNav(t, fake, "status", "--workspace", ws, "--json")
		if code != 0 {
			t.Fatalf("exit = %d, stdout=%s stderr=%s", code, out, errOut)
		}
		var st navsync.Status
		if err := json.Unmarshal([]byte(out), &st); err != nil {
			t.Fatalf("decode json: %v\n%s", err, out)
		}
		if st != navSampleStatus() {
			t.Fatalf("status = %+v, want %+v", st, navSampleStatus())
		}
		if fake.opts.Workspace != ws {
			t.Fatalf("workspace passed to service = %q, want %q", fake.opts.Workspace, ws)
		}
		if fake.opts.Config == nil {
			t.Fatal("config must be passed to service")
		}
	})

	t.Run("text_and_base", func(t *testing.T) {
		fake := &fakeNavService{status: navSampleStatus()}
		code, out, _ := runNav(t, fake, "status", "--workspace", ws, "--base", "master")
		if code != 0 {
			t.Fatalf("exit = %d", code)
		}
		for _, want := range []string{"feature/x", "srv", "db1", "master", "base123", "head456"} {
			if !strings.Contains(out, want) {
				t.Fatalf("text output missing %q:\n%s", want, out)
			}
		}
		if fake.lastStatusReq.Ref != "master" || fake.lastStatusReq.Auto {
			t.Fatalf("base passed = %+v", fake.lastStatusReq)
		}
	})
}

func TestNavList(t *testing.T) {
	ws := t.TempDir()

	t.Run("exportModified_json", func(t *testing.T) {
		fake := &fakeNavService{listResult: navSampleList("exportModified")}
		code, out, errOut := runNav(t, fake, "list", "--workspace", ws, "--mode", "exportModified", "--json")
		if code != 0 {
			t.Fatalf("exit = %d stdout=%s stderr=%s", code, out, errOut)
		}
		if fake.lastListReq.Mode != navsync.ModeExport {
			t.Fatalf("mode = %q", fake.lastListReq.Mode)
		}
		var res navsync.ListResult
		if err := json.Unmarshal([]byte(out), &res); err != nil {
			t.Fatalf("decode: %v\n%s", err, out)
		}
		if res.Mode != "exportModified" || len(res.Items) != 2 ||
			res.Items[0].Key != (finsql.ObjectKey{Type: "Codeunit", ID: 50000}) ||
			res.Items[1].Name != "Customer" {
			t.Fatalf("list result = %+v", res)
		}
	})

	t.Run("exportById_canonical_key", func(t *testing.T) {
		fake := &fakeNavService{listResult: navSampleList("exportById")}
		code, out, errOut := runNav(t, fake, "list", "--workspace", ws, "--mode", "exportById", "--key", "codeunit:50000", "--json")
		if code != 0 {
			t.Fatalf("exit = %d stdout=%s stderr=%s", code, out, errOut)
		}
		if len(fake.lastListReq.Keys) != 1 || fake.lastListReq.Keys[0] != (finsql.ObjectKey{Type: "Codeunit", ID: 50000}) {
			t.Fatalf("keys = %+v (want canonical Codeunit 50000)", fake.lastListReq.Keys)
		}
		if fake.lastListReq.Mode != navsync.ModeExportByID {
			t.Fatalf("mode = %q", fake.lastListReq.Mode)
		}
		var res navsync.ListResult
		if err := json.Unmarshal([]byte(out), &res); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if res.Items[0].Key.Type != "Codeunit" || res.Items[0].Key.ID != 50000 {
			t.Fatalf("items = %+v", res.Items)
		}
	})

	t.Run("default_mode_text_and_repeat_keys", func(t *testing.T) {
		fake := &fakeNavService{listResult: navSampleList(navsync.ModeImport)}
		code, out, _ := runNav(t, fake, "list", "--workspace", ws,
			"--key", "Codeunit:50000", "--key", "TABLE:50001")
		if code != 0 {
			t.Fatalf("exit = %d out=%s", code, out)
		}
		if fake.lastListReq.Mode != navsync.ModeImport {
			t.Fatalf("default mode = %q", fake.lastListReq.Mode)
		}
		if len(fake.lastListReq.Keys) != 2 || fake.lastListReq.Keys[1] != (finsql.ObjectKey{Type: "Table", ID: 50001}) {
			t.Fatalf("keys = %+v", fake.lastListReq.Keys)
		}
		for _, want := range []string{"Codeunit", "50000", "Sales Helper", "import", "DB_MODIFIED", "c50000 - Sales Helper.txt", "Table", "Customer"} {
			if !strings.Contains(out, want) {
				t.Fatalf("list text missing %q:\n%s", want, out)
			}
		}
	})
}

func TestNavDiff(t *testing.T) {
	ws := t.TempDir()
	sample := navsync.Diff{
		Key:  finsql.ObjectKey{Type: "Codeunit", ID: 50000},
		Path: "c50000.txt",
		File: "file-body\n",
		DB:   "db-body\n",
		Base: "base-body\n",
	}

	t.Run("json", func(t *testing.T) {
		fake := &fakeNavService{diff: sample}
		code, out, errOut := runNav(t, fake, "diff", "--workspace", ws, "--key", "codeunit:50000", "--json")
		if code != 0 {
			t.Fatalf("exit = %d stdout=%s stderr=%s", code, out, errOut)
		}
		var d navsync.Diff
		if err := json.Unmarshal([]byte(out), &d); err != nil {
			t.Fatalf("decode: %v\n%s", err, out)
		}
		if d != sample {
			t.Fatalf("diff = %+v, want %+v", d, sample)
		}
		if fake.lastDiffKey != (finsql.ObjectKey{Type: "Codeunit", ID: 50000}) {
			t.Fatalf("key passed = %+v", fake.lastDiffKey)
		}
	})

	t.Run("text_sides", func(t *testing.T) {
		for _, tc := range []struct {
			side    string
			present []string
			absent  []string
			want    string
		}{
			{
				side:    "db",
				present: []string{"file-body", "db-body"},
				absent:  []string{"base-body"},
				want:    "Codeunit 50000 c50000.txt\n--- file\nfile-body\n+++ db\ndb-body\n",
			},
			{
				side:    "base",
				present: []string{"file-body", "base-body"},
				absent:  []string{"db-body"},
				want:    "Codeunit 50000 c50000.txt\n--- file\nfile-body\n+++ base\nbase-body\n",
			},
			{
				side:    "both",
				present: []string{"file-body", "db-body", "base-body"},
				want:    "Codeunit 50000 c50000.txt\n--- file\nfile-body\n+++ db\ndb-body\n+++ base\nbase-body\n",
			},
		} {
			fake := &fakeNavService{diff: sample}
			args := []string{"diff", "--workspace", ws, "--key", "Codeunit:50000"}
			if tc.side != "db" {
				args = append(args, "--side", tc.side)
			}
			code, out, _ := runNav(t, fake, args...)
			if code != 0 {
				t.Fatalf("side %s: exit = %d out=%s", tc.side, code, out)
			}
			if out != tc.want {
				t.Fatalf("side %s: output =\n%q\nwant:\n%q", tc.side, out, tc.want)
			}
			for _, want := range tc.present {
				if !strings.Contains(out, want) {
					t.Fatalf("side %s: output missing %q:\n%s", tc.side, want, out)
				}
			}
			for _, bad := range tc.absent {
				if strings.Contains(out, bad) {
					t.Fatalf("side %s: output must not contain %q:\n%s", tc.side, bad, out)
				}
			}
			if strings.Contains(out, "+++ db\n--- db") || strings.Contains(out, "+++ base\n--- base") {
				t.Fatalf("side %s: duplicated diff headers:\n%s", tc.side, out)
			}
		}
	})
}

func TestNavRunRequests(t *testing.T) {
	ws := t.TempDir()
	cases := []struct {
		name     string
		args     []string
		wantMode string
		wantAll  bool
		wantKeys []finsql.ObjectKey
		wantMod  *bool
		wantComp *bool
		wantBase navsync.Base
	}{
		{"import_all_json", []string{"import", "--all", "--json"}, navsync.ModeImport, true, nil, nil, nil, navsync.Base{}},
		{"import_key_modified_false_no_compile", []string{"import", "--key", "Codeunit:50000", "--modified=false", "--no-compile"}, navsync.ModeImport, false, []finsql.ObjectKey{{Type: "Codeunit", ID: 50000}}, boolPtrForTest(false), boolPtrForTest(false), navsync.Base{}},
		{"import_modified_true_base", []string{"import", "--all", "--modified", "true", "--base", "master"}, navsync.ModeImport, true, nil, boolPtrForTest(true), nil, navsync.Base{Ref: "master"}},
		{"restore_all_auto_base", []string{"restore", "--all", "--auto-base"}, navsync.ModeRestore, true, nil, nil, nil, navsync.Base{Auto: true}},
		{"restore_key_modified_true_no_compile", []string{"restore", "--key", "Table:50001", "--modified=true", "--no-compile"}, navsync.ModeRestore, false, []finsql.ObjectKey{{Type: "Table", ID: 50001}}, boolPtrForTest(true), boolPtrForTest(false), navsync.Base{}},
		{"export_all", []string{"export", "--all"}, navsync.ModeExport, true, nil, nil, nil, navsync.Base{}},
		{"export_key", []string{"export", "--key", "Table:50001"}, navsync.ModeExport, false, []finsql.ObjectKey{{Type: "Table", ID: 50001}}, nil, nil, navsync.Base{}},
		{"export_by_id", []string{"export", "--by-id", "--key", "Table:50001"}, navsync.ModeExportByID, false, []finsql.ObjectKey{{Type: "Table", ID: 50001}}, nil, nil, navsync.Base{}},
		{"compile_all", []string{"compile", "--all"}, navsync.ModeCompile, true, nil, nil, nil, navsync.Base{}},
		{"compile_key", []string{"compile", "--key", "Codeunit:50000"}, navsync.ModeCompile, false, []finsql.ObjectKey{{Type: "Codeunit", ID: 50000}}, nil, nil, navsync.Base{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake := &fakeNavService{runResult: navSampleRunOK(tc.wantMode)}
			args := append([]string{}, tc.args...)
			// Insert --workspace after the subcommand.
			args = append([]string{args[0], "--workspace", ws}, args[1:]...)
			code, out, errOut := runNav(t, fake, args...)
			if code != 0 {
				t.Fatalf("exit = %d stdout=%s stderr=%s", code, out, errOut)
			}
			if fake.runCalls != 1 || fake.listCalls != 0 {
				t.Fatalf("runCalls=%d listCalls=%d, want Run only", fake.runCalls, fake.listCalls)
			}
			req := fake.lastRunReq
			if req.Mode != tc.wantMode || req.All != tc.wantAll || req.Base != tc.wantBase {
				t.Fatalf("request = %+v, want mode=%s all=%v base=%+v", req, tc.wantMode, tc.wantAll, tc.wantBase)
			}
			if len(req.Keys) != len(tc.wantKeys) {
				t.Fatalf("keys = %+v, want %+v", req.Keys, tc.wantKeys)
			}
			for i := range tc.wantKeys {
				if req.Keys[i] != tc.wantKeys[i] {
					t.Fatalf("keys[%d] = %+v, want %+v", i, req.Keys[i], tc.wantKeys[i])
				}
			}
			gotMod, gotModSet := boolVal(req.Modified)
			wantMod, wantModSet := boolVal(tc.wantMod)
			gotComp, gotCompSet := boolVal(req.Compile)
			wantComp, wantCompSet := boolVal(tc.wantComp)
			if gotModSet != wantModSet || gotMod != wantMod {
				t.Fatalf("Modified: got set=%v val=%v, want set=%v val=%v", gotModSet, gotMod, wantModSet, wantMod)
			}
			if gotCompSet != wantCompSet || gotComp != wantComp {
				t.Fatalf("Compile: got set=%v val=%v, want set=%v val=%v", gotCompSet, gotComp, wantCompSet, wantComp)
			}
			if strings.Contains(strings.Join(tc.args, " "), "--json") {
				var res navsync.RunResult
				if err := json.Unmarshal([]byte(out), &res); err != nil {
					t.Fatalf("decode run json: %v\n%s", err, out)
				}
				if res.Status != "succeeded" || res.Mode != tc.wantMode {
					t.Fatalf("run json = %+v", res)
				}
			} else if !strings.Contains(out, "succeeded") {
				t.Fatalf("text output missing succeeded:\n%s", out)
			}
		})
	}
}

func boolPtrForTest(v bool) *bool { return &v }

func TestNavDryRun(t *testing.T) {
	ws := t.TempDir()
	cases := []struct {
		name     string
		args     []string
		wantMode string
		wantKeys []finsql.ObjectKey
	}{
		{"import_all", []string{"import", "--all", "--dry-run"}, navsync.ModeImport, nil},
		{"restore_key", []string{"restore", "--key", "Codeunit:50000", "--dry-run"}, navsync.ModeRestore, []finsql.ObjectKey{{Type: "Codeunit", ID: 50000}}},
		{"export_all", []string{"export", "--all", "--dry-run"}, navsync.ModeExport, nil},
		{"export_by_id", []string{"export", "--by-id", "--key", "Table:50001", "--dry-run"}, navsync.ModeExportByID, []finsql.ObjectKey{{Type: "Table", ID: 50001}}},
		{"compile_all", []string{"compile", "--all", "--dry-run"}, navsync.ModeCompile, nil},
		{"import_no_selector", []string{"import", "--dry-run"}, navsync.ModeImport, nil},
		{"restore_json", []string{"restore", "--all", "--dry-run", "--json"}, navsync.ModeRestore, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake := &fakeNavService{
				listResult: navSampleList(tc.wantMode),
				runResult:  navSampleRunOK(tc.wantMode),
			}
			args := append([]string{tc.args[0], "--workspace", ws}, tc.args[1:]...)
			code, out, errOut := runNav(t, fake, args...)
			if code != 0 {
				t.Fatalf("exit = %d stdout=%s stderr=%s", code, out, errOut)
			}
			if fake.listCalls != 1 || fake.runCalls != 0 {
				t.Fatalf("listCalls=%d runCalls=%d, want List only", fake.listCalls, fake.runCalls)
			}
			if fake.lastListReq.Mode != tc.wantMode {
				t.Fatalf("list mode = %q, want %q", fake.lastListReq.Mode, tc.wantMode)
			}
			if len(fake.lastListReq.Keys) != len(tc.wantKeys) {
				t.Fatalf("list keys = %+v, want %+v", fake.lastListReq.Keys, tc.wantKeys)
			}
			if !strings.Contains(out, "Codeunit") {
				t.Fatalf("dry-run output missing list data:\n%s", out)
			}
		})
	}
}

func TestNavRunPartialAndFailed(t *testing.T) {
	ws := t.TempDir()
	mkResult := func(status string) navsync.RunResult {
		return navsync.RunResult{
			Status:    status,
			Mode:      navsync.ModeImport,
			Branch:    "feature/x",
			Succeeded: 1,
			Failed:    1,
			Steps: []navsync.Step{
				{Key: finsql.ObjectKey{Type: "Codeunit", ID: 50000}, Path: "c50000.txt", Action: "import", OK: true},
				{Key: finsql.ObjectKey{Type: "Table", ID: 50001}, Path: "t50001.txt", Action: "import", OK: false, Code: "IMPORT_FAILED", Message: "import blew up",
					Diagnostics: []finsql.Diagnostic{{Message: "boom diagnostic", Severity: "error", Line: 3}}},
			},
		}
	}
	for _, status := range []string{"partial", "failed", "cancelled"} {
		t.Run(status+"_text", func(t *testing.T) {
			fake := &fakeNavService{runResult: mkResult(status)}
			code, out, errOut := runNav(t, fake, "import", "--workspace", ws, "--all")
			if code != 1 {
				t.Fatalf("exit = %d, want 1 (stdout=%s stderr=%s)", code, out, errOut)
			}
			combined := out + errOut
			for _, want := range []string{"IMPORT_FAILED", "boom diagnostic", "import blew up"} {
				if !strings.Contains(combined, want) {
					t.Fatalf("output missing %q:\n%s", want, combined)
				}
			}
		})
	}
	t.Run("partial_json", func(t *testing.T) {
		fake := &fakeNavService{runResult: mkResult("partial")}
		code, out, _ := runNav(t, fake, "import", "--workspace", ws, "--all", "--json")
		if code != 1 {
			t.Fatalf("exit = %d, want 1", code)
		}
		var res navsync.RunResult
		if err := json.Unmarshal([]byte(out), &res); err != nil {
			t.Fatalf("decode: %v\n%s", err, out)
		}
		if res.Status != "partial" || res.Failed != 1 || res.Steps[1].Code != "IMPORT_FAILED" {
			t.Fatalf("res = %+v", res)
		}
	})
}

func TestNavNegativeCases(t *testing.T) {
	ws := t.TempDir()
	assertNotCalled := func(t *testing.T, fake *fakeNavService) {
		t.Helper()
		if fake.statusCalls+fake.listCalls+fake.runCalls+fake.diffCalls != 0 {
			t.Fatalf("service methods must not be called: status=%d list=%d run=%d diff=%d",
				fake.statusCalls, fake.listCalls, fake.runCalls, fake.diffCalls)
		}
	}

	t.Run("unknown_subcommand", func(t *testing.T) {
		fake := &fakeNavService{}
		code, _, _ := runNav(t, fake, "bogus")
		if code != 2 {
			t.Fatalf("exit = %d, want 2", code)
		}
		assertNotCalled(t, fake)
	})

	t.Run("invalid_keys", func(t *testing.T) {
		for _, key := range []string{"Codeunit", "Codeunit:abc", "Bogus:1", "Codeunit:0", "Codeunit:-1", ":50000", "Codeunit:"} {
			fake := &fakeNavService{}
			code, _, _ := runNav(t, fake, "list", "--workspace", ws, "--key", key)
			if code != 2 {
				t.Fatalf("key %q: exit = %d, want 2", key, code)
			}
			assertNotCalled(t, fake)

			fake = &fakeNavService{}
			code, _, _ = runNav(t, fake, "import", "--workspace", ws, "--key", key)
			if code != 2 {
				t.Fatalf("import key %q: exit = %d, want 2", key, code)
			}
			assertNotCalled(t, fake)
		}
	})

	t.Run("mutating_without_selector", func(t *testing.T) {
		for _, sub := range []string{"import", "restore", "export", "compile"} {
			fake := &fakeNavService{}
			code, _, _ := runNav(t, fake, sub, "--workspace", ws)
			if code != 2 {
				t.Fatalf("%s without selector: exit = %d, want 2", sub, code)
			}
			assertNotCalled(t, fake)
		}
	})

	t.Run("all_plus_key", func(t *testing.T) {
		for _, sub := range []string{"import", "restore", "export", "compile"} {
			fake := &fakeNavService{}
			code, _, _ := runNav(t, fake, sub, "--workspace", ws, "--all", "--key", "Codeunit:50000")
			if code != 2 {
				t.Fatalf("%s --all --key: exit = %d, want 2", sub, code)
			}
			assertNotCalled(t, fake)
		}
	})

	t.Run("base_plus_auto_base", func(t *testing.T) {
		fake := &fakeNavService{}
		code, _, _ := runNav(t, fake, "status", "--workspace", ws, "--base", "master", "--auto-base")
		if code != 2 {
			t.Fatalf("exit = %d, want 2", code)
		}
		assertNotCalled(t, fake)

		fake = &fakeNavService{}
		code, out, _ := runNav(t, fake, "import", "--workspace", ws, "--all", "--base", "master", "--auto-base", "--json")
		if code != 2 {
			t.Fatalf("json exit = %d, want 2", code)
		}
		var payload struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		if err := json.Unmarshal([]byte(out), &payload); err != nil || payload.Error.Code != "INVALID_REQUEST" {
			t.Fatalf("json error payload = %q err=%v", out, err)
		}
		assertNotCalled(t, fake)
	})

	t.Run("export_by_id_requires_key", func(t *testing.T) {
		for _, extra := range [][]string{{}, {"--all"}} {
			fake := &fakeNavService{}
			args := append([]string{"export", "--workspace", ws, "--by-id"}, extra...)
			code, _, _ := runNav(t, fake, args...)
			if code != 2 {
				t.Fatalf("args %v: exit = %d, want 2", args, code)
			}
			assertNotCalled(t, fake)
		}
	})

	t.Run("invalid_mode_side_modified_and_diff_key", func(t *testing.T) {
		cases := [][]string{
			{"list", "--workspace", ws, "--mode", "bogus"},
			{"diff", "--workspace", ws, "--key", "Codeunit:50000", "--side", "bogus"},
			{"diff", "--workspace", ws},
			{"diff", "--workspace", ws, "--key", "Codeunit:50000", "--key", "Table:50001"},
			{"import", "--workspace", ws, "--all", "--modified", "maybe"},
			{"list", "--workspace", ws, "--mode", "exportById"},
			{"status", "--workspace", ws, "extra"},
		}
		for _, args := range cases {
			fake := &fakeNavService{}
			code, _, _ := runNav(t, fake, args...)
			if code != 2 {
				t.Fatalf("args %v: exit = %d, want 2", args, code)
			}
			assertNotCalled(t, fake)
		}
	})
}

func TestNavCodedErrors(t *testing.T) {
	ws := t.TempDir()

	t.Run("invalid_config_json_exit2", func(t *testing.T) {
		fake := &fakeNavService{statusErr: &navsync.Error{Code: "INVALID_CONFIG", Message: "bad config"}}
		code, out, _ := runNav(t, fake, "status", "--workspace", ws, "--json")
		if code != 2 {
			t.Fatalf("exit = %d, want 2", code)
		}
		var payload struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal([]byte(out), &payload); err != nil {
			t.Fatalf("decode: %v\n%s", err, out)
		}
		if payload.Error.Code != "INVALID_CONFIG" || payload.Error.Message != "bad config" {
			t.Fatalf("payload = %+v", payload)
		}
	})

	t.Run("db_busy_json_exit1", func(t *testing.T) {
		fake := &fakeNavService{listErr: &navsync.Error{Code: "DB_BUSY", Message: "busy"}}
		code, out, _ := runNav(t, fake, "list", "--workspace", ws, "--json")
		if code != 1 {
			t.Fatalf("exit = %d, want 1", code)
		}
		var payload struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		if err := json.Unmarshal([]byte(out), &payload); err != nil || payload.Error.Code != "DB_BUSY" {
			t.Fatalf("payload = %q err=%v", out, err)
		}
	})

	t.Run("invalid_git_exit2_and_not_found_exit1", func(t *testing.T) {
		fake := &fakeNavService{statusErr: &navsync.Error{Code: "INVALID_GIT", Message: "no git"}}
		if code, _, _ := runNav(t, fake, "status", "--workspace", ws); code != 2 {
			t.Fatalf("INVALID_GIT exit = %d, want 2", code)
		}
		fake = &fakeNavService{diffErr: &navsync.Error{Code: "NOT_FOUND", Message: "missing"}}
		code, _, errOut := runNav(t, fake, "diff", "--workspace", ws, "--key", "Codeunit:50000")
		if code != 1 {
			t.Fatalf("NOT_FOUND exit = %d, want 1", code)
		}
		if !strings.Contains(errOut, "NOT_FOUND") {
			t.Fatalf("stderr = %q", errOut)
		}
	})

	t.Run("constructor_coded_error", func(t *testing.T) {
		fake := &fakeNavService{newErr: &navsync.Error{Code: "INVALID_CONFIG", Message: "ctor bad"}}
		code, out, _ := runNav(t, fake, "compile", "--workspace", ws, "--all", "--json")
		if code != 2 {
			t.Fatalf("exit = %d, want 2", code)
		}
		var payload struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		if err := json.Unmarshal([]byte(out), &payload); err != nil || payload.Error.Code != "INVALID_CONFIG" {
			t.Fatalf("payload = %q err=%v", out, err)
		}
		if fake.runCalls != 0 || fake.listCalls != 0 {
			t.Fatalf("service methods must not run after ctor error")
		}
	})

	t.Run("run_coded_error_json", func(t *testing.T) {
		fake := &fakeNavService{runErr: &navsync.Error{Code: "DB_UNAVAILABLE", Message: "db down"}}
		code, out, _ := runNav(t, fake, "import", "--workspace", ws, "--all", "--json")
		if code != 1 {
			t.Fatalf("exit = %d, want 1", code)
		}
		if !strings.Contains(out, `"DB_UNAVAILABLE"`) {
			t.Fatalf("stdout = %q", out)
		}
	})
}

func TestNavTopLevelHelpStillWorks(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := Run([]string{"--help"}, &stdout, &stderr); code != 0 {
		t.Fatalf("top-level --help exit = %d", code)
	}
	if !strings.Contains(stdout.String(), "prereviewcal nav") {
		t.Fatalf("top-level usage missing nav:\n%s", stdout.String())
	}
	// Dispatch through Run reaches the nav handler (fake service avoids a real DB).
	fake := &fakeNavService{status: navSampleStatus()}
	installFakeNav(t, fake)
	stdout.Reset()
	stderr.Reset()
	if code := Run([]string{"nav", "status", "--workspace", t.TempDir()}, &stdout, &stderr); code != 0 {
		t.Fatalf("nav status via Run exit = %d stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}
	if fake.statusCalls != 1 {
		t.Fatalf("statusCalls = %d", fake.statusCalls)
	}
}
