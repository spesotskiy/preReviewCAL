package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"prereviewcal/internal/config"
	"prereviewcal/internal/gitdiff"
	"prereviewcal/internal/objectfile"
)

func prepareGitWorkspace(cfg *config.Config, root, symbolsDir string, mode gitdiff.Mode, snapshot gitdiff.Snapshot, targets []gitdiff.TargetFile) (*objectfile.WorkspaceIndex, error) {
	overlays := append([]gitdiff.TargetFile(nil), targets...)
	sort.SliceStable(overlays, func(i, j int) bool {
		return filepath.ToSlash(overlays[i].RelPath) < filepath.ToSlash(overlays[j].RelPath)
	})
	inputs := make([][]byte, 0, len(overlays))
	for _, target := range overlays {
		if isSchemaInput(target.Current) {
			inputs = append(inputs, target.Current)
		}
	}
	sources, inRepo, err := gitdiff.SymbolsDirSources(root, symbolsDir, mode, snapshot, cfg.FileNaming)
	if err != nil {
		return nil, fmt.Errorf("read symbols directory snapshot: %w", err)
	}
	if !inRepo {
		if info, statErr := os.Stat(symbolsDir); symbolsDir != "" && (statErr != nil || !info.IsDir()) {
			return nil, fmt.Errorf("--symbols-dir %q is not a directory", symbolsDir)
		}
		return prepareDiskWorkspace(cfg.FileNaming, symbolsDir, inputs)
	}
	return objectfile.PrepareWorkspaceIndex(cfg.FileNaming, inputs, sources)
}

func isSchemaInput(input []byte) bool {
	_, id, _, ok := objectfile.ParseHeader(input)
	return ok && id > 0
}

func prepareDiskWorkspace(naming config.FileNamingConfig, symbolsDir string, inputs [][]byte) (*objectfile.WorkspaceIndex, error) {
	sources := objectfile.SymbolsDirSources(symbolsDir, naming)
	ws, err := objectfile.PrepareWorkspaceIndex(naming, inputs, sources)
	if err != nil {
		return nil, err
	}
	// Pin disk schemas before starting workers. Git sources can be loaded
	// lazily because their object IDs already identify immutable bytes.
	for _, source := range sources {
		ws.LookupObject(source.ObjectType, source.ID)
	}
	return ws, nil
}
