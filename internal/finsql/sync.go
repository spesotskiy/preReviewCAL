package finsql

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"prereviewcal/internal/codec"
	"prereviewcal/internal/objectfile"
)

// schemaSyncYes is the only synchronizeschemachanges value accepted by the
// snapshot API. The legacy CLI paths keep their configured value.
const schemaSyncYes = "yes"

// ErrSchemaSyncNotYes is returned by the snapshot API when the configured
// synchronizeschemachanges value is not "yes".
var ErrSchemaSyncNotYes = errors.New("finsql: snapshot import and compile require synchronizeschemachanges=yes")

// snapshot is an object text that passed every check and is ready for
// importobjects.
type snapshot struct {
	key     ObjectKey
	obj     *objectfile.ObjectFile
	encoded []byte
}

// ValidateSnapshot checks what ImportSnapshot checks before it starts finsql:
// runner configuration, synchronizeschemachanges=yes, the key, the OBJECT
// header of text, UTF-8 validity and representability in the finsql encoding.
// It never starts finsql and never writes files.
func (r *Runner) ValidateSnapshot(text string, key ObjectKey, modified bool) error {
	_, err := r.prepareSnapshot(text, key, modified)
	return err
}

// ImportSnapshot imports one object text into the NAV database with
// importobjects only. Modified is written as Yes or No as requested and schema
// synchronization is always "yes". The object is not compiled here; call
// CompileExisting after the batch import. Nothing is written to the repository
// or to the result directory, and the temporary import file is removed before
// returning. finsql failures are reported through Result.OK and Diagnostics;
// invalid input is returned as an error without starting finsql. The Runner
// serializes calls within one process only; callers hold the cross-process
// NAV lock around a batch.
func (r *Runner) ImportSnapshot(ctx context.Context, key ObjectKey, text string, modified bool) (Result, error) {
	snap, err := r.prepareSnapshot(text, key, modified)
	if err != nil {
		return Result{ObjectType: key.Type, ObjectID: key.ID, Diagnostics: []Diagnostic{}}, err
	}

	opCtx, release, err := r.acquire(ctx)
	if err != nil {
		return Result{ObjectType: snap.key.Type, ObjectID: snap.key.ID, Diagnostics: []Diagnostic{}}, err
	}
	defer release()

	res := Result{
		ObjectType:  snap.key.Type,
		ObjectID:    snap.key.ID,
		Timestamp:   r.now().Format(time.RFC3339),
		Diagnostics: []Diagnostic{},
	}
	out, err := r.runImportObjects(opCtx, snap.encoded)
	if err != nil {
		return res, err
	}
	applyOutcome(&res, out, snap.obj, "Import failed")
	return res, nil
}

// CompileExisting compiles an object that is already loaded into the NAV
// database using compileobjects with a Type/ID filter. It never imports text,
// so a batch can be imported first and compiled afterwards without a second
// import. Like ImportSnapshot it writes nothing to the repository or to the
// result directory, and the cross-process lock is the caller's responsibility.
func (r *Runner) CompileExisting(ctx context.Context, key ObjectKey) (Result, error) {
	canonKey, err := canonicalObjectKey(key)
	if err == nil {
		err = r.validateSnapshotConfig()
	}
	if err != nil {
		return Result{ObjectType: key.Type, ObjectID: key.ID, Diagnostics: []Diagnostic{}}, err
	}

	opCtx, release, err := r.acquire(ctx)
	if err != nil {
		return Result{ObjectType: canonKey.Type, ObjectID: canonKey.ID, Diagnostics: []Diagnostic{}}, err
	}
	defer release()

	res := Result{
		ObjectType:  canonKey.Type,
		ObjectID:    canonKey.ID,
		Timestamp:   r.now().Format(time.RFC3339),
		Diagnostics: []Diagnostic{},
	}
	out, err := r.runCompileObject(opCtx, canonKey)
	if err != nil {
		return res, err
	}
	applyOutcome(&res, out, nil, "Compilation failed")
	return res, nil
}

// prepareSnapshot performs every check of the snapshot API and returns the
// encoded import payload. It performs no I/O and does not start finsql.
func (r *Runner) prepareSnapshot(text string, key ObjectKey, modified bool) (snapshot, error) {
	canonKey, err := canonicalObjectKey(key)
	if err != nil {
		return snapshot{}, err
	}
	if err := r.validateSnapshotConfig(); err != nil {
		return snapshot{}, err
	}
	if !utf8.ValidString(text) {
		return snapshot{}, fmt.Errorf("finsql: snapshot %s %d is not valid UTF-8", canonKey.Type, canonKey.ID)
	}
	// Never let an additional object bypass the approved Type/ID selection.
	if !singleNAVObject(text) {
		return snapshot{}, fmt.Errorf("finsql: expected a single NAV object")
	}
	obj, err := objectfile.Parse([]byte(text))
	if err != nil {
		return snapshot{}, fmt.Errorf("finsql: parse snapshot %s %d: %w", canonKey.Type, canonKey.ID, err)
	}
	if obj.ObjectType != canonKey.Type || obj.ObjectID != canonKey.ID {
		return snapshot{}, fmt.Errorf("finsql: snapshot header %s %d does not match key %s %d",
			obj.ObjectType, obj.ObjectID, canonKey.Type, canonKey.ID)
	}

	prepared, err := PrepareForImportWithModified(text, r.cfg.EffectiveDateFormat(r.lang), r.now(), modified)
	if err != nil {
		return snapshot{}, fmt.Errorf("finsql: prepare snapshot %s %d: %w", canonKey.Type, canonKey.ID, err)
	}
	encoding := r.cfg.EffectiveEncoding()
	encoded, unrep, err := codec.Encode(prepared, encoding)
	if len(unrep) > 0 {
		// The dateFormat may introduce characters that the original text did
		// not contain, so diagnostics are computed on the prepared text.
		msg := fmt.Sprintf("character %q (U+%04X) at byte offset %d is not representable in %s",
			unrep[0].Rune, unrep[0].Rune, unrep[0].Offset, encoding)
		if diags := unrepresentableDiagnostics(prepared, encoding); len(diags) > 0 {
			msg = diags[0].Message
		}
		return snapshot{}, fmt.Errorf("finsql: snapshot %s %d cannot be encoded (%d unrepresentable characters): %s",
			canonKey.Type, canonKey.ID, len(unrep), msg)
	}
	if err != nil {
		return snapshot{}, fmt.Errorf("encode snapshot %s %d: %w", canonKey.Type, canonKey.ID, err)
	}
	return snapshot{key: canonKey, obj: obj, encoded: encoded}, nil
}

// objectHeaderLineRe matches a line that starts an OBJECT header. It requires
// whitespace after OBJECT so that the OBJECT-PROPERTIES section is not counted.
var objectHeaderLineRe = regexp.MustCompile(`(?im)^[ \t]*OBJECT[ \t]+\S`)

// singleNAVObject reports whether text holds exactly one NAV object. Line
// endings are normalized first, so a bare CR cannot hide a second header. A
// second header is tolerated only inside a nested block (a comment, a section
// or RDLDATA/WORDLAYOUT data). A header at the object's top level, before the
// object opens, or after its closing brace is a second object.
func singleNAVObject(text string) bool {
	norm := strings.TrimPrefix(text, "\uFEFF")
	norm = strings.ReplaceAll(strings.ReplaceAll(norm, "\r\n", "\n"), "\r", "\n")
	if len(objectHeaderLineRe.FindAllStringIndex(norm, 2)) <= 1 {
		return true
	}
	depth, headers, opened, closed := 0, 0, false, false
	rawEnd := ""
	for _, line := range strings.Split(norm, "\n") {
		trimmed := strings.TrimSpace(line)
		if closed {
			if trimmed != "" {
				return false
			}
			continue
		}
		if rawEnd != "" {
			if trimmed == rawEnd {
				rawEnd = ""
			}
			continue
		}
		if objectHeaderLineRe.MatchString(line) {
			headers++
			if headers > 1 && depth < 2 {
				return false
			}
		}
		if depth >= 1 && (trimmed == "RDLDATA" || trimmed == "WORDLAYOUT") {
			rawEnd = "END_OF_" + trimmed
			continue
		}
		for i := 0; i < len(line); i++ {
			switch line[i] {
			case '{':
				depth++
				opened = true
			case '}':
				depth--
			}
		}
		if depth < 0 {
			return false
		}
		closed = opened && depth == 0
	}
	return closed
}

// validateSnapshotConfig checks the runner configuration and requires
// synchronizeschemachanges=yes. "no" and "force" are rejected for the snapshot API.
func (r *Runner) validateSnapshotConfig() error {
	if err := r.cfg.Validate(); err != nil {
		return err
	}
	if got := r.cfg.EffectiveSynchronizeSchemaChanges(); got != schemaSyncYes {
		return fmt.Errorf("%w, got %q", ErrSchemaSyncNotYes, got)
	}
	return nil
}

// canonicalObjectKey maps a NAV object type name, case-insensitively, to its
// canonical spelling and rejects IDs that are not positive.
func canonicalObjectKey(key ObjectKey) (ObjectKey, error) {
	typeID, ok := NAVIntFromObjectType(key.Type)
	if !ok {
		return ObjectKey{}, fmt.Errorf("finsql: invalid NAV object type %q", key.Type)
	}
	canonType, _ := ObjectTypeFromNAVInt(typeID)
	if key.ID <= 0 {
		return ObjectKey{}, fmt.Errorf("finsql: invalid NAV object ID %d (must be > 0)", key.ID)
	}
	return ObjectKey{Type: canonType, ID: key.ID}, nil
}
