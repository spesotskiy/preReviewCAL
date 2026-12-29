package rules

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"ripside/internal/config"
	"ripside/internal/objectfile"
)

func BenchmarkProcessTestdataCases(b *testing.B) {
	casesDir := filepath.Join("..", "..", "testdata", "cases")
	symbolsDir := filepath.Join("..", "..", "testdata", "symbols")
	cfg := config.Default()
	ws := objectfile.NewWorkspaceIndex(symbolsDir, cfg.FileNaming)

	var inputs [][]byte
	err := filepath.WalkDir(casesDir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if filepath.Base(filepath.Dir(path)) != "input" || !strings.EqualFold(filepath.Ext(d.Name()), ".txt") {
			return nil
		}
		data, rerr := os.ReadFile(path)
		if rerr != nil {
			return rerr
		}
		inputs = append(inputs, data)
		return nil
	})
	if err != nil {
		b.Fatal(err)
	}
	if len(inputs) == 0 {
		b.Fatal("no testdata case inputs found")
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for _, data := range inputs {
			if _, err := Process(data, cfg, ws); err != nil {
				b.Fatal(err)
			}
		}
	}
}

func TestBenchmarkCorpus(t *testing.T) {
	dir := config.Getenv("RIPSIDE_CORPUS_DIR", "PREREVIEWCAL_CORPUS_DIR")
	if dir == "" {
		t.Skip("set RIPSIDE_CORPUS_DIR to benchmark on a NAV object directory")
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	type fileItem struct {
		name string
		data []byte
	}
	var files []fileItem
	var totalBytes int64
	for _, e := range entries {
		if e.IsDir() || !strings.EqualFold(filepath.Ext(e.Name()), ".txt") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, fileItem{name: e.Name(), data: b})
		totalBytes += int64(len(b))
	}
	sort.Slice(files, func(i, j int) bool { return files[i].name < files[j].name })

	cfg := config.Default()
	cfg.FileNaming = config.FileNamingConfig{
		Template: "{prefix}{id}.TXT",
		TypePrefixes: map[string]string{
			"Table": "TAB", "Page": "PAG", "Report": "REP",
			"Codeunit": "COD", "XMLport": "XML", "Query": "QUE",
			"MenuSuite": "MEN", "Form": "FRM", "Dataport": "DAT",
		},
	}

	// 1. Single-threaded measurement.
	wsSingle := objectfile.NewWorkspaceIndex(dir, cfg.FileNaming)
	t0 := time.Now()
	var changed, diags, errs int
	for _, f := range files {
		res, err := Process(f.data, cfg, wsSingle)
		if err != nil {
			errs++
			continue
		}
		if res.Changed {
			changed++
		}
		diags += len(res.Diagnostics)
	}
	singleDur := time.Since(t0)

	// 2. Parallel measurement across NumCPU workers.
	wsPar := objectfile.NewWorkspaceIndex(dir, cfg.FileNaming)
	t1 := time.Now()
	var next atomic.Int64
	workers := runtime.NumCPU()
	var wg sync.WaitGroup
	wg.Add(workers)
	for w := 0; w < workers; w++ {
		go func() {
			defer wg.Done()
			for {
				idx := int(next.Add(1) - 1)
				if idx >= len(files) {
					return
				}
				_, _ = Process(files[idx].data, cfg, wsPar)
			}
		}()
	}
	wg.Wait()
	parDur := time.Since(t1)

	mb := float64(totalBytes) / (1024 * 1024)
	fmt.Printf("Corpus: %d files (%.2f MB), changed=%d, diags=%d, errs=%d\n", len(files), mb, changed, diags, errs)
	fmt.Printf("Single-thread: %v (%.1f files/sec, %.2f MB/sec)\n", singleDur, float64(len(files))/singleDur.Seconds(), mb/singleDur.Seconds())
	fmt.Printf("Parallel (%d):  %v (%.1f files/sec, %.2f MB/sec)\n", workers, parDur, float64(len(files))/parDur.Seconds(), mb/parDur.Seconds())
}
