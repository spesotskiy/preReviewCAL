// Package navsync implements the stateless NAV Sync operations on top of Git,
// SQL object metadata and batched finsql commands.
package navsync

import (
	"fmt"

	"prereviewcal/internal/config"
	"prereviewcal/internal/finsql"
)

const (
	ModeImport     = "importBranch"
	ModeRestore    = "restoreBase"
	ModeExport     = "exportModified"
	ModeExportByID = "exportById"
	ModeCompile    = "compileExisting"
)

// Modes returns a fresh slice of every supported NAV Sync mode.
func Modes() []string {
	return []string{ModeImport, ModeRestore, ModeExport, ModeExportByID, ModeCompile}
}

// CanonicalKey canonicalizes a NAV object key through the finsql key rules.
func CanonicalKey(k finsql.ObjectKey) (finsql.ObjectKey, bool) {
	c, err := finsql.CanonicalObjectKey(k)
	if err != nil {
		return finsql.ObjectKey{}, false
	}
	return c, true
}

// ValidKey reports whether k already uses a canonical NAV type name and a
// positive object ID.
func ValidKey(k finsql.ObjectKey) bool {
	c, ok := CanonicalKey(k)
	return ok && c == k
}

func validMode(mode string) bool {
	for _, m := range Modes() {
		if m == mode {
			return true
		}
	}
	return false
}

func actionForMode(mode string) string {
	switch mode {
	case ModeImport:
		return "import"
	case ModeRestore:
		return "restore"
	case ModeExport, ModeExportByID:
		return "export"
	case ModeCompile:
		return "compile"
	default:
		return ""
	}
}

// Options is supplied by the trusted host, never decoded from an agent request.
type Options struct {
	Workspace string
	Config    *config.Config
	Progress  func(done, total int, key finsql.ObjectKey, step string)
	Guard     func(path string) error // optional unsaved-buffer check (absolute path)
	Cache     *ExportCache            // optional in-memory exported object cache
}

// Base selects the Git base of a query. Ref is an explicit ref name, Auto
// ignores navSync.baseRef, and both together are invalid.
type Base struct {
	Ref  string `json:"baseRef,omitempty"`
	Auto bool   `json:"autoBase,omitempty"`
}

// Status is the Git and configured database identity of a workspace.
type Status struct {
	Workspace  string `json:"workspace"`
	Server     string `json:"server"`
	Database   string `json:"database"`
	Branch     string `json:"branch"`
	BaseRef    string `json:"baseRef"`
	BaseTipSHA string `json:"baseTipSHA"`
	HeadSHA    string `json:"headSHA"`
}

// BaseRefOption is one selectable base branch.
type BaseRefOption struct {
	Ref    string `json:"ref"`
	Name   string `json:"name"`
	Remote bool   `json:"remote"`
}

// BaseRefs is the read-only catalog of selectable base branches.
type BaseRefs struct {
	ConfiguredRef string          `json:"configuredRef"`
	AutoRef       string          `json:"autoRef"`
	Branches      []BaseRefOption `json:"branches"`
}

// Item describes one candidate object for a NAV Sync operation.
type Item struct {
	Key          finsql.ObjectKey `json:"key"`
	Name         string           `json:"name"`
	Path         string           `json:"path,omitempty"`
	Action       string           `json:"action"` // "import" | "restore" | "export" | "compile"
	ExistsInDB   bool             `json:"existsInDB"`
	Compiled     bool             `json:"compiled"`
	DBModified   bool             `json:"dbModified"`
	Locked       bool             `json:"locked,omitempty"`
	LockedBy     string           `json:"lockedBy,omitempty"`
	Warning      string           `json:"warning,omitempty"`
	Message      string           `json:"message,omitempty"`
	Selectable   bool             `json:"selectable"`
	ChangedLines *int             `json:"changedLines,omitempty"`
}

// ListRequest asks for the candidate objects of one mode.
type ListRequest struct {
	Mode string             `json:"mode"`
	Base Base               `json:"-"`
	Keys []finsql.ObjectKey `json:"keys,omitempty"`
}

// ListResult is the candidate list for a mode.
type ListResult struct {
	Status Status `json:"status"`
	Mode   string `json:"mode"`
	Items  []Item `json:"items"`
}

// SummaryResult is the shared overview of branch changes, modified and
// uncompiled objects.
type SummaryResult struct {
	Status        Status `json:"status"`
	BranchChanges []Item `json:"branchChanges"`
	Modified      []Item `json:"modified"`
	Uncompiled    []Item `json:"uncompiled"`
}

// RunRequest asks to execute one mode.
type RunRequest struct {
	Mode     string             `json:"mode"`
	Base     Base               `json:"-"`
	Keys     []finsql.ObjectKey `json:"keys,omitempty"`
	All      bool               `json:"all,omitempty"`
	Modified *bool              `json:"modified,omitempty"`
	Compile  *bool              `json:"compile,omitempty"`
}

// Step is the outcome of one object operation.
type Step struct {
	Key         finsql.ObjectKey    `json:"key"`
	Path        string              `json:"path,omitempty"`
	Action      string              `json:"action"`
	OK          bool                `json:"ok"`
	Code        string              `json:"code,omitempty"`
	Message     string              `json:"message,omitempty"`
	Diagnostics []finsql.Diagnostic `json:"diagnostics,omitempty"`
}

// RunResult summarizes one executed operation.
type RunResult struct {
	Status    string `json:"status"` // "succeeded" | "partial" | "failed" | "cancelled"
	Mode      string `json:"mode"`
	Branch    string `json:"branch"`
	Succeeded int    `json:"succeeded"`
	Failed    int    `json:"failed"`
	Steps     []Step `json:"steps"`
}

// Diff compares one object across the worktree file, the base branch and NAV.
type Diff struct {
	Key  finsql.ObjectKey `json:"key"`
	Path string           `json:"path,omitempty"`
	File string           `json:"file"`
	DB   string           `json:"db"`
	Base string           `json:"base"`
}

// Error is a stable-coded NAV Sync error.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return fmt.Sprintf("%s: %s", e.Code, e.Message) }
