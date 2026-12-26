package navsync

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestStateRoundTrip(t *testing.T) {
	s := store{t.TempDir()}
	st, err := s.load()
	if err != nil || st.Revision != 0 {
		t.Fatal(st, err)
	}
	st.Pairs["a"] = pair{"x", "y"}
	if err = s.save(&st); err != nil {
		t.Fatal(err)
	}
	again, err := s.load()
	if err != nil || again.Revision != 1 || again.Pairs["a"] != (pair{"x", "y"}) {
		t.Fatal(again, err)
	}
	for _, data := range []string{"{", "null", `{"Version":100,"Objects":{},"Pairs":{}}`} {
		if err := privateWrite(filepath.Join(s.dir, "state.json"), []byte(data)); err != nil {
			t.Fatal(err)
		}
		if _, err := s.load(); err == nil {
			t.Fatalf("accepted %s", data)
		}
	}
}

func TestJournalScopeAndRetention(t *testing.T) {
	s := store{t.TempDir()}
	for _, invalid := range []string{"", "../state", "C:/test", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaZ"} {
		if s.path("plans", invalid) != "" {
			t.Fatalf("unsafe id %q", invalid)
		}
	}
	var tokens []string
	now := time.Now()
	for i, owner := range []string{"me", "other", "me", "me"} {
		token := id()
		tokens = append(tokens, token)
		workspace := "a"
		if i == 2 {
			workspace = "b"
		}
		entry := archive{Owner: owner, Workspace: workspace, Result: Result{OperationID: token, Started: now.Add(time.Duration(i) * time.Minute)}}
		if err := saveJSON(s.path("operations", token), entry); err != nil {
			t.Fatal(err)
		}
	}
	results, err := s.history("me", "a", 0)
	if err != nil || len(results) != 2 || results[0].OperationID != tokens[3] || results[1].OperationID != tokens[0] {
		t.Fatal(results, err)
	}
	s.prune(now.Add(31*24*time.Hour), tokens[3])
	if _, err := os.Stat(s.path("operations", tokens[0])); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if _, err := os.Stat(s.path("operations", tokens[3])); err != nil {
		t.Fatal(err)
	}
}
