package finsql

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"ripside/internal/config"
)

// Diagnostic is one compilation/import/export diagnostic stored in the
// .ripside/compile/<Type><ID>.json result file. Line is 1-based and
// Start/End are byte offsets in the original UTF-8 ObjectFile (-1 when unknown).
type Diagnostic struct {
	Message   string `json:"message"`
	Severity  string `json:"severity"`
	Line      int    `json:"line"`
	Start     int    `json:"start"`
	End       int    `json:"end"`
	Procedure string `json:"procedure"`
	Trigger   string `json:"trigger"`
	Raw       string `json:"raw"`
}

// Result is the serialized outcome of an import or compile operation.
type Result struct {
	ObjectType    string       `json:"objectType"`
	ObjectID      int          `json:"objectId"`
	FilePath      string       `json:"filePath"`
	OK            bool         `json:"ok"`
	ExitCode      int          `json:"exitCode"`
	CommandResult string       `json:"commandResult"`
	Timestamp     string       `json:"timestamp"`
	Diagnostics   []Diagnostic `json:"diagnostics"`
}

// ExportedObject describes one object written by ExportObjects.
type ExportedObject struct {
	ObjectType string
	ObjectID   int
	ObjectName string
	FilePath   string
}

// ExportResult is the outcome of an export operation.
type ExportResult struct {
	OK            bool
	ExitCode      int
	CommandResult string
	Diagnostics   []Diagnostic
	Files         []ExportedObject
}

// ResultPath returns the result JSON path for an object.
func ResultPath(resultDir, objectType string, objectID int) string {
	return filepath.Join(resultDir, fmt.Sprintf("%s%d.json", objectType, objectID))
}

// WriteResult writes res to <resultDir>/<objectType><objectID>.json and
// returns the written path. The diagnostics array is always serialized as a
// JSON array (never null).
func WriteResult(resultDir string, res Result) (string, error) {
	if res.Diagnostics == nil {
		res.Diagnostics = []Diagnostic{}
	}
	if err := os.MkdirAll(resultDir, 0o755); err != nil {
		return "", fmt.Errorf("create compile result directory: %w", err)
	}
	ensureRuntimeGitIgnore(resultDir)
	data, err := json.MarshalIndent(res, "", "  ")
	if err != nil {
		return "", fmt.Errorf("marshal compile result: %w", err)
	}
	data = append(data, '\n')
	path := ResultPath(resultDir, res.ObjectType, res.ObjectID)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return "", fmt.Errorf("write compile result %s: %w", path, err)
	}
	return path, nil
}

const runtimeGitIgnoreContent = "# Created by ripSide automatically.\n*\n"

// ensureRuntimeGitIgnore writes a self-ignoring .gitignore into the parent
// .ripside directory when resultDir lives inside .ripside/.
func ensureRuntimeGitIgnore(resultDir string) {
	parent := filepath.Dir(filepath.Clean(resultDir))
	if filepath.Base(parent) != config.RuntimeDirName {
		return
	}
	f, err := os.OpenFile(filepath.Join(parent, ".gitignore"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	_, _ = f.WriteString(runtimeGitIgnoreContent)
	_ = f.Close()
}
