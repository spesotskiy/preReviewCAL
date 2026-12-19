package cli

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"prereviewcal/internal/config"
	"prereviewcal/internal/objectfile"
)

// Zed chooses a language before starting an extension's WASM or LSP. Materialize
// the project's associations in file_types, never in global editor settings.
func runZedCommand(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("zed", flag.ContinueOnError)
	flags.SetOutput(stderr)
	write := flags.Bool("write", false, "update only file_types.C/AL in the project's .zed/settings.json")
	flags.Usage = func() {
		fmt.Fprintln(stderr, "Usage: prereviewcal zed [--write] [project-directory]")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	if flags.NArg() > 1 {
		flags.Usage()
		return 2
	}
	root, err := filepath.Abs(flags.Arg(0))
	if err == nil {
		err = zedSettings(root, *write, stdout)
	}
	if err != nil {
		fmt.Fprintln(stderr, "zed:", err)
		return 2
	}
	return 0
}

func zedSettings(root string, write bool, out io.Writer) error {
	info, err := os.Stat(root)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("expected project directory: %s", root)
	}
	cfg := config.Default()
	if path := projectConfigPath(root); path != "" {
		cfg, err = config.Load(path)
		if err != nil {
			return err
		}
	}
	patterns, err := zedPatterns(root, cfg.FileNaming)
	if err != nil {
		return err
	}
	dir := filepath.Join(root, ".zed")
	settingsPath := filepath.Join(dir, "settings.json")
	settings := map[string]json.RawMessage{}
	fileTypes := map[string]json.RawMessage{}
	var original []byte
	if write {
		if info, err := os.Lstat(dir); err == nil && !info.IsDir() {
			return fmt.Errorf("expected real directory: %s", dir)
		}
		original, err = os.ReadFile(settingsPath)
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		if err == nil {
			if json.Unmarshal(original, &settings) != nil || settings == nil {
				return fmt.Errorf("%s must be a JSON object; run without --write to merge manually", settingsPath)
			}
			if raw, ok := settings["file_types"]; ok && (json.Unmarshal(raw, &fileTypes) != nil || fileTypes == nil) {
				return fmt.Errorf("file_types must be an object in %s", settingsPath)
			}
		}
	}
	fileTypes["C/AL"], err = json.Marshal(patterns)
	if err != nil {
		return err
	}
	settings["file_types"], err = json.Marshal(fileTypes)
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if !write {
		_, err = out.Write(data)
		return err
	}
	if !bytes.Equal(data, original) {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return err
		}
		if err := writeFileSafely(settingsPath, data, original != nil); err != nil {
			return err
		}
	}
	_, err = fmt.Fprintln(out, settingsPath)
	return err
}

var zedToken = regexp.MustCompile(`\{(?:prefix|type|id|name)\}|.`)

func zedPatterns(root string, naming config.FileNamingConfig) ([]string, error) {
	// Globset lacks a numeric repetition operator. Enumerate the lengths of
	// decimal NAV IDs instead of accepting strings such as "c1notes".
	var widths []string
	for i := 1; i <= 10; i++ {
		widths = append(widths, strings.Repeat("[0-9]", i))
	}
	ids := "{" + strings.Join(widths, ",") + "}"
	patterns := map[string]bool{}
	tmpl := naming.EffectiveTemplate()
	for typ, prefix := range naming.TypePrefixes {
		if prefix == "" && strings.Contains(tmpl, "{prefix}") {
			continue
		}
		parts := map[string]string{"{prefix}": zedLiteral(prefix), "{type}": zedLiteral(typ), "{id}": ids, "{name}": "?*"}
		glob := zedToken.ReplaceAllStringFunc(tmpl, func(part string) string {
			if value, ok := parts[part]; ok {
				return value
			}
			return zedLiteral(part)
		})
		patterns["**/"+glob] = true
	}

	// For nonstandard names Zed cannot combine a suffix with first_line_pattern.
	// Add only existing exports with a verified header and matching extension.
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", ".zed", ".prereviewcal":
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || !naming.IsObjectFile(path) {
			return nil
		}
		if _, _, _, ok := naming.ParseFilename(d.Name()); ok {
			return nil
		}
		_, _, _, ok, err := objectfile.ReadHeader(path)
		if err != nil {
			return err
		}
		if ok {
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			patterns["**/"+zedLiteral(filepath.ToSlash(rel))] = true
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	result := make([]string, 0, len(patterns))
	for p := range patterns {
		result = append(result, p)
	}
	sort.Strings(result)
	return result, nil
}

func zedLiteral(s string) string {
	var b strings.Builder
	for _, r := range s {
		lo, hi := unicode.ToLower(r), unicode.ToUpper(r)
		switch {
		// Globset character classes match bytes. Use whole UTF-8 alternatives.
		case lo != hi && (lo > unicode.MaxASCII || hi > unicode.MaxASCII):
			fmt.Fprintf(&b, "{%c,%c}", lo, hi)
		case lo != hi:
			fmt.Fprintf(&b, "[%c%c]", lo, hi)
		case strings.ContainsRune("*?[]{}", r):
			fmt.Fprintf(&b, "[%c]", r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}
