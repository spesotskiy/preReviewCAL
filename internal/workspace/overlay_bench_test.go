package workspace

import (
	"testing"

	"prereviewcal/internal/config"
)

// Isolate snapshot publication from LSP transport and rule execution.
func BenchmarkSetOverlay5000(b *testing.B) {
	dir := b.TempDir()
	if err := generateBenchObjects(dir, 5000); err != nil {
		b.Fatal(err)
	}
	st := NewStore(config.Default().FileNaming)
	if _, err := st.LoadDirsCached("", dir); err != nil {
		b.Fatal(err)
	}
	edits := [2]string{minimalObjectSource("Codeunit", 50000, "First"), minimalObjectSource("Codeunit", 50000, "Second")}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		st.SetOverlay("file:///obj50000.txt", "obj50000.txt", edits[i%2])
	}
	b.StopTimer()
	if len(st.Snapshot().Entries()) != 5000 || !st.Snapshot().Entry("Codeunit", 50000).FromOverlay {
		b.Fatal("expected the overlay to replace one of 5000 objects")
	}
}
