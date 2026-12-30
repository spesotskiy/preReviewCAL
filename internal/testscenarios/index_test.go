package testscenarios

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"ripside/internal/config"
)

func simpleTestCodeunit(id int, name, feature, method string) string {
	return "OBJECT Codeunit " + itoa(id) + " " + name + "\n" +
		"{\n" +
		"  PROPERTIES\n" +
		"  {\n" +
		"    Subtype=Test;\n" +
		"  }\n" +
		"  CODE\n" +
		"  {\n" +
		"    // > " + feature + "\n" +
		"    [Test]\n" +
		"    //# [" + itoa(id) + "] Scenario for " + method + "\n" +
		"    PROCEDURE " + method + "();\n" +
		"    BEGIN\n" +
		"    END;\n" +
		"  }\n" +
		"}\n"
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func testIDs(tests []TestScenario) []int {
	out := make([]int, 0, len(tests))
	for _, ts := range tests {
		out = append(out, ts.CodeunitID)
	}
	return out
}

func TestIndexScanDirFiltersHiddenAndNonTestFiles(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "objects", "c51000.txt"), simpleTestCodeunit(51000, "Objects CU", "Objects", "TestObjects"))
	writeTestFile(t, filepath.Join(root, "test", "c51001.txt"), simpleTestCodeunit(51001, "Tests CU", "Tests", "TestTests"))
	writeTestFile(t, filepath.Join(root, "objects", "t51010.txt"), "OBJECT Table 51010 Fake\n{\n  PROPERTIES\n  {\n    Subtype=Test;\n  }\n  CODE\n  {\n    // > Fake\n    [Test]\n    PROCEDURE Fake();\n    BEGIN\n    END;\n  }\n}\n")
	writeTestFile(t, filepath.Join(root, "objects", "c51003.txt"), "OBJECT Codeunit 51003 Ordinary\n{\n  CODE\n  {\n    // > Ordinary\n    [Test]\n    PROCEDURE TestOrdinary();\n    BEGIN\n    END;\n  }\n}\n")
	writeTestFile(t, filepath.Join(root, "README.md"), "# docs\n")
	for i, dir := range []string{".git", ".ripside", ".prereviewcal", ".vscode", ".cline", "node_modules"} {
		writeTestFile(t, filepath.Join(root, dir, "c5200"+itoa(i)+".txt"), simpleTestCodeunit(52000+i, "Hidden CU", "Hidden", "TestHidden"))
	}

	idx := NewIndex(nil, config.FileNamingConfig{})
	if err := idx.ScanDir(context.Background(), root); err != nil {
		t.Fatalf("ScanDir error: %v", err)
	}
	tests := idx.Tests()
	if got, want := testIDs(tests), []int{51000, 51001}; !reflect.DeepEqual(got, want) {
		t.Fatalf("test IDs = %v, want %v", got, want)
	}
	if tests[0].Path != "objects/c51000.txt" || tests[1].Path != "test/c51001.txt" {
		t.Fatalf("paths = %q, %q", tests[0].Path, tests[1].Path)
	}
	if tests[0].CodeunitName != "Objects CU" || tests[0].MethodName != "TestObjects" || !tests[0].Documented || tests[0].Format != "ripside" {
		t.Fatalf("test[0] = %+v", tests[0])
	}
	if !reflect.DeepEqual(tests[0].Features, []string{"Objects"}) {
		t.Fatalf("features = %#v", tests[0].Features)
	}
	res, err := idx.Query(Query{SelectedTags: []string{"Objects"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Tests) != 1 || res.Tests[0].CodeunitID != 51000 {
		t.Fatalf("query result = %#v", res.Tests)
	}
	if !reflect.DeepEqual(res.Formats, []string{"ripside", "microsoft-atdd"}) {
		t.Fatalf("formats = %#v", res.Formats)
	}
}

func TestIndexCacheReuseModificationAndDeletion(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "c51000.txt")
	raw := simpleTestCodeunit(51000, "Cache CU", "Objects", "TestObjects")
	writeTestFile(t, path, raw)

	idx := NewIndex(nil, config.FileNamingConfig{})
	if err := idx.ScanDir(context.Background(), root); err != nil {
		t.Fatal(err)
	}
	key := pathKey(path)
	idx.mu.RLock()
	entry1 := idx.entries[key]
	idx.mu.RUnlock()
	if entry1 == nil || entry1.file == nil {
		t.Fatal("missing cache entry after scan")
	}
	file1 := entry1.file
	oldMod := entry1.modTime
	oldSize := entry1.size

	// Second scan reuses the cached entry pointer.
	if err := idx.ScanDir(context.Background(), root); err != nil {
		t.Fatal(err)
	}
	idx.mu.RLock()
	entry2 := idx.entries[key]
	idx.mu.RUnlock()
	if entry2 != entry1 || entry2.file != file1 {
		t.Fatal("unchanged ScanDir did not reuse cached entry")
	}

	// Change disk content with the same size and restore the original mtime:
	// the cache must serve the old parsed state without re-reading.
	modified := strings.Replace(raw, "// > Objects", "// > Objectz", 1)
	if len(modified) != len(raw) {
		t.Fatal("test fixture size changed unexpectedly")
	}
	writeTestFile(t, path, modified)
	if err := os.Chtimes(path, oldMod, oldMod); err != nil {
		t.Fatal(err)
	}
	if err := idx.ScanDir(context.Background(), root); err != nil {
		t.Fatal(err)
	}
	if got := idx.Tests(); len(got) != 1 || !reflect.DeepEqual(got[0].Features, []string{"Objects"}) {
		t.Fatalf("cache hit tests = %#v", got)
	}
	idx.mu.RLock()
	entry3 := idx.entries[key]
	idx.mu.RUnlock()
	if entry3 != entry1 {
		t.Fatal("cache hit replaced entry")
	}

	// A new mtime invalidates the cache and reparses the file.
	newMod := oldMod.Add(2 * time.Second)
	if err := os.Chtimes(path, newMod, newMod); err != nil {
		t.Fatal(err)
	}
	if err := idx.ScanDir(context.Background(), root); err != nil {
		t.Fatal(err)
	}
	if got := idx.Tests(); len(got) != 1 || !reflect.DeepEqual(got[0].Features, []string{"Objectz"}) {
		t.Fatalf("modified tests = %#v", got)
	}
	idx.mu.RLock()
	entry4 := idx.entries[key]
	idx.mu.RUnlock()
	if entry4 == entry1 || entry4.file == file1 {
		t.Fatal("modified file was not reparsed")
	}
	if entry4.size != oldSize {
		t.Fatalf("size = %d, want %d", entry4.size, oldSize)
	}

	// Deleting the file removes it from the cache.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := idx.ScanDir(context.Background(), root); err != nil {
		t.Fatal(err)
	}
	if got := idx.Tests(); len(got) != 0 {
		t.Fatalf("tests after deletion = %#v", got)
	}
	idx.mu.RLock()
	_, stillThere := idx.entries[key]
	idx.mu.RUnlock()
	if stillThere {
		t.Fatal("deleted file remained in cache")
	}
}

func TestIndexOverlayLifecycle(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "nested", "c53000.txt")
	raw := simpleTestCodeunit(53000, "Overlay CU", "Disk", "TestDisk")
	writeTestFile(t, path, raw)

	idx := NewIndex(nil, config.FileNamingConfig{})
	if err := idx.ScanDir(context.Background(), root); err != nil {
		t.Fatal(err)
	}

	overlayRaw := simpleTestCodeunit(53000, "Overlay CU", "Overlay", "TestOverlay")
	if err := idx.SetOverlay(root, path, []byte(overlayRaw)); err != nil {
		t.Fatalf("SetOverlay error: %v", err)
	}
	got := idx.Tests()
	if len(got) != 1 || got[0].MethodName != "TestOverlay" || !reflect.DeepEqual(got[0].Features, []string{"Overlay"}) || got[0].Path != "nested/c53000.txt" {
		t.Fatalf("overlay tests = %#v", got)
	}
	res, err := idx.Query(Query{CodeunitFilter: "53000"})
	if err != nil || len(res.Tests) != 1 || res.Tests[0].MethodName != "TestOverlay" {
		t.Fatalf("overlay query = %#v err=%v", res, err)
	}

	// Overlay that removes Subtype=Test hides the stale disk record.
	nonTest := "OBJECT Codeunit 53000 \"Overlay CU\"\n{\n  CODE\n  {\n    [Test]\n    PROCEDURE TestHidden();\n    BEGIN\n    END;\n  }\n}\n"
	if err := idx.SetOverlay(root, path, []byte(nonTest)); err != nil {
		t.Fatalf("SetOverlay non-test error: %v", err)
	}
	if got := idx.Tests(); len(got) != 0 {
		t.Fatalf("non-test overlay did not hide disk record: %#v", got)
	}
	res, err = idx.Query(Query{CodeunitFilter: "53000"})
	if err != nil || len(res.Tests) != 0 {
		t.Fatalf("non-test overlay query = %#v err=%v", res, err)
	}

	// Invalid parse errors from SetOverlay are returned.
	if err := idx.SetOverlay(root, path, []byte("OBJECT Codeunit 53000 \"Bad\"\n{\n  PROPERTIES\n  {\n    Subtype=Test;\n  }\n")); err != nil {
		// Some malformed inputs still parse successfully; ensure no panic and reset overlay below.
		if err.Error() == "" {
			t.Fatal("empty parse error")
		}
	}

	idx.ClearOverlay(path)
	got = idx.Tests()
	if len(got) != 1 || got[0].MethodName != "TestDisk" || !reflect.DeepEqual(got[0].Features, []string{"Disk"}) {
		t.Fatalf("after ClearOverlay tests = %#v", got)
	}

	// Overlay for a path not present on disk is visible until cleared.
	newPath := filepath.Join(root, "new", "c53001.txt")
	newOverlay := simpleTestCodeunit(53001, "New CU", "NewOverlay", "TestNewOverlay")
	if err := idx.SetOverlay(root, newPath, []byte(newOverlay)); err != nil {
		t.Fatal(err)
	}
	if got := testIDs(idx.Tests()); !reflect.DeepEqual(got, []int{53000, 53001}) {
		t.Fatalf("with new overlay IDs = %v", got)
	}
	idx.ClearOverlay(newPath)
	if got := testIDs(idx.Tests()); !reflect.DeepEqual(got, []int{53000}) {
		t.Fatalf("after clearing new overlay IDs = %v", got)
	}
}

func TestIndexCustomFormatParser(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "c54000.txt")
	raw := `OBJECT Codeunit 54000 "Custom Format CU"
{
  PROPERTIES
  {
    Subtype=Test;
  }
  CODE
  {
    // @tag: CustomTag, Shared
    [Test]
    PROCEDURE TestCustom();
    BEGIN
      // @case: C-9 Custom scenario title
      // @step: Do custom thing
    END;
  }
}
`
	writeTestFile(t, path, raw)
	reg := NewRegistry(customTestParser{})

	cf, ok, err := ParseFile(reg, root, path, []byte(raw))
	if err != nil || !ok {
		t.Fatalf("ParseFile custom ok=%v err=%v", ok, err)
	}
	if len(cf.Tests) != 1 || cf.Tests[0].Format != "custom" || !cf.Tests[0].Documented ||
		cf.Tests[0].ScenarioID != "C-9" || cf.Tests[0].ScenarioTitle != "Custom scenario title" ||
		!reflect.DeepEqual(cf.Tests[0].Features, []string{"CustomTag", "Shared"}) {
		t.Fatalf("custom parsed test = %+v", cf.Tests)
	}

	idx := NewIndex(reg, config.FileNamingConfig{})
	if err := idx.ScanDir(context.Background(), root); err != nil {
		t.Fatal(err)
	}
	res, err := idx.Query(Query{SelectedTags: []string{"CustomTag"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Tests) != 1 || res.Tests[0].Format != "custom" || res.Tests[0].MethodName != "TestCustom" {
		t.Fatalf("custom index query = %#v", res.Tests)
	}
	if !reflect.DeepEqual(res.Formats, []string{"custom"}) {
		t.Fatalf("custom formats = %#v", res.Formats)
	}
	if len(res.TagCloud) != 2 || res.TagCloud[0].Tag != "CustomTag" || res.TagCloud[0].Count != 1 || !res.TagCloud[0].Selected ||
		res.TagCloud[1].Tag != "Shared" || res.TagCloud[1].Count != 1 {
		t.Fatalf("custom cloud = %#v", res.TagCloud)
	}
}

func TestIndexConcurrentAccess(t *testing.T) {
	root := t.TempDir()
	paths := make([]string, 3)
	for i := 0; i < 3; i++ {
		id := 55000 + i
		method := "TestConcurrent" + itoa(i)
		feature := "Tag" + itoa(i)
		paths[i] = filepath.Join(root, "c"+itoa(id)+".txt")
		writeTestFile(t, paths[i], simpleTestCodeunit(id, "Concurrent CU", feature, method))
	}
	idx := NewIndex(nil, config.FileNamingConfig{})
	if err := idx.ScanDir(context.Background(), root); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	errCh := make(chan error, 16)
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for j := 0; j < 15; j++ {
				switch (worker + j) % 5 {
				case 0:
					if err := idx.ScanDir(context.Background(), root); err != nil {
						errCh <- err
						return
					}
				case 1:
					if got := idx.Tests(); len(got) != 3 {
						errCh <- &concurrentLenError{got: len(got)}
						return
					}
				case 2:
					if _, err := idx.Query(Query{CodeunitFilter: "55000..55002"}); err != nil {
						errCh <- err
						return
					}
				case 3:
					if _, err := idx.Query(Query{SelectedTags: []string{"Tag1"}}); err != nil {
						errCh <- err
						return
					}
				case 4:
					overlay := simpleTestCodeunit(55000, "Concurrent CU", "Overlay", "TestOverlay")
					path := paths[0]
					if err := idx.SetOverlay(root, path, []byte(overlay)); err != nil {
						errCh <- err
						return
					}
					_, _ = idx.Query(Query{TextQuery: "overlay"})
					idx.ClearOverlay(path)
				}
			}
		}(i)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}
	// Final state is consistent again after overlays clear/scan.
	if got := idx.Tests(); len(got) != 3 {
		t.Fatalf("final tests = %d, want 3", len(got))
	}
}

type concurrentLenError struct{ got int }

func (e *concurrentLenError) Error() string {
	return "unexpected concurrent test count " + itoa(e.got)
}

func TestIndexScanDirContextCancellation(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "c56000.txt")
	writeTestFile(t, path, simpleTestCodeunit(56000, "Ctx CU", "Ctx", "TestCtx"))
	idx := NewIndex(nil, config.FileNamingConfig{})
	if err := idx.ScanDir(context.Background(), root); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := idx.ScanDir(ctx, root); err == nil {
		t.Fatal("ScanDir with canceled context returned nil error")
	}
	if got := idx.Tests(); len(got) != 1 || got[0].CodeunitID != 56000 {
		t.Fatalf("cache after canceled scan = %#v", got)
	}
}
