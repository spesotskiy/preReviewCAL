package i18n

import (
	"strings"
	"testing"
)

// wantNavSyncCodes pins the stable contract order from docs/NAV_SYNC_PLAN.md
// section 5.3; NavSyncCode* constants must carry exactly these strings.
var wantNavSyncCodes = []struct {
	code string
	cst  string
}{
	{"PLAN_STALE", NavSyncCodePlanStale},
	{"DB_BUSY", NavSyncCodeDBBusy},
	{"OBJECT_LOCKED", NavSyncCodeObjectLocked},
	{"UNSAVED_DOCUMENT", NavSyncCodeUnsavedDocument},
	{"CONFLICT", NavSyncCodeConflict},
	{"NO_BASE_OBJECT", NavSyncCodeNoBaseObject},
	{"IMPORT_FAILED", NavSyncCodeImportFailed},
	{"COMPILE_FAILED", NavSyncCodeCompileFailed},
	{"SCHEMA_SYNC_FAILED", NavSyncCodeSchemaSyncFailed},
	{"ACCESS_DENIED", NavSyncCodeAccessDenied},
	{"APPROVAL_REQUIRED", NavSyncCodeApprovalRequired},
	{"INVALID_REQUEST", NavSyncCodeInvalidRequest},
	{"DB_UNAVAILABLE", NavSyncCodeDBUnavailable},
	{"EXPORT_FAILED", NavSyncCodeExportFailed},
	{"VERIFY_FAILED", NavSyncCodeVerifyFailed},
	{"NOT_FOUND", NavSyncCodeNotFound},
	{"UNKNOWN_HISTORY", NavSyncCodeUnknownHistory},
	{"FILE_CHANGED", NavSyncCodeFileChanged},
	{"DB_CHANGED", NavSyncCodeDBChanged},
	{"MATCH", NavSyncCodeMatch},
	{"NEW_OBJECT", NavSyncCodeNewObject},
	{"DELETED", NavSyncCodeDeleted},
	{"UNCOMPILED", NavSyncCodeUncompiled},
	{"CANCELLED", NavSyncCodeCancelled},
	{"PARTIAL", NavSyncCodePartial},
	{"INVALID_CONFIG", NavSyncCodeInvalidConfig},
	{"INVALID_GIT", NavSyncCodeInvalidGit},
	{"STORAGE_ERROR", NavSyncCodeStorageError},
	{"UNKNOWN", NavSyncCodeUnknown},
	{"NEEDS_REVIEW", NavSyncCodeNeedsReview},
	{"BASE_REF_UNAVAILABLE", NavSyncCodeBaseRef},
}

func TestNavSyncCodesContract(t *testing.T) {
	codes := NavSyncCodes()
	if len(codes) != len(wantNavSyncCodes) {
		t.Fatalf("NavSyncCodes() has %d codes, want %d: %v", len(codes), len(wantNavSyncCodes), codes)
	}
	seen := map[string]bool{}
	for i, w := range wantNavSyncCodes {
		if w.cst != w.code {
			t.Errorf("constant %q does not match stable code %q", w.cst, w.code)
		}
		if codes[i] != w.code {
			t.Errorf("NavSyncCodes()[%d] = %q, want %q", i, codes[i], w.code)
		}
		if seen[w.code] {
			t.Errorf("duplicate NAV Sync code %q", w.code)
		}
		seen[w.code] = true

		key, ok := navSyncCodeToKey[w.code]
		if !ok {
			t.Errorf("code %q has no catalog key mapping", w.code)
			continue
		}
		entry, ok := Lookup(key)
		if !ok {
			t.Errorf("code %q: catalog key %q is not registered", w.code, key)
			continue
		}
		if entry.ENU == "" || entry.RUS == "" {
			t.Errorf("code %q: empty template (ENU=%q RUS=%q)", w.code, entry.ENU, entry.RUS)
		}
	}
	if len(navSyncCodeToKey) != len(wantNavSyncCodes) {
		t.Errorf("navSyncCodeToKey has %d entries, want %d", len(navSyncCodeToKey), len(wantNavSyncCodes))
	}

	// The returned slice must be a copy, not the shared backing array.
	codes[0] = "MUTATED"
	if NavSyncCodes()[0] != wantNavSyncCodes[0].code {
		t.Error("NavSyncCodes() exposes its backing slice")
	}
}

func TestNavSyncMessageBothLocales(t *testing.T) {
	for _, w := range wantNavSyncCodes {
		enu := NavSyncMessage(LangENU, w.code)
		rus := NavSyncMessage(LangRUS, w.code)
		if enu == "" || rus == "" {
			t.Errorf("code %s: empty localized message (ENU=%q RUS=%q)", w.code, enu, rus)
			continue
		}
		if enu == rus {
			t.Errorf("code %s: ENU and RUS messages are identical: %q", w.code, enu)
		}
		if strings.Contains(enu, "%!") || strings.Contains(rus, "%!") {
			t.Errorf("code %s: message contains a fmt error placeholder", w.code)
		}
		// The message must come from that code's own catalog entry.
		entry, _ := Lookup(navSyncCodeToKey[w.code])
		if enu != entry.ENU || rus != entry.RUS {
			t.Errorf("code %s: NavSyncMessage = (%q, %q), catalog = (%q, %q)", w.code, enu, rus, entry.ENU, entry.RUS)
		}
	}
}

func TestNavSyncMessageNormalizationAndFallback(t *testing.T) {
	// Code matching trims space and ignores case.
	if got, want := NavSyncMessage(LangENU, "  plan_stale "), NavSyncMessage(LangENU, "PLAN_STALE"); got != want {
		t.Errorf("NavSyncMessage with padded lowercase code = %q, want %q", got, want)
	}
	// Unknown/empty codes fall back to the UNKNOWN message in both locales.
	for _, code := range []string{"", "  ", "NOPE_NOT_A_CODE", "plan-stale"} {
		for _, lang := range []string{LangENU, LangRUS} {
			if got, want := NavSyncMessage(lang, code), NavSyncMessage(lang, NavSyncCodeUnknown); got != want {
				t.Errorf("NavSyncMessage(%q, %q) = %q, want UNKNOWN message %q", lang, code, got, want)
			}
		}
	}
	// Language normalization follows the catalog: enu (any case) is English,
	// everything else falls back to Russian.
	if got, want := NavSyncMessage("ENU", "CONFLICT"), NavSyncMessage(LangENU, "CONFLICT"); got != want {
		t.Errorf("uppercase ENU lang = %q, want %q", got, want)
	}
	for _, lang := range []string{"", "rus", "RUS", "deu"} {
		if got, want := NavSyncMessage(lang, "CONFLICT"), NavSyncMessage(LangRUS, "CONFLICT"); got != want {
			t.Errorf("lang %q = %q, want Russian fallback %q", lang, got, want)
		}
	}
}
