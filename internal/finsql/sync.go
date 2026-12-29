package finsql

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"prereviewcal/internal/codec"
	"prereviewcal/internal/objectfile"
)

// schemaSyncYes is required for Table objects in the snapshot API; "no" is
// allowed for non-table objects, while "force" is always rejected.
const (
	schemaSyncYes   = "yes"
	schemaSyncForce = "force"
)

// ErrSchemaSyncNotYes is returned by the snapshot API when synchronizeschemachanges
// is "force" or is not "yes" for a Table object.
var ErrSchemaSyncNotYes = errors.New("finsql: snapshot import and compile for Table objects require synchronizeschemachanges=yes (and never allow force)")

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
		err = r.validateSnapshotConfig(canonKey)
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
	if err := r.validateSnapshotConfig(canonKey); err != nil {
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

func normalizeNAVObjectText(text string) string {
	norm := strings.TrimPrefix(text, "\uFEFF")
	return strings.ReplaceAll(strings.ReplaceAll(norm, "\r\n", "\n"), "\r", "\n")
}

// navBlockState tracks brace nesting and RDLDATA/WORDLAYOUT raw blocks while
// scanning NAV object text line by line.
type navBlockState struct {
	depth         int
	opened        bool
	closed        bool
	rawEnd        string
	rawOpenBrace  bool
	rawCloseBrace bool
}

// advance processes one line. Raw section braces are skipped as a unit so
// payload content cannot change the surrounding brace depth.
func (s *navBlockState) advance(line string) bool {
	trimmed := strings.TrimSpace(line)
	if s.rawCloseBrace {
		if trimmed == "" {
			return true
		}
		s.rawCloseBrace = false
		if trimmed == "}" {
			return true
		}
	}
	if s.rawEnd != "" {
		if trimmed == s.rawEnd {
			s.rawEnd = ""
			s.rawCloseBrace = s.rawOpenBrace
			s.rawOpenBrace = false
			return true
		}
		if !s.rawOpenBrace && trimmed == "{" {
			s.rawOpenBrace = true
		}
		return true
	}
	if s.depth >= 1 && (trimmed == "RDLDATA" || trimmed == "WORDLAYOUT") {
		s.rawEnd = "END_OF_" + trimmed
		s.rawOpenBrace = false
		return true
	}
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case '{':
			s.depth++
			s.opened = true
		case '}':
			s.depth--
		}
	}
	if s.depth < 0 {
		return false
	}
	s.closed = s.opened && s.depth == 0
	return true
}

// singleNAVObject reports whether text holds exactly one NAV object. Line
// endings are normalized first, so a bare CR cannot hide a second header. A
// second header is tolerated only inside a nested block (a comment, a section
// or RDLDATA/WORDLAYOUT data). A header at the object's top level, before the
// object opens, or after its closing brace is a second object.
func singleNAVObject(text string) bool {
	norm := normalizeNAVObjectText(text)
	if len(objectHeaderLineRe.FindAllStringIndex(norm, 2)) <= 1 {
		return true
	}
	headers := 0
	var st navBlockState
	for _, line := range strings.Split(norm, "\n") {
		trimmed := strings.TrimSpace(line)
		if st.closed {
			if trimmed != "" {
				return false
			}
			continue
		}
		if st.rawEnd == "" && objectHeaderLineRe.MatchString(line) {
			headers++
			if headers > 1 && st.depth < 2 {
				return false
			}
		}
		if !st.advance(line) {
			return false
		}
	}
	return st.closed
}

// completeNAVObject reports whether text is exactly one NAV object whose
// top-level braces are balanced and closed with only whitespace afterwards.
func completeNAVObject(text string) bool {
	if !singleNAVObject(text) {
		return false
	}
	norm := normalizeNAVObjectText(text)
	var st navBlockState
	for _, line := range strings.Split(norm, "\n") {
		trimmed := strings.TrimSpace(line)
		if st.closed {
			if trimmed != "" {
				return false
			}
			continue
		}
		if !st.advance(line) {
			return false
		}
	}
	return st.closed && st.rawEnd == ""
}

// validateSnapshotConfig checks the runner configuration for key. "force" is
// always rejected for the snapshot API; "no" is rejected only for Table objects
// because non-table objects do not alter SQL table schemas.
func (r *Runner) validateSnapshotConfig(key ObjectKey) error {
	if err := r.cfg.Validate(); err != nil {
		return err
	}
	got := r.cfg.EffectiveSynchronizeSchemaChanges()
	if got == schemaSyncForce {
		return fmt.Errorf("%w, got %q", ErrSchemaSyncNotYes, got)
	}
	if strings.EqualFold(key.Type, "Table") && got != schemaSyncYes {
		return fmt.Errorf("%w, got %q", ErrSchemaSyncNotYes, got)
	}
	return nil
}

// CanonicalObjectKey maps a NAV object type name, case-insensitively, to its
// canonical spelling and rejects IDs that are not positive.
func CanonicalObjectKey(key ObjectKey) (ObjectKey, error) {
	return canonicalObjectKey(key)
}

const maxBatchFilterLen = 1500

// ExportObjectsBatch exports multiple NAV objects with as few finsql.exe
// invocations as possible by grouping keys by object Type into ID-list filters
// (Type=<Type>;ID=1|2|...). Any key missing from a multi-object batch falls
// back to a single ExportObject call so partial failures are isolated per key.
func (r *Runner) ExportObjectsBatch(ctx context.Context, keys []ObjectKey) (map[ObjectKey]string, error) {
	out := make(map[ObjectKey]string, len(keys))
	if len(keys) == 0 {
		return out, nil
	}
	if err := r.cfg.Validate(); err != nil {
		return out, err
	}

	byType := make(map[string][]int)
	seen := make(map[ObjectKey]bool, len(keys))
	for _, raw := range keys {
		k, err := canonicalObjectKey(raw)
		if err != nil {
			return out, err
		}
		if seen[k] {
			continue
		}
		seen[k] = true
		byType[k.Type] = append(byType[k.Type], k.ID)
	}

	types := make([]string, 0, len(byType))
	for typ := range byType {
		sort.Ints(byType[typ])
		types = append(types, typ)
	}
	sort.Strings(types)

	var firstErr error
	for _, typ := range types {
		for _, chunk := range chunkObjectIDs(typ, byType[typ], maxBatchFilterLen) {
			if ctx != nil && ctx.Err() != nil {
				return out, ctx.Err()
			}
			if len(chunk) == 1 {
				text, err := r.ExportObject(ctx, typ, chunk[0])
				if err != nil {
					if firstErr == nil {
						firstErr = err
					}
					continue
				}
				out[ObjectKey{Type: typ, ID: chunk[0]}] = text
				continue
			}

			exported, _ := r.exportObjectChunk(ctx, typ, chunk)
			if ctx != nil && ctx.Err() != nil {
				return out, ctx.Err()
			}
			for k, text := range exported {
				out[k] = text
			}
			// Fallback to single export for any key that the batch run did not return.
			for _, id := range chunk {
				if ctx != nil && ctx.Err() != nil {
					return out, ctx.Err()
				}
				k := ObjectKey{Type: typ, ID: id}
				if _, ok := out[k]; ok {
					continue
				}
				text, err := r.ExportObject(ctx, typ, id)
				if err != nil {
					if firstErr == nil {
						firstErr = err
					}
					continue
				}
				out[k] = text
			}
		}
	}
	return out, firstErr
}

func chunkObjectIDs(objType string, ids []int, maxLen int) [][]int {
	if len(ids) == 0 {
		return nil
	}
	prefixLen := len("Type=") + len(objType) + len(";ID=")
	var chunks [][]int
	var cur []int
	curLen := prefixLen
	for _, id := range ids {
		idLen := len(strconv.Itoa(id))
		add := idLen
		if len(cur) > 0 {
			add++ // '|'
		}
		if len(cur) > 0 && curLen+add > maxLen {
			chunks = append(chunks, cur)
			cur = nil
			curLen = prefixLen
			add = idLen
		}
		cur = append(cur, id)
		curLen += add
	}
	if len(cur) > 0 {
		chunks = append(chunks, cur)
	}
	return chunks
}

func (r *Runner) exportObjectChunk(ctx context.Context, canonType string, ids []int) (map[ObjectKey]string, error) {
	opCtx, release, err := r.acquire(ctx)
	if err != nil {
		return nil, err
	}
	defer release()

	dir, cleanup, err := newScratchDir()
	if err != nil {
		return nil, err
	}
	defer cleanup()

	parts := make([]string, len(ids))
	wanted := make(map[ObjectKey]bool, len(ids))
	for i, id := range ids {
		parts[i] = strconv.Itoa(id)
		wanted[ObjectKey{Type: canonType, ID: id}] = true
	}
	filter := fmt.Sprintf("Type=%s;ID=%s", canonType, strings.Join(parts, "|"))
	tempExport := filepath.Join(dir, "export.txt")
	exportLog := filepath.Join(dir, "export.log")

	out, err := r.executeFinsql(opCtx, "exportobjects", tempExport, filter, exportLog)
	if err != nil {
		return nil, err
	}
	if !out.OK {
		return nil, fmt.Errorf("finsql batch export %s failed (exit %d)", filter, out.ExitCode)
	}
	raw, err := os.ReadFile(tempExport)
	if err != nil {
		return nil, fmt.Errorf("finsql batch export did not create %s: %w", tempExport, err)
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, fmt.Errorf("finsql batch export %s produced empty file", filter)
	}
	decoded, err := codec.Decode(raw, r.cfg.EffectiveEncoding())
	if err != nil {
		return nil, fmt.Errorf("decode batch exported %s: %w", canonType, err)
	}
	decoded = stripBOM(decoded)
	chunks := splitExportObjects(decoded)
	result := make(map[ObjectKey]string, len(chunks))
	for _, chunk := range chunks {
		cleaned, err := CleanForExport(chunk)
		if err != nil {
			continue
		}
		cleaned = strings.TrimLeft(cleaned, "\r\n")
		if strings.TrimSpace(cleaned) != "" {
			cleaned = strings.TrimRight(cleaned, " \t\r\n") + "\r\n"
		}
		if !completeNAVObject(cleaned) {
			continue
		}
		objType, objID, _, ok := objectfile.ParseHeader([]byte(cleaned))
		if !ok {
			continue
		}
		k, err := canonicalObjectKey(ObjectKey{Type: objType, ID: objID})
		if err != nil || !wanted[k] {
			continue
		}
		result[k] = cleaned
	}
	return result, nil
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
