package lsp

import (
	"path/filepath"
	"testing"
)

const cal074LSPHandlerAction = "      { 1;0;Action;Name=RunAct;OnAction=BEGIN EXIT; END; }\n"
const cal074LSPEmptyAction = "      { 1;0;Action;Name=RunAct;OnAction=BEGIN END; }\n"
const cal074LSPNeighbour = "      { 2;0;Action;Name=EmptyAct;CaptionML=ENU=Empty; }\n"

func cal074LSPPage(action string) string {
	return "OBJECT Page 50074 CAL074 LSP\n" +
		"{\n" +
		"  OBJECT-PROPERTIES\n" +
		"  {\n" +
		"    Date=18.12.26;\n" +
		"    Time=12:00:00;\n" +
		"    Modified=Yes;\n" +
		"    Version List=TEST;\n" +
		"  }\n" +
		"  PROPERTIES\n" +
		"  {\n" +
		"    SourceTable=Table18;\n" +
		"    PageType=Card;\n" +
		"    ActionList=ACTIONS\n" +
		"    {\n" +
		action + cal074LSPNeighbour +
		"    }\n" +
		"  }\n" +
		"  CODE\n" +
		"  {\n" +
		"    BEGIN\n" +
		"    END.\n" +
		"  }\n" +
		"}\n"
}

func cal074LSPCount(diags []LSPDiagnostic) int {
	n := 0
	for _, d := range diags {
		if d.Code == "CAL074" {
			n++
		}
	}
	return n
}

func cal074LSPRequireFastPath(t *testing.T, srv *Server, uri, label string) {
	t.Helper()
	entry := incCacheFor(srv, CanonicalURI(uri))
	entry.mu.Lock()
	info := entry.rules.LastFastPathInfo()
	entry.mu.Unlock()
	if !info.Used {
		t.Fatalf("%s: expected incremental fast path, got %+v", label, info)
	}
}

func TestLSPIncrementalCAL074OnActionParity(t *testing.T) {
	c, srv, root, _ := incLSPStart(t)
	uri := PathToFileURI(filepath.Join(root, "p50074 - CAL074 LSP.txt"))

	withHandler := cal074LSPPage(cal074LSPHandlerAction)
	empty := cal074LSPPage(cal074LSPEmptyAction)

	p := incLSPDidOpen(t, c, uri, withHandler)
	incRequireLSPParity(t, "open with handler", srv, root, uri, withHandler, PositionEncodingUTF16, p)
	if n := cal074LSPCount(p.Diagnostics); n != 1 {
		t.Fatalf("open with handler: CAL074 count = %d, want 1 (EmptyAct only)", n)
	}

	// OnAction body loses EXIT: RunAct becomes empty and must gain CAL074
	// through the incremental path.
	p = incLSPDidChange(t, c, uri, 2, empty)
	incRequireLSPParity(t, "handler emptied", srv, root, uri, empty, PositionEncodingUTF16, p)
	if n := cal074LSPCount(p.Diagnostics); n != 2 {
		t.Fatalf("handler emptied: CAL074 count = %d, want 2", n)
	}
	cal074LSPRequireFastPath(t, srv, uri, "handler emptied")

	// Restoring EXIT must clear the stale CAL074 on RunAct.
	p = incLSPDidChange(t, c, uri, 3, withHandler)
	incRequireLSPParity(t, "handler restored", srv, root, uri, withHandler, PositionEncodingUTF16, p)
	if n := cal074LSPCount(p.Diagnostics); n != 1 {
		t.Fatalf("handler restored: CAL074 count = %d, want 1 (EmptyAct only)", n)
	}
	cal074LSPRequireFastPath(t, srv, uri, "handler restored")

	// Repeat the transition to make sure no state leaks between edits.
	p = incLSPDidChange(t, c, uri, 4, empty)
	incRequireLSPParity(t, "handler emptied again", srv, root, uri, empty, PositionEncodingUTF16, p)
	if n := cal074LSPCount(p.Diagnostics); n != 2 {
		t.Fatalf("handler emptied again: CAL074 count = %d, want 2", n)
	}

	c.shutdown(100)
	c.notify("exit", nil)
	if code := c.waitExit(); code != 0 {
		t.Fatalf("exit code %d", code)
	}
}
