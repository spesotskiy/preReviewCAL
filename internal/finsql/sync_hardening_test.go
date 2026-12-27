package finsql

import (
	"strings"
	"testing"
	"time"

	"prereviewcal/internal/config"
)

func hardeningRunner(t *testing.T, tweak func(*config.FinsqlConfig)) *Runner {
	t.Helper()
	cfg := testFinsqlConfig()
	cfg.SynchronizeSchemaChanges = "yes"
	if tweak != nil {
		tweak(&cfg)
	}
	return NewRunner(cfg, WithClock(func() time.Time { return snapshotFixedNow }), WithLanguage("enu"))
}

func TestPrepareSnapshotRejectsSmuggledSecondObject(t *testing.T) {
	base := strings.ReplaceAll(pipelineSampleObject, "\r\n", "\n")
	key := ObjectKey{Type: "Codeunit", ID: 50100}
	extra := "OBJECT Codeunit 50999 Smuggled\n{\n}\n"
	cases := map[string]string{
		"bare_cr_before_object": strings.TrimRight(base, "\n") + "\r" + extra,
		"leading_space_object":  strings.TrimRight(base, "\n") + "\n  " + extra,
		"tab_indented_object":   strings.TrimRight(base, "\n") + "\n\t" + extra,
		"crlf_object":           strings.TrimRight(base, "\n") + "\r\n" + extra,
	}
	r := hardeningRunner(t, nil)
	for name, text := range cases {
		t.Run(name, func(t *testing.T) {
			err := r.ValidateSnapshot(text, key, true)
			requireSnapshotError(t, err, "single NAV object", false)
			if _, err := r.ImportSnapshot(t.Context(), key, text, true); err == nil || !strings.Contains(err.Error(), "single NAV object") {
				t.Fatalf("ImportSnapshot accepted smuggled object: %v", err)
			}
		})
	}
}

func TestPrepareSnapshotAllowsOBJECTTextInsideBlocks(t *testing.T) {
	base := strings.ReplaceAll(pipelineSampleObject, "\r\n", "\n")
	if !strings.Contains(base, "BEGIN") {
		t.Fatal("sample object has no BEGIN to host comments")
	}
	withComments := strings.Replace(base, "BEGIN", "BEGIN\n      // OBJECT Table 18 is only a line comment\n      {\nOBJECT Table 18\n      }", 1)
	r := hardeningRunner(t, nil)
	key := ObjectKey{Type: "Codeunit", ID: 50100}
	if err := r.ValidateSnapshot(withComments, key, true); err != nil {
		t.Fatalf("single object with OBJECT text in comments rejected: %v", err)
	}
	if err := r.ValidateSnapshot(base, key, false); err != nil {
		t.Fatalf("plain single object rejected: %v", err)
	}
}

func TestPrepareSnapshotUnrepresentableDateFormatDoesNotPanic(t *testing.T) {
	key := ObjectKey{Type: "Codeunit", ID: 50100}
	// The original object is cp866-clean; only the formatted Date= value
	// introduces the euro sign. The error must describe that character.
	r := hardeningRunner(t, func(c *config.FinsqlConfig) {
		c.DateFormat = "dd€MM€yyyy"
	})
	var err error
	func() {
		defer func() {
			if p := recover(); p != nil {
				t.Fatalf("prepareSnapshot panicked: %v", p)
			}
		}()
		err = r.ValidateSnapshot(pipelineSampleObject, key, true)
	}()
	requireSnapshotError(t, err, "not representable", false)
}
