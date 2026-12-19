package lsp

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"prereviewcal/internal/config"
	"prereviewcal/internal/rules"
)

func TestDebouncedDidChangeCoalescesRapidBurst(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, ".prereviewcal.json"), `{}`)
	var srv *Server
	c := startServer(t, func(s *Server) {
		srv = s
		s.SetDebounce(40 * time.Millisecond)
	})
	initializeServer(t, c, []string{"utf-16"}, root, nil)
	uri := PathToFileURI(filepath.Join(root, "c50110 - Demo.txt"))
	c.notify("textDocument/didOpen", map[string]any{
		"textDocument": map[string]any{
			"uri": uri, "languageId": "cal", "version": 1, "text": incrementalDoc,
		},
	})
	if p := recvPublish(t, c); p.Version == nil || *p.Version != 1 {
		t.Fatalf("initial publish version = %v, want 1", p.Version)
	}

	var runs atomic.Int32
	srv.SetAnalyzerHook(func(_ context.Context, _ DocumentSnapshot) error {
		runs.Add(1)
		return nil
	})

	for version := 2; version <= 6; version++ {
		c.notify("textDocument/didChange", map[string]any{
			"textDocument":   map[string]any{"uri": uri, "version": version},
			"contentChanges": []map[string]any{{"text": incrementalDoc}},
		})
	}
	p := recvPublish(t, c)
	if p.Version == nil || *p.Version != 6 {
		t.Fatalf("coalesced publish version = %v, want 6", p.Version)
	}
	if got := runs.Load(); got != 1 {
		t.Fatalf("analyzer ran %d times for burst of 5 didChange, want 1", got)
	}

	c.shutdown(2)
	c.notify("exit", nil)
	if code := c.waitExit(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
}

func TestCancelledInFlightTier1NeverPublishesObsoleteVersion(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, ".prereviewcal.json"), `{}`)
	var srv *Server
	c := startServer(t, func(s *Server) {
		srv = s
		s.SetDebounce(15 * time.Millisecond)
	})
	initializeServer(t, c, []string{"utf-16"}, root, nil)
	uri := PathToFileURI(filepath.Join(root, "c50110 - Demo.txt"))
	c.notify("textDocument/didOpen", map[string]any{
		"textDocument": map[string]any{
			"uri": uri, "languageId": "cal", "version": 1, "text": incrementalDoc,
		},
	})
	if p := recvPublish(t, c); p.Version == nil || *p.Version != 1 {
		t.Fatalf("initial publish version = %v, want 1", p.Version)
	}

	started := make(chan struct{}, 1)
	v2Done := make(chan struct{})
	var v2Once atomic.Bool
	srv.SetAnalyzerHook(func(ctx context.Context, snap DocumentSnapshot) error {
		if snap.Version == 2 && v2Once.CompareAndSwap(false, true) {
			started <- struct{}{}
			defer close(v2Done)
			<-ctx.Done()
			return ctx.Err()
		}
		return nil
	})

	// Version 2 still has the CAL012 issue; it will be cancelled while its
	// analyzer hook is blocked waiting for context cancellation.
	c.notify("textDocument/didChange", map[string]any{
		"textDocument":   map[string]any{"uri": uri, "version": 2},
		"contentChanges": []map[string]any{{"text": incrementalDoc}},
	})
	select {
	case <-started:
	case <-time.After(waitTimeout):
		t.Fatal("tier-1 run for version 2 did not start")
	}

	fixed := strings.Replace(incrementalDoc, "xl := 1;", "XL := 1;", 1)
	c.notify("textDocument/didChange", map[string]any{
		"textDocument":   map[string]any{"uri": uri, "version": 3},
		"contentChanges": []map[string]any{{"text": fixed}},
	})

	p := recvPublish(t, c)
	if p.Version == nil || *p.Version != 3 {
		t.Fatalf("first publish after cancellation = version %v, want 3 (obsolete version 2 must be dropped)", p.Version)
	}
	if hasCode(p.Diagnostics, "CAL012") {
		t.Fatalf("version 3 diagnostics still contain CAL012: %+v", p.Diagnostics)
	}
	select {
	case <-v2Done:
	case <-time.After(waitTimeout):
		t.Fatal("version 2 analyzer hook did not observe cancellation")
	}

	// A shutdown response must be the next message: no obsolete publish may be
	// queued behind version 3.
	c.shutdown(2)
	c.notify("exit", nil)
	if code := c.waitExit(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
}

func TestDidCloseCancelsPendingDebouncedRunAndPublishesEmpty(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, ".prereviewcal.json"), `{}`)
	var srv *Server
	c := startServer(t, func(s *Server) {
		srv = s
		s.SetDebounce(200 * time.Millisecond)
	})
	initializeServer(t, c, []string{"utf-16"}, root, nil)
	uri := PathToFileURI(filepath.Join(root, "c50110 - Demo.txt"))
	c.notify("textDocument/didOpen", map[string]any{
		"textDocument": map[string]any{
			"uri": uri, "languageId": "cal", "version": 1, "text": incrementalDoc,
		},
	})
	if p := recvPublish(t, c); p.Version == nil || *p.Version != 1 {
		t.Fatalf("initial publish version = %v, want 1", p.Version)
	}

	var runs atomic.Int32
	srv.SetAnalyzerHook(func(_ context.Context, _ DocumentSnapshot) error {
		runs.Add(1)
		return nil
	})

	c.notify("textDocument/didChange", map[string]any{
		"textDocument":   map[string]any{"uri": uri, "version": 2},
		"contentChanges": []map[string]any{{"text": incrementalDoc}},
	})
	c.notify("textDocument/didClose", map[string]any{
		"textDocument": map[string]any{"uri": uri},
	})

	m := c.recv()
	if m.Method != "textDocument/publishDiagnostics" {
		t.Fatalf("notification after didClose = %q, want textDocument/publishDiagnostics", m.Method)
	}
	if !strings.Contains(string(m.Params), `"diagnostics":[]`) {
		t.Fatalf("didClose params = %s, want empty diagnostics array", m.Params)
	}
	var closed PublishDiagnosticsParams
	if err := json.Unmarshal(m.Params, &closed); err != nil {
		t.Fatalf("decode didClose publish: %v", err)
	}
	if closed.URI != uri || closed.Version != nil || len(closed.Diagnostics) != 0 {
		t.Fatalf("didClose publish = %+v", closed)
	}

	key := CanonicalURI(uri)
	srv.scheduler.mu.Lock()
	_, hasTimer := srv.scheduler.timers[key]
	_, hasActive := srv.scheduler.active[key]
	srv.scheduler.mu.Unlock()
	if hasTimer || hasActive {
		t.Fatalf("didClose left scheduler state behind: timer=%v active=%v", hasTimer, hasActive)
	}
	if got := runs.Load(); got != 0 {
		t.Fatalf("debounced analysis ran %d times after didClose, want 0", got)
	}

	c.shutdown(2)
	c.notify("exit", nil)
	if code := c.waitExit(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if got := runs.Load(); got != 0 {
		t.Fatalf("debounced analysis ran %d times before exit, want 0", got)
	}
}

func TestSetTier2ResultMergesMatchingVersionAndDropsStale(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, ".prereviewcal.json"), `{}`)
	var srv *Server
	c := startServer(t, func(s *Server) { srv = s })
	initializeServer(t, c, []string{"utf-16"}, root, nil)
	uri := PathToFileURI(filepath.Join(root, "c50110 - Demo.txt"))
	c.notify("textDocument/didOpen", map[string]any{
		"textDocument": map[string]any{
			"uri": uri, "languageId": "cal", "version": 1, "text": incrementalDoc,
		},
	})
	p := recvPublish(t, c)
	if p.Version == nil || *p.Version != 1 || !hasCode(p.Diagnostics, "CAL012") {
		t.Fatalf("initial publish = %+v", p)
	}

	cfg := config.Default()
	tier2 := []rules.Diagnostic{{
		Rule:     config.RuleNoWith,
		Severity: rules.SeverityWarning,
		Start:    0,
		End:      6,
		Line:     1,
		Message:  "No WITH allowed",
	}}
	srv.SetTier2Result(uri, 1, tier2, cfg, false)
	p = recvPublish(t, c)
	if p.Version == nil || *p.Version != 1 {
		t.Fatalf("merged publish version = %v, want 1", p.Version)
	}
	if !hasCode(p.Diagnostics, "CAL012") {
		t.Fatalf("merged publish lost Tier-1 CAL012: %+v", p.Diagnostics)
	}
	wsDiag, ok := findDiag(p.Diagnostics, "CAL005")
	if !ok {
		t.Fatalf("merged publish missing Tier-2 CAL005: %+v", p.Diagnostics)
	}
	if wsDiag.Source != "prereviewcal" {
		t.Fatalf("Tier-2 CAL005 source = %q", wsDiag.Source)
	}

	// Stale Tier-2 results for an older version must be dropped silently.
	stale := []rules.Diagnostic{{
		Rule:     config.RuleNoWith,
		Severity: rules.SeverityError,
		Start:    0,
		End:      6,
		Line:     1,
		Message:  "stale result",
	}}
	srv.SetTier2Result(uri, 0, stale, cfg, false)
	srv.SetTier2Result(uri, 2, stale, cfg, false)

	// If either stale call published, c.shutdown would receive a publish
	// notification instead of the shutdown response.
	c.shutdown(2)
	c.notify("exit", nil)
	if code := c.waitExit(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
}

func TestShutdownCancelsInFlightTier1AndWaitsForWorkers(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, ".prereviewcal.json"), `{}`)
	var srv *Server
	c := startServer(t, func(s *Server) {
		srv = s
		s.SetDebounce(15 * time.Millisecond)
	})
	initializeServer(t, c, []string{"utf-16"}, root, nil)
	uri := PathToFileURI(filepath.Join(root, "c50110 - Demo.txt"))
	c.notify("textDocument/didOpen", map[string]any{
		"textDocument": map[string]any{
			"uri": uri, "languageId": "cal", "version": 1, "text": incrementalDoc,
		},
	})
	if p := recvPublish(t, c); p.Version == nil || *p.Version != 1 {
		t.Fatalf("initial publish version = %v, want 1", p.Version)
	}

	started := make(chan struct{}, 1)
	canceled := make(chan struct{})
	srv.SetAnalyzerHook(func(ctx context.Context, snap DocumentSnapshot) error {
		if snap.Version != 2 {
			return nil
		}
		started <- struct{}{}
		<-ctx.Done()
		close(canceled)
		return ctx.Err()
	})
	c.notify("textDocument/didChange", map[string]any{
		"textDocument":   map[string]any{"uri": uri, "version": 2},
		"contentChanges": []map[string]any{{"text": incrementalDoc}},
	})
	select {
	case <-started:
	case <-time.After(waitTimeout):
		t.Fatal("tier-1 run did not start")
	}

	c.shutdown(2)
	c.notify("exit", nil)
	if code := c.waitExit(); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	select {
	case <-canceled:
	case <-time.After(waitTimeout):
		t.Fatal("Serve cleanup did not cancel in-flight scheduler run")
	}
}
