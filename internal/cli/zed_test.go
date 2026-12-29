package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestZedAssociations(t *testing.T) {
	root := t.TempDir()
	settings := filepath.Join(root, ".zed", "settings.json")
	cfg := filepath.Join(root, ".ripside.json")
	writeFile(t, cfg, "{\"fileNaming\":{\"template\":\"{prefix}_{id}_{name}.navobj\",\"typePrefixes\":{\"Table\":\"TAB\"}}}")
	for name, body := range map[string]string{
		"copy.navobj": "\uFEFFOBJECT Table 18 Customer\n{",
		"copy.cal":    "OBJECT Table 18 Customer", "other.txt": "OBJECT Table 18 Customer",
		"memo.navobj": "Hello", "wrong.navobj": "OBJECT Table x Misspelled",
		"TAB_42_New.NAVOBJ": "",
	} {
		writeFile(t, filepath.Join(root, name), body)
	}
	var out, stderr bytes.Buffer
	if code := Run([]string{"zed", root}, &out, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, &stderr)
	}
	if _, err := os.Stat(filepath.Dir(settings)); !os.IsNotExist(err) {
		t.Fatalf("preview wrote project files: %v", err)
	}
	var generated struct {
		FileTypes map[string][]string `json:"file_types"`
	}
	if err := json.Unmarshal(out.Bytes(), &generated); err != nil {
		t.Fatal(err)
	}
	globs := generated.FileTypes["C/AL"]
	if len(globs) != 10 {
		t.Fatalf("expected nine type patterns + one fallback, got %v", globs)
	}
	if !strings.Contains(out.String(), "**/[tT][aA][bB]_{[0-9],") || !strings.Contains(out.String(), "**/[cC][oO][pP][yY].[nN][aA][vV][oO][bB][jJ]") {
		t.Fatalf("missing custom prefix or header fallback: %s", &out)
	}
	if err := os.Mkdir(filepath.Dir(settings), 0755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, settings, "{\"tab_size\":4,\"file_types\":{\"Other\":[\"*.extra\"],\"C/AL\":[\"*.old\"]}}")
	var previous string
	for i := 0; i < 2; i++ {
		out.Reset()
		if code := Run([]string{"zed", "--write", root}, &out, &stderr); code != 0 {
			t.Fatalf("exit %d: %s", code, &stderr)
		}
		got := readFile(t, settings)
		if strings.Contains(got, "*.old") || !strings.Contains(got, "*.extra") || !strings.Contains(got, "\"tab_size\": 4") || !strings.Contains(got, "**/[tT][aA][bB]_") {
			t.Fatalf("bad merge: %s", got)
		}
		if i > 0 && got != previous {
			t.Fatal("not idempotent")
		}
		previous = got
	}
	writeFile(t, cfg, "{\"fileNaming\":{\"template\":\"{type}-{id}.exp\"}}")
	if code := Run([]string{"zed", "--write", root}, &out, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, &stderr)
	}
	if got := readFile(t, settings); !strings.Contains(got, "**/[tT][aA][bB][lL][eE]-") || strings.Contains(got, "[nN][aA][vV]") {
		t.Fatalf("stale mapping: %s", got)
	}
}

func TestZedSettingsWriteRefusesMalformedInput(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, ".ripside.json"), "{}")
	var out, stderr bytes.Buffer
	if code := Run([]string{"zed", "--write", root}, &out, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, &stderr)
	}
	settings := filepath.Join(root, ".zed", "settings.json")
	if !strings.Contains(readFile(t, settings), " - ?*.[tT][xX][tT]") {
		t.Fatal("default extension missing")
	}
	for _, original := range []string{"{ // keep comment\n}", "null", "{\"file_types\":false}", "{\"file_types\":null}"} {
		writeFile(t, settings, original)
		if code := Run([]string{"zed", "--write", root}, &out, &stderr); code != 2 || readFile(t, settings) != original {
			t.Fatalf("damaged %q or wrong exit %d", original, code)
		}
	}
}

func TestZedSkipsHiddenDirectories(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, ".ripside.json"), `{"fileNaming":{"template":"{prefix}_{id}_{name}.navobj","typePrefixes":{"Table":"TAB"}}}`)
	body := "OBJECT Table 18 Customer\n{"
	for _, dir := range []string{".git", ".zed", ".ripside", ".prereviewcal"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(root, dir, "legacy.navobj"), body)
	}
	writeFile(t, filepath.Join(root, "visible.navobj"), body)
	var out bytes.Buffer
	if err := zedSettings(root, false, &out); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	if !strings.Contains(got, "**/[vV][iI][sS][iI][bB][lL][eE].[nN][aA][vV][oO][bB][jJ]") {
		t.Fatalf("visible export missing from generated globs: %s", got)
	}
	if strings.Contains(got, "[lL][eE][gG][aA][cC][yY].[nN][aA][vV][oO][bB][jJ]") {
		t.Fatalf("hidden directory exports must be skipped: %s", got)
	}
}

func TestZedProjectDefaultsAndUnicode(t *testing.T) {
	caller, root := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(caller, ".ripside.json"), `{"fileNaming":{"template":"{type}{id}.other"}}`)
	t.Chdir(caller)
	var out bytes.Buffer
	if err := zedSettings(root, false, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "[tT][xX][tT]") {
		t.Fatal("project without a config inherited the caller's template")
	}
	writeFile(t, filepath.Join(root, ".ripside.json"), `{"fileNaming":{"template":"[{prefix}]{id} - {name}.ДАТ"}}`)
	writeFile(t, filepath.Join(root, "копия.дат"), "OBJECT Table 18 Customer")
	out.Reset()
	if err := zedSettings(root, false, &out); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"[[][tT][]]", "{д,Д}{а,А}{т,Т}", "{к,К}{о,О}{п,П}{и,И}{я,Я}"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q in generated globs", want)
		}
	}
}
