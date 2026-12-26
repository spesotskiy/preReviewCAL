// Package i18n provides a minimal bilingual (English / Russian) message
// catalog used by CLI output, GitLab review comments and localized diagnostic
// messages.
//
// The package imports ONLY the Go standard library: every internal package
// (config, rules, uniqueness, report, cli, ...) may depend on it without any
// risk of an import cycle.
//
// Catalog entries live in separate catalog_*.go files, each registering its
// keys from init() via registerCatalog (duplicate keys panic at startup so
// independently developed catalog files cannot silently collide).
package i18n

import (
	"fmt"
	"sort"
	"strings"
)

// Supported language codes (locale-neutral identifiers, unrelated to the
// C/AL TextConst language codes configured via textConst.languages).
const (
	LangRUS     = "rus"
	LangENU     = "enu"
	DefaultLang = LangRUS
)

// Entry is one catalog row: parallel English and Russian format templates.
// Both template strings must accept the same arguments (same number and
// compatible fmt verbs), verified by i18n_test.go.
//
// Auto-fixable diagnostics also carry ProblemENU / ProblemRUS: present-tense
// problem descriptions rendered in pre-fix contexts (`check`, JSON/CodeQuality
// reports, GitLab MR comments, `fix --diff`), while ENU / RUS describe the
// applied fix in past tense (`fix`). When ProblemENU / ProblemRUS are empty,
// FormatProblem falls back to ENU / RUS.
type Entry struct {
	ENU        string
	RUS        string
	ProblemENU string
	ProblemRUS string
}

// catalog maps a stable message key to its language variants.
var catalog = map[string]Entry{}

// registerCatalog merges entries into the catalog, panicking on duplicate
// keys so parallel catalog files fail fast at init instead of silently
// shadowing each other.
func registerCatalog(entries map[string]Entry) {
	for k, v := range entries {
		if _, exists := catalog[k]; exists {
			panic(fmt.Sprintf("i18n: duplicate catalog key %q", k))
		}
		catalog[k] = v
	}
}

// Normalize maps any user-supplied language value to "rus" or "enu"
// (trimming spaces, case-insensitive); anything unknown falls back to
// DefaultLang.
func Normalize(lang string) string {
	if strings.EqualFold(strings.TrimSpace(lang), LangENU) {
		return LangENU
	}
	return LangRUS
}

// Lookup returns the catalog entry registered under key.
func Lookup(key string) (Entry, bool) {
	e, ok := catalog[key]
	return e, ok
}

// Format renders the catalog template for key in lang with args. When the key
// is not in the catalog, key is returned unchanged. With zero args the raw
// template is returned without calling fmt.Sprintf, so templates containing
// literal % characters survive untouched.
func Format(lang, key string, args ...any) string {
	e, ok := catalog[key]
	if !ok {
		return key
	}
	tmpl := e.RUS
	if Normalize(lang) == LangENU {
		tmpl = e.ENU
	}
	if len(args) == 0 {
		return tmpl
	}
	return fmt.Sprintf(tmpl, args...)
}

// FormatENU renders key with the English template (canonical output used for
// Diagnostic.Message and similar stored strings).
func FormatENU(key string, args ...any) string {
	return Format(LangENU, key, args...)
}

// FormatRUS renders key with the Russian template.
func FormatRUS(key string, args ...any) string {
	return Format(LangRUS, key, args...)
}

// Message renders the localized template for key when the key is non-empty
// and present in the catalog; otherwise it returns fallback verbatim (used
// for legacy / dynamically composed messages that were never registered).
func Message(lang, key string, args []any, fallback string) string {
	if key != "" {
		if _, ok := catalog[key]; ok {
			return Format(lang, key, args...)
		}
	}
	return fallback
}

// FormatProblem renders the pre-fix problem template for key in lang with args.
// If the entry has no separate ProblemENU/ProblemRUS variant, it falls back to
// ENU/RUS. Unknown keys are returned unchanged.
func FormatProblem(lang, key string, args ...any) string {
	e, ok := catalog[key]
	if !ok {
		return key
	}
	var tmpl string
	if Normalize(lang) == LangENU {
		tmpl = e.ProblemENU
		if tmpl == "" {
			tmpl = e.ENU
		}
	} else {
		tmpl = e.ProblemRUS
		if tmpl == "" {
			tmpl = e.RUS
		}
	}
	if len(args) == 0 {
		return tmpl
	}
	return fmt.Sprintf(tmpl, args...)
}

// FormatProblemENU renders the English pre-fix problem template for key.
func FormatProblemENU(key string, args ...any) string {
	return FormatProblem(LangENU, key, args...)
}

// FormatProblemRUS renders the Russian pre-fix problem template for key.
func FormatProblemRUS(key string, args ...any) string {
	return FormatProblem(LangRUS, key, args...)
}

// ProblemMessage renders the localized pre-fix problem template for key when
// key is non-empty and present in the catalog; otherwise it returns fallback.
func ProblemMessage(lang, key string, args []any, fallback string) string {
	if key != "" {
		if _, ok := catalog[key]; ok {
			return FormatProblem(lang, key, args...)
		}
	}
	return fallback
}

// NavSyncMessage renders the localized human-readable text for a stable NAV
// Sync machine code (see catalog_navsync.go) in lang ("rus"/"enu", with the
// usual fallback to Russian). The code is trimmed and upper-cased, so
// matching is case-insensitive. An empty or unknown code renders the UNKNOWN
// message instead of leaking the raw code to the user.
func NavSyncMessage(lang, code string) string {
	key, ok := navSyncCodeToKey[strings.ToUpper(strings.TrimSpace(code))]
	if !ok {
		key = navSyncCodeToKey[NavSyncCodeUnknown]
	}
	return Format(lang, key)
}

// NavSyncCodes returns every stable NAV Sync machine code in contract order.
// The returned slice is a copy; mutating it does not affect the catalog.
func NavSyncCodes() []string {
	codes := make([]string, len(navSyncCodeOrder))
	copy(codes, navSyncCodeOrder)
	return codes
}

// AllKeys returns every registered catalog key in sorted order.
func AllKeys() []string {
	keys := make([]string, 0, len(catalog))
	for k := range catalog {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
