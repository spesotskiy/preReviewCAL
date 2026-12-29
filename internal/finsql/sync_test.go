package finsql

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"prereviewcal/internal/codec"
	"prereviewcal/internal/config"
)

var snapshotFixedNow = time.Date(2026, 12, 19, 14, 5, 6, 0, time.UTC)

// snapshotEnv points a Runner at the fake finsql. Working files, the scenario
// and the result directory live under root. finsql temporary files are
// redirected to scratch, which must be empty after every operation.
type snapshotEnv struct {
	root        string
	resultDir   string
	capturePath string
	scratch     string
	runner      *Runner
}

func newSnapshotEnv(t *testing.T, fakeExe string, sc fakeScenario, tweak func(*config.FinsqlConfig)) *snapshotEnv {
	t.Helper()
	root := t.TempDir()
	capDir := t.TempDir()
	scratch := t.TempDir()
	scenarioPath := filepath.Join(root, "scenario.json")
	writeScenario(t, scenarioPath, sc)
	capturePath := filepath.Join(capDir, "capture.jsonl")

	t.Setenv("FINSQL_FAKE_SCENARIO", scenarioPath)
	t.Setenv("FINSQL_FAKE_CAPTURE", capturePath)
	t.Setenv("PREREVIEWCAL_FINSQL", fakeExe)
	t.Setenv("TMP", scratch)
	t.Setenv("TEMP", scratch)
	t.Setenv("TMPDIR", scratch)

	cfg := testFinsqlConfig()
	cfg.SynchronizeSchemaChanges = "yes"
	if tweak != nil {
		tweak(&cfg)
	}
	resultDir := filepath.Join(root, ".prereviewcal", "compile")
	runner := NewRunner(cfg,
		WithClock(func() time.Time { return snapshotFixedNow }),
		WithLanguage("rus"),
		WithResultDir(resultDir),
		WithWorkingDir(root),
	)
	return &snapshotEnv{root: root, resultDir: resultDir, capturePath: capturePath, scratch: scratch, runner: runner}
}

func (e *snapshotEnv) invocations(t *testing.T) []capturedInvocation {
	t.Helper()
	return readCapturedInvocations(t, e.capturePath)
}

func (e *snapshotEnv) requireNoSideEffects(t *testing.T, before map[string]string) {
	t.Helper()
	if _, err := os.Stat(e.resultDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("result directory must not be created (stat err = %v)", err)
	}
	if after := dirContents(t, e.root); !maps.Equal(after, before) {
		t.Fatalf("working directory changed: %d files before, %d after", len(before), len(after))
	}
	entries, err := os.ReadDir(e.scratch)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("finsql temporary files were not removed: %d entries left", len(entries))
	}
}

func dirContents(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		out[rel] = string(data)
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", root, err)
	}
	return out
}

func snapshotObjectText(id int, name string) string {
	return strings.Replace(pipelineSampleObject, "OBJECT Codeunit 50100 Sales Helper",
		fmt.Sprintf("OBJECT Codeunit %d %s", id, name), 1)
}

func importedFileText(t *testing.T, inv capturedInvocation) string {
	t.Helper()
	raw, err := hex.DecodeString(inv.FileHex)
	if err != nil {
		t.Fatalf("decode captured import file: %v", err)
	}
	if strings.HasPrefix(inv.FileHex, "efbbbf") {
		t.Fatalf("temporary import file must not contain a BOM")
	}
	text, err := codec.Decode(raw, "cp866")
	if err != nil {
		t.Fatalf("decode temporary import file as cp866: %v", err)
	}
	if strings.Contains(strings.ReplaceAll(text, "\r\n", ""), "\n") {
		t.Fatalf("temporary import file must use CRLF only:\n%s", text)
	}
	return text
}

func requireModifiedFlag(t *testing.T, text, want string) {
	t.Helper()
	other := map[string]string{"Yes": "No", "No": "Yes"}[want]
	if strings.Count(text, "Modified=") != 1 || strings.Count(text, "Modified="+want+";") != 1 || strings.Contains(text, "Modified="+other+";") {
		t.Fatalf("Modified=%s expected as the only flag:\n%s", want, text)
	}
}

func TestSchemaSyncRequirementForSnapshotAPI(t *testing.T) {
	cases := []struct {
		key   ObjectKey
		value string
		ok    bool
	}{
		{ObjectKey{Type: "Table", ID: 50100}, "", true},
		{ObjectKey{Type: "Table", ID: 50100}, "yes", true},
		{ObjectKey{Type: "Table", ID: 50100}, "YES", true},
		{ObjectKey{Type: "Table", ID: 50100}, "1", true},
		{ObjectKey{Type: "Table", ID: 50100}, "no", false},
		{ObjectKey{Type: "Table", ID: 50100}, "0", false},
		{ObjectKey{Type: "Table", ID: 50100}, "force", false},
		{ObjectKey{Type: "Codeunit", ID: 50100}, "yes", true},
		{ObjectKey{Type: "Codeunit", ID: 50100}, "no", true},
		{ObjectKey{Type: "Codeunit", ID: 50100}, "0", true},
		{ObjectKey{Type: "Codeunit", ID: 50100}, "force", false},
	}
	for _, tc := range cases {
		cfg := config.DefaultFinsql()
		cfg.SynchronizeSchemaChanges = tc.value
		err := NewRunner(cfg).validateSnapshotConfig(tc.key)
		if tc.ok && err != nil {
			t.Fatalf("%s synchronizeschemachanges=%q must be accepted: %v", tc.key.Type, tc.value, err)
		}
		if !tc.ok && !errors.Is(err, ErrSchemaSyncNotYes) {
			t.Fatalf("%s synchronizeschemachanges=%q must be rejected with ErrSchemaSyncNotYes, got %v", tc.key.Type, tc.value, err)
		}
	}
}

func TestSnapshotImportThenCompile(t *testing.T) {
	fakeExe := buildFakeFinsql(t)
	ctx := context.Background()
	env := newSnapshotEnv(t, fakeExe, fakeScenario{}, nil)
	before := dirContents(t, env.root)

	textA := "\ufeff" + snapshotObjectText(50100, "Sales Helper")
	textB := snapshotObjectText(50101, "Price Calc")
	keyA := ObjectKey{Type: "Codeunit", ID: 50100}
	keyB := ObjectKey{Type: "codeunit", ID: 50101}

	if err := env.runner.ValidateSnapshot(textA, keyA, true); err != nil {
		t.Fatalf("ValidateSnapshot A: %v", err)
	}
	if invs := env.invocations(t); len(invs) != 0 {
		t.Fatalf("ValidateSnapshot must not start finsql, got %+v", invs)
	}

	resA, err := env.runner.ImportSnapshot(ctx, keyA, textA, true)
	if err != nil {
		t.Fatalf("ImportSnapshot A: %v", err)
	}
	resB, err := env.runner.ImportSnapshot(ctx, keyB, textB, false)
	if err != nil {
		t.Fatalf("ImportSnapshot B: %v", err)
	}
	resCA, err := env.runner.CompileExisting(ctx, keyA)
	if err != nil {
		t.Fatalf("CompileExisting A: %v", err)
	}
	resCB, err := env.runner.CompileExisting(ctx, ObjectKey{Type: "CODEUNIT", ID: 50101})
	if err != nil {
		t.Fatalf("CompileExisting B: %v", err)
	}

	for i, res := range []Result{resA, resB, resCA, resCB} {
		if !res.OK || res.ExitCode != 0 || len(res.Diagnostics) != 0 || res.ObjectType != "Codeunit" {
			t.Fatalf("operation %d result = %+v", i, res)
		}
	}
	if resA.ObjectID != 50100 || resB.ObjectID != 50101 || resCB.ObjectID != 50101 {
		t.Fatalf("result object IDs = %d %d %d", resA.ObjectID, resB.ObjectID, resCB.ObjectID)
	}

	invs := env.invocations(t)
	wantCommands := []string{"importobjects", "importobjects", "compileobjects", "compileobjects"}
	if len(invs) != len(wantCommands) {
		t.Fatalf("invocations = %d, want %d: %+v", len(invs), len(wantCommands), invs)
	}
	for i, want := range wantCommands {
		if invs[i].Command != want {
			t.Fatalf("command[%d] = %q, want %q (sequence must be import import compile compile)", i, invs[i].Command, want)
		}
		if invs[i].Params["synchronizeschemachanges"] != "yes" {
			t.Fatalf("command[%d] synchronizeschemachanges = %q", i, invs[i].Params["synchronizeschemachanges"])
		}
	}

	impA, impB := invs[0], invs[1]
	if impA.Params["importaction"] != "overwrite" || impA.Params["file"] == "" || impA.Params["logfile"] == "" {
		t.Fatalf("import A params = %+v", impA.Params)
	}
	if impB.Params["file"] == "" || impB.Params["file"] == impA.Params["file"] {
		t.Fatalf("each import must use its own temporary file: %q %q", impA.Params["file"], impB.Params["file"])
	}
	textImpA := importedFileText(t, impA)
	textImpB := importedFileText(t, impB)
	requireModifiedFlag(t, textImpA, "Yes")
	requireModifiedFlag(t, textImpB, "No")
	for i, text := range []string{textImpA, textImpB} {
		if !strings.Contains(text, "Date=19.12.26;") || !strings.Contains(text, "Time=14:05:06;") {
			t.Fatalf("import file %d lacks Date/Time:\n%s", i, text)
		}
	}
	if !strings.Contains(textImpA, "OBJECT Codeunit 50100 Sales Helper\r\n") || !strings.Contains(textImpB, "OBJECT Codeunit 50101 Price Calc\r\n") {
		t.Fatalf("import files carry wrong objects:\nA=%s\nB=%s", textImpA, textImpB)
	}

	compA, compB := invs[2], invs[3]
	if compA.Params["filter"] != "Type=Codeunit;ID=50100" || compB.Params["filter"] != "Type=Codeunit;ID=50101" {
		t.Fatalf("compile filters = %q, %q", compA.Params["filter"], compB.Params["filter"])
	}
	for _, inv := range []capturedInvocation{compA, compB} {
		if inv.Params["file"] != "" || inv.Params["logfile"] == "" {
			t.Fatalf("compile must not pass file= and must log: %+v", inv.Params)
		}
	}

	if _, err := os.Stat(env.resultDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("snapshot API must not write the result directory (stat err = %v)", err)
	}
	env.requireNoSideEffects(t, before)
}

func TestCompileExistingDoesNotImport(t *testing.T) {
	fakeExe := buildFakeFinsql(t)
	env := newSnapshotEnv(t, fakeExe, fakeScenario{}, nil)
	before := dirContents(t, env.root)

	res, err := env.runner.CompileExisting(context.Background(), ObjectKey{Type: "Codeunit", ID: 50100})
	if err != nil {
		t.Fatalf("CompileExisting: %v", err)
	}
	if !res.OK || res.ObjectType != "Codeunit" || res.ObjectID != 50100 {
		t.Fatalf("result = %+v", res)
	}
	invs := env.invocations(t)
	if len(invs) != 1 || invs[0].Command != "compileobjects" {
		t.Fatalf("CompileExisting must run compileobjects only: %+v", invs)
	}
	if invs[0].Params["file"] != "" {
		t.Fatalf("CompileExisting must not pass a file: %+v", invs[0].Params)
	}
	env.requireNoSideEffects(t, before)
}

func TestSnapshotRejectsInvalidInputWithoutSideEffects(t *testing.T) {
	fakeExe := buildFakeFinsql(t)
	ctx := context.Background()
	okText := snapshotObjectText(50100, "Sales Helper")
	unrepresentable := strings.ReplaceAll(pipelineSampleObject, "MESSAGE('Привет');", "MESSAGE('Price € and smile 😀');")
	noSync := func(v string) func(*config.FinsqlConfig) {
		return func(c *config.FinsqlConfig) { c.SynchronizeSchemaChanges = v }
	}

	cases := []struct {
		name     string
		key      ObjectKey
		text     string
		tweak    func(*config.FinsqlConfig)
		wantErr  string
		wantSync bool
	}{
		{name: "second_object", key: ObjectKey{Type: "Codeunit", ID: 50100}, text: okText + "\r\n" + snapshotObjectText(50101, "Other"), wantErr: "single NAV object"},
		{name: "wrong_id", key: ObjectKey{Type: "Codeunit", ID: 50101}, text: okText, wantErr: "does not match key"},
		{name: "wrong_type", key: ObjectKey{Type: "Table", ID: 50100}, text: okText, wantErr: "does not match key"},
		{name: "zero_id", key: ObjectKey{Type: "Codeunit", ID: 0}, text: okText, wantErr: "must be > 0"},
		{name: "unknown_type", key: ObjectKey{Type: "TableData", ID: 50100}, text: okText, wantErr: "invalid NAV object type"},
		{name: "not_an_object", key: ObjectKey{Type: "Codeunit", ID: 50100}, text: "plain text\r\n", wantErr: "parse snapshot"},
		{name: "invalid_utf8", key: ObjectKey{Type: "Codeunit", ID: 50100}, text: "OBJECT Codeunit 50100 Sales Helper\n{\n\xff\n}\n", wantErr: "not valid UTF-8"},
		{name: "unrepresentable_in_cp866", key: ObjectKey{Type: "Codeunit", ID: 50100}, text: unrepresentable, wantErr: "cannot be encoded"},
		{name: "schema_sync_no_table", key: ObjectKey{Type: "Table", ID: 50100}, text: "OBJECT Table 50100 Test Table\r\n{\r\n  PROPERTIES {}\r\n  FIELDS {}\r\n  CODE\r\n  {\r\n    BEGIN\r\n    END.\r\n  }\r\n}\r\n", tweak: noSync("no"), wantSync: true},
		{name: "schema_sync_force", key: ObjectKey{Type: "Codeunit", ID: 50100}, text: okText, tweak: noSync("force"), wantSync: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := newSnapshotEnv(t, fakeExe, fakeScenario{}, tc.tweak)
			before := dirContents(t, env.root)

			err := env.runner.ValidateSnapshot(tc.text, tc.key, true)
			requireSnapshotError(t, err, tc.wantErr, tc.wantSync)

			res, err := env.runner.ImportSnapshot(ctx, tc.key, tc.text, false)
			requireSnapshotError(t, err, tc.wantErr, tc.wantSync)
			if res.OK || len(res.Diagnostics) != 0 {
				t.Fatalf("rejected import must not report a finsql outcome: %+v", res)
			}
			if invs := env.invocations(t); len(invs) != 0 {
				t.Fatalf("finsql must not be started for rejected input: %+v", invs)
			}
			env.requireNoSideEffects(t, before)
		})
	}
}

func requireSnapshotError(t *testing.T, err error, wantSubstr string, wantSync bool) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error containing %q", wantSubstr)
	}
	if wantSync {
		if !errors.Is(err, ErrSchemaSyncNotYes) {
			t.Fatalf("expected ErrSchemaSyncNotYes, got %v", err)
		}
		return
	}
	if !strings.Contains(err.Error(), wantSubstr) {
		t.Fatalf("error = %v, want it to contain %q", err, wantSubstr)
	}
}

func TestCompileExistingRejectsInvalidRequestsWithoutSideEffects(t *testing.T) {
	fakeExe := buildFakeFinsql(t)
	ctx := context.Background()
	cases := []struct {
		name     string
		key      ObjectKey
		tweak    func(*config.FinsqlConfig)
		wantErr  string
		wantSync bool
	}{
		{name: "zero_id", key: ObjectKey{Type: "Codeunit", ID: 0}, wantErr: "must be > 0"},
		{name: "unknown_type", key: ObjectKey{Type: "Unknown", ID: 50100}, wantErr: "invalid NAV object type"},
		{name: "schema_sync_no_table", key: ObjectKey{Type: "Table", ID: 50100}, tweak: func(c *config.FinsqlConfig) { c.SynchronizeSchemaChanges = "no" }, wantSync: true},
		{name: "schema_sync_force", key: ObjectKey{Type: "Codeunit", ID: 50100}, tweak: func(c *config.FinsqlConfig) { c.SynchronizeSchemaChanges = "force" }, wantSync: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := newSnapshotEnv(t, fakeExe, fakeScenario{}, tc.tweak)
			before := dirContents(t, env.root)

			res, err := env.runner.CompileExisting(ctx, tc.key)
			requireSnapshotError(t, err, tc.wantErr, tc.wantSync)
			if res.OK {
				t.Fatalf("rejected compile must not be OK: %+v", res)
			}
			if invs := env.invocations(t); len(invs) != 0 {
				t.Fatalf("finsql must not be started for rejected request: %+v", invs)
			}
			env.requireNoSideEffects(t, before)
		})
	}
}

func TestSnapshotFinsqlFailuresAreNotTrusted(t *testing.T) {
	fakeExe := buildFakeFinsql(t)
	ctx := context.Background()
	text := snapshotObjectText(50100, "Sales Helper")
	key := ObjectKey{Type: "Codeunit", ID: 50100}

	t.Run("import_log_error_with_exit_zero", func(t *testing.T) {
		env := newSnapshotEnv(t, fakeExe, fakeScenario{ImportLogPath: fixturePath(t, "rus_import_error.log")}, nil)
		before := dirContents(t, env.root)

		res, err := env.runner.ImportSnapshot(ctx, key, text, true)
		if err != nil {
			t.Fatalf("ImportSnapshot: %v", err)
		}
		if res.OK || res.ExitCode != 0 || len(res.Diagnostics) == 0 {
			t.Fatalf("log error must fail the import despite exit 0: %+v", res)
		}
		if res.Diagnostics[0].Severity != "error" {
			t.Fatalf("diagnostic = %+v", res.Diagnostics[0])
		}
		if invs := env.invocations(t); len(invs) != 1 || invs[0].Command != "importobjects" {
			t.Fatalf("invocations = %+v, want one importobjects", invs)
		}
		env.requireNoSideEffects(t, before)
	})

	t.Run("compile_log_error_with_exit_zero", func(t *testing.T) {
		env := newSnapshotEnv(t, fakeExe, fakeScenario{CompileLogPath: fixturePath(t, "rus_compile_error.log")}, nil)
		before := dirContents(t, env.root)

		res, err := env.runner.CompileExisting(ctx, key)
		if err != nil {
			t.Fatalf("CompileExisting: %v", err)
		}
		if res.OK || res.ExitCode != 0 || len(res.Diagnostics) == 0 {
			t.Fatalf("log error must fail the compile despite exit 0: %+v", res)
		}
		if invs := env.invocations(t); len(invs) != 1 || invs[0].Command != "compileobjects" {
			t.Fatalf("invocations = %+v, want one compileobjects", invs)
		}
		env.requireNoSideEffects(t, before)
	})

	t.Run("missing_navcommandresult", func(t *testing.T) {
		env := newSnapshotEnv(t, fakeExe, fakeScenario{OmitNavResult: true}, nil)
		before := dirContents(t, env.root)

		res, err := env.runner.ImportSnapshot(ctx, key, text, true)
		if err != nil {
			t.Fatalf("ImportSnapshot: %v", err)
		}
		if res.OK || len(res.Diagnostics) == 0 || !strings.Contains(res.Diagnostics[0].Message, "navcommandresult.txt") {
			t.Fatalf("missing navcommandresult.txt must fail: %+v", res)
		}
		env.requireNoSideEffects(t, before)
	})
}

func objectWithBlockHeaderLine(id int, name, marker string) string {
	text := strings.ReplaceAll(snapshotObjectText(id, name), "\r\n", "\n")
	return strings.Replace(text, "\n  CODE\n  {\n", "\n  CODE\n  {\n    /*\n"+marker+"\n    */\n", 1)
}

func objectWithRawSectionHeaderLine(id int, name, section, marker string) string {
	text := strings.TrimRight(strings.ReplaceAll(snapshotObjectText(id, name), "\r\n", "\n"), "\n")
	closeIdx := strings.LastIndex(text, "\n}")
	if closeIdx < 0 {
		panic("sample object has no closing brace")
	}
	insert := "\n  " + section + "\n  {\n" + marker + "\n    END_OF_" + section + "\n  }"
	return text[:closeIdx] + insert + text[closeIdx:] + "\n"
}

func expectedBatchExportText(t *testing.T, text string) string {
	t.Helper()
	cleaned, err := CleanForExport(text)
	if err != nil {
		t.Fatalf("CleanForExport: %v", err)
	}
	cleaned = strings.TrimLeft(cleaned, "\r\n")
	if strings.TrimSpace(cleaned) != "" {
		cleaned = strings.TrimRight(cleaned, " \t\r\n") + "\r\n"
	}
	return cleaned
}

func TestExportObjectsBatchKeepsHeaderTextInsideBlocks(t *testing.T) {
	fakeExe := buildFakeFinsql(t)
	second := snapshotObjectText(50101, "CU Two")
	cases := []struct {
		name  string
		first string
	}{
		{"block_comment", objectWithBlockHeaderLine(50100, "CU One", "OBJECT Table 18 Customer")},
		{"rdldata", objectWithRawSectionHeaderLine(50100, "CU One", "RDLDATA", "OBJECT Table 18 Customer")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			combined := tc.first + "\r\n" + second
			exportSrc := filepath.Join(t.TempDir(), "batch.txt")
			if err := os.WriteFile(exportSrc, []byte(combined), 0o600); err != nil {
				t.Fatal(err)
			}
			env := newSnapshotEnv(t, fakeExe, fakeScenario{ExportSourcePath: exportSrc}, func(c *config.FinsqlConfig) {
				c.Encoding = "utf-8"
			})
			keys := []ObjectKey{{Type: "Codeunit", ID: 50100}, {Type: "Codeunit", ID: 50101}}
			got, err := env.runner.ExportObjectsBatch(context.Background(), keys)
			if err != nil {
				t.Fatalf("ExportObjectsBatch: %v", err)
			}
			if len(got) != 2 {
				t.Fatalf("exported count = %d, want 2: %+v", len(got), got)
			}
			for key, wantText := range map[ObjectKey]string{
				{Type: "Codeunit", ID: 50100}: tc.first,
				{Type: "Codeunit", ID: 50101}: second,
			} {
				want := expectedBatchExportText(t, wantText)
				if got[key] != want {
					t.Fatalf("object %v was truncated or changed:\ngot:\n%s\nwant:\n%s", key, got[key], want)
				}
			}
			invs := env.invocations(t)
			if len(invs) != 1 || invs[0].Command != "exportobjects" ||
				invs[0].Params["filter"] != "Type=Codeunit;ID=50100|50101" {
				t.Fatalf("invocations = %+v, want one batch exportobjects without fallback", invs)
			}
		})
	}
}

func TestSplitExportObjectsBoundaries(t *testing.T) {
	t.Run("three_normal_objects", func(t *testing.T) {
		objects := []string{
			snapshotObjectText(50100, "CU One"),
			snapshotObjectText(50101, "CU Two"),
			snapshotObjectText(50102, "CU Three"),
		}
		combined := strings.Join(objects, "\r\n")
		chunks := splitExportObjects(combined)
		if len(chunks) != 3 {
			t.Fatalf("chunks = %d, want 3", len(chunks))
		}
		for i, objText := range objects {
			want := strings.TrimRight(objText, " \t\r\n") + "\r\n"
			if chunks[i] != want {
				t.Fatalf("chunk %d:\ngot:\n%s\nwant:\n%s", i, chunks[i], want)
			}
		}
	})

	t.Run("object_text_inside_wordlayout", func(t *testing.T) {
		objText := objectWithRawSectionHeaderLine(50102, "Custom Report", "WORDLAYOUT", "OBJECT Table 18 Customer")
		if !singleNAVObject(objText) {
			t.Fatal("singleNAVObject rejected OBJECT text inside WORDLAYOUT")
		}
		chunks := splitExportObjects(objText)
		if len(chunks) != 1 {
			t.Fatalf("chunks = %d, want 1: %#v", len(chunks), chunks)
		}
		want := strings.TrimRight(objText, " \t\r\n") + "\r\n"
		if chunks[0] != want {
			t.Fatalf("chunk changed:\ngot:\n%s\nwant:\n%s", chunks[0], want)
		}
		if !completeNAVObject(chunks[0]) {
			t.Fatal("completeNAVObject rejected object with OBJECT text inside WORDLAYOUT")
		}
	})
}

// cancelAfterChecksContext returns nil from Err for a fixed number of checks
// and then reports err, simulating cancellation that happens mid-operation.
type cancelAfterChecksContext struct {
	remaining atomic.Int32
	err       error
}

func (c *cancelAfterChecksContext) Deadline() (time.Time, bool) { return time.Time{}, false }
func (c *cancelAfterChecksContext) Done() <-chan struct{}       { return nil }
func (c *cancelAfterChecksContext) Value(key any) any           { return context.Background().Value(key) }
func (c *cancelAfterChecksContext) Err() error {
	if c.remaining.Add(-1) < 0 {
		return c.err
	}
	return nil
}

func TestExportObjectsBatchCancellationStopsFallbackLoop(t *testing.T) {
	fakeExe := buildFakeFinsql(t)
	exportSrc := filepath.Join(t.TempDir(), "batch.txt")
	if err := os.WriteFile(exportSrc, []byte(snapshotObjectText(50100, "CU One")), 0o600); err != nil {
		t.Fatal(err)
	}
	env := newSnapshotEnv(t, fakeExe, fakeScenario{ExportSourcePath: exportSrc}, nil)

	ctx := &cancelAfterChecksContext{err: context.Canceled}
	ctx.remaining.Store(2)
	keys := []ObjectKey{{Type: "Codeunit", ID: 50100}, {Type: "Codeunit", ID: 50101}}
	got, err := env.runner.ExportObjectsBatch(ctx, keys)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ExportObjectsBatch error = %v, want context.Canceled (result=%+v)", err, got)
	}
	if _, ok := got[ObjectKey{Type: "Codeunit", ID: 50101}]; ok {
		t.Fatalf("cancelled batch must not export missing key: %+v", got)
	}
	invs := env.invocations(t)
	if len(invs) != 1 || invs[0].Command != "exportobjects" ||
		invs[0].Params["filter"] != "Type=Codeunit;ID=50100|50101" {
		t.Fatalf("invocations = %+v, want only the batch export (no single fallback)", invs)
	}
}

func TestExportObjectsBatchGroupsByType(t *testing.T) {
	fakeExe := buildFakeFinsql(t)
	ctx := context.Background()

	combined := snapshotObjectText(50100, "CU One") + "\r\n" + snapshotObjectText(50101, "CU Two")
	exportSrc := filepath.Join(t.TempDir(), "batch.txt")
	if err := os.WriteFile(exportSrc, []byte(combined), 0o600); err != nil {
		t.Fatal(err)
	}
	env := newSnapshotEnv(t, fakeExe, fakeScenario{ExportSourcePath: exportSrc}, nil)

	keys := []ObjectKey{
		{Type: "Codeunit", ID: 50101},
		{Type: "Codeunit", ID: 50100},
		{Type: "Codeunit", ID: 50100}, // duplicate
	}
	got, err := env.runner.ExportObjectsBatch(ctx, keys)
	if err != nil {
		t.Fatalf("ExportObjectsBatch: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("exported count = %d, want 2", len(got))
	}
	if !strings.Contains(got[ObjectKey{Type: "Codeunit", ID: 50100}], "CU One") ||
		!strings.Contains(got[ObjectKey{Type: "Codeunit", ID: 50101}], "CU Two") {
		t.Fatalf("unexpected batch contents: %+v", got)
	}
	invs := env.invocations(t)
	if len(invs) != 1 || invs[0].Command != "exportobjects" || invs[0].Params["filter"] != "Type=Codeunit;ID=50100|50101" {
		t.Fatalf("invocations = %+v, want 1 batch exportobjects", invs)
	}
}
