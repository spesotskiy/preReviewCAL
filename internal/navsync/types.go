// Package navsync plans and executes NAV changes independently of any editor.
package navsync

import (
	"context"
	"fmt"
	"time"

	"prereviewcal/internal/config"
	"prereviewcal/internal/finsql"
)

const (
	Import        = "importBranch"
	Restore       = "restoreBase"
	Export        = "exportModified"
	Compare       = "compareBranch"
	Switch        = "switchBranch"
	Changed       = "exportChanged"
	ExportByID    = "exportById"
	Compile       = "compileExisting"
	Backup        = "restoreBackup"
	ClearModified = "clearModified"
)

type Access int

const (
	ReadOnly Access = iota
	ExportAccess
	WriteAccess
	Full
)

// Options is supplied by the trusted host, never decoded from an agent request.
type Options struct {
	Workspace string
	Config    *config.Config
	Owner     string
	Access    Access
	Progress  func(done, total int, key finsql.ObjectKey, step string)
	// Guard can veto access to an absolute file path (e.g. unsaved buffers).
	Guard func(path string) error
	// Authorize binds host approval to a particular persisted plan.
	Authorize func(plan Plan) bool
}

type Request struct {
	Mode            string             `json:"mode"`
	BaseRef         string             `json:"baseRef,omitempty"`
	Keys            []finsql.ObjectKey `json:"keys,omitempty"`
	AllEligible     bool               `json:"allEligible,omitempty"`
	Modified        *bool              `json:"modified,omitempty"`
	RestoreModified *bool              `json:"restoreModified,omitempty"`
	// Explicit per-key resolution is required before overwriting divergent text.
	Resolve  []finsql.ObjectKey `json:"resolve,omitempty"`
	BackupID string             `json:"backupId,omitempty"`
}

type Status struct {
	SchemaVersion int    `json:"schemaVersion"`
	Workspace     string `json:"workspace"`
	Server        string `json:"server"`
	Database      string `json:"database"`
	Branch        string `json:"branch"`
	DBBranch      string `json:"dbBranch"`
	BaseRef       string `json:"baseRef"`
	BaseTipSHA    string `json:"baseTipSHA"`
	HeadSHA       string `json:"headSHA"`
	Revision      uint64 `json:"revision"`
}

type Action struct {
	Key           finsql.ObjectKey `json:"key"`
	Name          string           `json:"name"`
	Path          string           `json:"path,omitempty"`
	Action        string           `json:"action"` // import, restore, export, compile or skip
	Code          string           `json:"code"`
	Message       string           `json:"message"`
	Selected      bool             `json:"selected"`
	Resolvable    bool             `json:"resolvable,omitempty"`
	Compiled      bool             `json:"compiled"`
	DBModified    bool             `json:"dbModified"`
	LockedBy      string           `json:"lockedBy,omitempty"`
	Modified      *bool            `json:"modified,omitempty"`
	Compile       bool             `json:"compile"`
	SchemaSync    string           `json:"schemaSync,omitempty"`
	RowVersion    string           `json:"rowVersion,omitempty"`
	FileHash      string           `json:"fileHash,omitempty"`
	IndexDiff     bool             `json:"indexDiff,omitempty"`
	OutsideBranch bool             `json:"outsideBranch,omitempty"`
	DBHash        string           `json:"dbHash,omitempty"`
	SourceHash    string           `json:"sourceHash,omitempty"`
}

type Plan struct {
	Status
	PlanID   string    `json:"planId"`
	Expires  time.Time `json:"expires"`
	Request  Request   `json:"request"`
	Actions  []Action  `json:"actions"`
	CanApply bool      `json:"canApply"`
}

type Diff struct {
	Key  finsql.ObjectKey `json:"key"`
	Path string           `json:"path"`
	File string           `json:"file"`
	DB   string           `json:"db"`
	Base string           `json:"base"`
}

type Step struct {
	Key         finsql.ObjectKey    `json:"key"`
	Path        string              `json:"path,omitempty"`
	Action      string              `json:"action"`
	Import      string              `json:"import,omitempty"`
	Compile     string              `json:"compile,omitempty"`
	SchemaSync  string              `json:"schemaSync,omitempty"`
	Export      string              `json:"export,omitempty"`
	Verify      string              `json:"verify,omitempty"`
	Code        string              `json:"code,omitempty"`
	Message     string              `json:"message,omitempty"`
	Diagnostics []finsql.Diagnostic `json:"diagnostics,omitempty"`
	BackedUp    bool                `json:"backedUp,omitempty"`
}

type Result struct {
	SchemaVersion int        `json:"schemaVersion"`
	OperationID   string     `json:"operationId"`
	PlanID        string     `json:"planId"`
	Started       time.Time  `json:"started"`
	Finished      *time.Time `json:"finished,omitempty"`
	Status        string     `json:"status"`
	Owner         string     `json:"owner"`
	Branch        string     `json:"branch"`
	Mode          string     `json:"mode"`
	Succeeded     int        `json:"succeeded"`
	Failed        int        `json:"failed"`
	Steps         []Step     `json:"steps"`
}

type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return fmt.Sprintf("%s: %s", e.Code, e.Message) }

// The DB boundary also permits deterministic tests on machines without NAV.
type database interface {
	Statuses(context.Context) (map[finsql.ObjectKey]finsql.ObjectStatus, error)
	ExportObject(context.Context, string, int) (string, error)
	ValidateSnapshot(string, finsql.ObjectKey, bool) error
	ImportSnapshot(context.Context, finsql.ObjectKey, string, bool) (finsql.Result, error)
	CompileExisting(context.Context, finsql.ObjectKey) (finsql.Result, error)
}
