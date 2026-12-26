package lsp

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"prereviewcal/internal/config"
	"prereviewcal/internal/finsql"
)

// Count database round trips without including SQL Server or network latency.
func BenchmarkNavReload(b *testing.B) {
	root := b.TempDir()
	s := NewServer(io.Discard, nil)
	configureFinsqlTestServer(s, root, configuredTestFinsql())
	defer s.navStatus.Stop()
	s.codeLensRefresh = true
	var queries atomic.Int64
	s.navStatus.SetQueryFunc(func(context.Context, config.FinsqlConfig) (map[finsql.ObjectKey]finsql.ObjectStatus, error) {
		queries.Add(1)
		return nil, nil
	})
	for id := 12; id < 22; id++ {
		uri := PathToFileURI(filepath.Join(root, fmt.Sprintf("c%d.txt", id)))
		text := strings.Replace(navTestCU12, "Codeunit 12", fmt.Sprintf("Codeunit %d", id), 1)
		s.Documents().Open(uri, "cal", 1, text)
	}
	snaps := s.Documents().snapshots()
	b.ReportAllocs()
	for b.Loop() {
		s.navStatus.ResetAndRefresh(snaps)
		s.navStatus.WaitIdle()
	}
	b.ReportMetric(float64(queries.Load())/float64(b.N), "queries/op")
}
