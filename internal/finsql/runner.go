package finsql

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"prereviewcal/internal/codec"
	"prereviewcal/internal/config"
	"prereviewcal/internal/objectfile"
	"prereviewcal/internal/textpos"
)

// Runner executes finsql.exe operations strictly one at a time because the
// NAV development environment locks the database while it runs.
type Runner struct {
	cfg       config.FinsqlConfig
	lang      string
	now       func() time.Time
	resultDir string
	workDir   string
	opLock    chan struct{}
}

// Option customizes a Runner.
type Option func(*Runner)

// WithClock injects a deterministic clock for Date/Time and result timestamps.
func WithClock(now func() time.Time) Option {
	return func(r *Runner) {
		if now != nil {
			r.now = now
		}
	}
}

// WithLanguage sets the language ("rus" or "enu") used for dateFormat defaults.
func WithLanguage(lang string) Option {
	return func(r *Runner) {
		if norm, ok := config.NormalizeLanguage(lang); ok {
			r.lang = norm
		}
	}
}

// WithResultDir overrides the directory for .prereviewcal/compile/*.json files.
func WithResultDir(dir string) Option {
	return func(r *Runner) {
		if strings.TrimSpace(dir) != "" {
			r.resultDir = dir
		}
	}
}

// WithWorkingDir overrides the working directory for finsql.exe and for
// locating navcommandresult.txt written outside the logfile folder.
func WithWorkingDir(dir string) Option {
	return func(r *Runner) {
		r.workDir = dir
	}
}

// NewRunner creates a Runner for cfg.
func NewRunner(cfg config.FinsqlConfig, opts ...Option) *Runner {
	r := &Runner{
		cfg:       cfg,
		lang:      config.DefaultLanguage,
		now:       time.Now,
		resultDir: filepath.Join(".prereviewcal", "compile"),
		opLock:    make(chan struct{}, 1),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(r)
		}
	}
	if norm, ok := config.NormalizeLanguage(r.lang); ok {
		r.lang = norm
	} else {
		r.lang = config.DefaultLanguage
	}
	return r
}

// Config returns the runner configuration.
func (r *Runner) Config() config.FinsqlConfig {
	return r.cfg
}

func (r *Runner) resolveFinsqlPath() (string, error) {
	if envPath := strings.TrimSpace(os.Getenv("PREREVIEWCAL_FINSQL")); envPath != "" {
		return envPath, nil
	}
	if p := strings.TrimSpace(r.cfg.Path); p != "" {
		return p, nil
	}
	return "", fmt.Errorf("finsql path is not configured (set finsql.path in %s or PREREVIEWCAL_FINSQL)", config.LocalFileName)
}

func (r *Runner) acquire(ctx context.Context) (context.Context, func(), error) {
	if ctx == nil {
		ctx = context.Background()
	}
	opCtx, cancel := context.WithTimeout(ctx, r.cfg.EffectiveTimeout())
	select {
	case r.opLock <- struct{}{}:
		release := func() {
			<-r.opLock
			cancel()
		}
		return opCtx, release, nil
	case <-opCtx.Done():
		cancel()
		return nil, nil, opCtx.Err()
	}
}

// ImportFile imports a single UTF-8 NAV object file into the NAV database
// (importobjects only). The working file is never modified.
func (r *Runner) ImportFile(ctx context.Context, filePath string) (Result, error) {
	return r.importFile(ctx, filePath, false)
}

// CompileFile imports a single UTF-8 NAV object file and compiles it with
// finsql.exe (importobjects + compileobjects).
func (r *Runner) CompileFile(ctx context.Context, filePath string) (Result, error) {
	return r.importFile(ctx, filePath, true)
}

// ImportAndCompile runs the import pipeline and optionally compiles the object.
func (r *Runner) ImportAndCompile(ctx context.Context, filePath string, compile bool) (Result, error) {
	return r.importFile(ctx, filePath, compile)
}

func (r *Runner) importFile(ctx context.Context, filePath string, doCompile bool) (Result, error) {
	opCtx, release, err := r.acquire(ctx)
	if err != nil {
		return Result{FilePath: filepath.Clean(filePath), OK: false, Diagnostics: []Diagnostic{}}, err
	}
	defer release()

	now := r.now()
	res := Result{
		FilePath:    filepath.Clean(filePath),
		Timestamp:   now.Format(time.RFC3339),
		Diagnostics: []Diagnostic{},
	}
	if err := r.cfg.Validate(); err != nil {
		return res, err
	}

	rawData, err := os.ReadFile(filePath)
	if err != nil {
		return res, fmt.Errorf("read object file: %w", err)
	}
	data := rawData
	if len(data) >= 3 && data[0] == 0xEF && data[1] == 0xBB && data[2] == 0xBF {
		data = data[3:]
	}
	if !utf8.Valid(data) {
		return res, fmt.Errorf("object file %s is not valid UTF-8", filePath)
	}
	text := string(data)

	obj, err := objectfile.Parse(data)
	if err != nil {
		return res, fmt.Errorf("parse %s: %w", filePath, err)
	}
	res.ObjectType = obj.ObjectType
	res.ObjectID = obj.ObjectID

	dateFormat := r.cfg.EffectiveDateFormat(r.lang)
	prepared, err := PrepareForImport(text, dateFormat, now)
	if err != nil {
		return res, fmt.Errorf("prepare import file: %w", err)
	}

	encoding := r.cfg.EffectiveEncoding()
	encoded, unrep, encErr := codec.Encode(prepared, encoding)
	if len(unrep) > 0 {
		res.OK = false
		res.Diagnostics = unrepresentableDiagnostics(text, encoding)
		if _, werr := WriteResult(r.resultDir, res); werr != nil {
			return res, werr
		}
		return res, nil
	}
	if encErr != nil {
		return res, fmt.Errorf("encode import file: %w", encErr)
	}

	importOut, err := r.runImportObjects(opCtx, encoded)
	if err != nil {
		return res, err
	}
	applyOutcome(&res, importOut, obj, "Import failed")

	if !importOut.OK || !doCompile {
		if _, werr := WriteResult(r.resultDir, res); werr != nil {
			return res, werr
		}
		return res, nil
	}

	compileOut, err := r.runCompileObject(opCtx, ObjectKey{Type: obj.ObjectType, ID: obj.ObjectID})
	if err != nil {
		return res, err
	}
	applyOutcome(&res, compileOut, obj, "Compilation failed")

	if _, werr := WriteResult(r.resultDir, res); werr != nil {
		return res, werr
	}
	return res, nil
}

// newScratchDir creates a temporary directory for one finsql invocation. The
// returned cleanup removes it together with every file finsql wrote there.
func newScratchDir() (string, func(), error) {
	dir, err := os.MkdirTemp("", "prereviewcal-finsql-*")
	if err != nil {
		return "", nil, fmt.Errorf("create finsql temp directory: %w", err)
	}
	return dir, func() { _ = os.RemoveAll(dir) }, nil
}

// runImportObjects writes encoded NAV text to a temporary file and runs
// importobjects on it. The working file and the result directory are untouched.
func (r *Runner) runImportObjects(ctx context.Context, encoded []byte) (processOutcome, error) {
	dir, cleanup, err := newScratchDir()
	if err != nil {
		return processOutcome{}, err
	}
	defer cleanup()

	tempImport := filepath.Join(dir, "import.txt")
	if err := os.WriteFile(tempImport, encoded, 0o600); err != nil {
		return processOutcome{}, fmt.Errorf("write temporary import file: %w", err)
	}
	return r.executeFinsql(ctx, "importobjects", tempImport, "", filepath.Join(dir, "import.log"))
}

// runCompileObject runs compileobjects for an object that is already loaded
// into the NAV database. It never imports text.
func (r *Runner) runCompileObject(ctx context.Context, key ObjectKey) (processOutcome, error) {
	dir, cleanup, err := newScratchDir()
	if err != nil {
		return processOutcome{}, err
	}
	defer cleanup()

	filter := fmt.Sprintf("Type=%s;ID=%d", key.Type, key.ID)
	return r.executeFinsql(ctx, "compileobjects", "", filter, filepath.Join(dir, "compile.log"))
}

// applyOutcome copies a finsql outcome into res. Diagnostics are bound to obj
// when the object text is known and are otherwise kept without byte ranges.
func applyOutcome(res *Result, out processOutcome, obj *objectfile.ObjectFile, failureMessage string) {
	res.ExitCode = out.ExitCode
	res.CommandResult = out.CommandResult.Raw
	res.OK = out.OK
	diags := BindDiagnostics(obj, out.Issues)
	if !out.OK {
		diags = ensureFailureDiagnostic(out, diags, failureMessage)
	}
	res.Diagnostics = diags
}

func unrepresentableDiagnostics(text, encoding string) []Diagnostic {
	_, unrep, _ := codec.Encode(text, encoding)
	idx := textpos.NewLineIndex(text)
	diags := make([]Diagnostic, 0, len(unrep))
	for _, u := range unrep {
		lineIdx := idx.LineOfOffset(u.Offset)
		pos := idx.OffsetToRunePos(u.Offset)
		end := u.Offset + utf8.RuneLen(u.Rune)
		if end <= u.Offset {
			end = u.Offset + 1
		}
		lineStart := idx.LineStart(lineIdx)
		lineEnd := idx.LineEnd(lineIdx)
		rawLine := ""
		if lineStart <= lineEnd && lineEnd <= len(text) {
			rawLine = text[lineStart:lineEnd]
		}
		diags = append(diags, Diagnostic{
			Message: fmt.Sprintf("character %q (U+%04X) at line %d, column %d is not representable in %s (byte offset %d)",
				u.Rune, u.Rune, lineIdx+1, pos.Col+1, encoding, u.Offset),
			Severity: "error",
			Line:     lineIdx + 1,
			Start:    u.Offset,
			End:      end,
			Raw:      rawLine,
		})
	}
	return diags
}

var (
	tempLogClauseRe = regexp.MustCompile(`(?i)\s*(?:see\s+the\s+error\s+log\b|for\s+more\s+information\b|дополнительные\s+сведения\b|см\.\s+[^\r\n]*журнал)[^\r\n]*prereviewcal-finsql-\S*\.?`)
	tempLogTokenRe  = regexp.MustCompile(`(?:[A-Za-z]:\\|/)?[^\r\n:]*prereviewcal-finsql-\S*`)
)

func sanitizeTempLogReference(msg string) string {
	s := strings.TrimSpace(msg)
	if !strings.Contains(s, "prereviewcal-finsql-") {
		return s
	}
	s = strings.TrimSpace(tempLogClauseRe.ReplaceAllString(s, ""))
	if strings.Contains(s, "prereviewcal-finsql-") {
		s = strings.TrimSpace(tempLogTokenRe.ReplaceAllString(s, ""))
		s = strings.TrimRight(s, ": \t")
	}
	return s
}

func ensureFailureDiagnostic(out processOutcome, diags []Diagnostic, defaultMessage string) []Diagnostic {
	for _, d := range diags {
		if d.Severity == "error" {
			return diags
		}
	}
	msg := ""
	raw := ""
	if !out.HadResultFile {
		msg = "finsql did not create navcommandresult.txt"
		raw = out.ProcessOutput
		if raw == "" {
			raw = out.LogText
		}
	} else if logMsg := normalizeLogText(out.LogText); logMsg != "" {
		msg = logMsg
		raw = strings.TrimSpace(out.LogText)
	} else {
		msg = sanitizeTempLogReference(strings.TrimSpace(out.CommandResult.Message))
		if msg == "" {
			msg = sanitizeTempLogReference(strings.TrimSpace(out.CommandResult.Raw))
		}
		if msg == "" {
			msg = defaultMessage
		}
		raw = out.CommandResult.Raw
		if raw == "" {
			raw = out.ProcessOutput
		}
	}
	diags = append(diags, Diagnostic{
		Message:  msg,
		Severity: "error",
		Line:     0,
		Start:    -1,
		End:      -1,
		Raw:      raw,
	})
	return diags
}

// ExportObject exports a single NAV object via finsql.exe command=exportobjects,
// decodes it from the configured finsql OEM encoding to UTF-8, and cleans
// volatile OBJECT-PROPERTIES via CleanForExport.
func (r *Runner) ExportObject(ctx context.Context, objType string, objID int) (string, error) {
	key, err := canonicalObjectKey(ObjectKey{Type: objType, ID: objID})
	if err != nil {
		return "", err
	}
	canonType := key.Type
	if err := r.cfg.Validate(); err != nil {
		return "", err
	}

	opCtx, release, err := r.acquire(ctx)
	if err != nil {
		return "", err
	}
	defer release()

	tmpDir, err := os.MkdirTemp("", "prereviewcal-finsql-export-*")
	if err != nil {
		return "", fmt.Errorf("create finsql export temp directory: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	tempExport := filepath.Join(tmpDir, "export.txt")
	exportLog := filepath.Join(tmpDir, "export.log")
	filter := fmt.Sprintf("Type=%s;ID=%d", canonType, objID)
	out, err := r.executeFinsql(opCtx, "exportobjects", tempExport, filter, exportLog)
	if err != nil {
		return "", err
	}
	if !out.OK {
		return "", formatExportFailureError(canonType, objID, out)
	}

	raw, err := os.ReadFile(tempExport)
	if err != nil {
		return "", fmt.Errorf("finsql export did not create %s: %w", tempExport, err)
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return "", fmt.Errorf("finsql export for %s %d produced empty file", canonType, objID)
	}

	decoded, err := codec.Decode(raw, r.cfg.EffectiveEncoding())
	if err != nil {
		return "", fmt.Errorf("decode exported %s %d: %w", canonType, objID, err)
	}
	cleaned, err := CleanForExport(decoded)
	if err != nil {
		return "", fmt.Errorf("clean exported %s %d: %w", canonType, objID, err)
	}
	cleaned = strings.TrimLeft(cleaned, "\r\n")
	if strings.TrimSpace(cleaned) != "" {
		cleaned = strings.TrimRight(cleaned, " \t\r\n") + "\r\n"
	}
	return cleaned, nil
}

func formatExportFailureError(objType string, objID int, out processOutcome) error {
	diags := ensureFailureDiagnostic(out, BindDiagnostics(nil, out.Issues), "Export failed")
	for _, d := range diags {
		if msg := strings.TrimSpace(d.Message); msg != "" {
			return fmt.Errorf("finsql export %s %d failed (exit %d): %s", objType, objID, out.ExitCode, msg)
		}
	}
	if raw := strings.TrimSpace(out.CommandResult.Raw); raw != "" {
		return fmt.Errorf("finsql export %s %d failed (exit %d): %s", objType, objID, out.ExitCode, raw)
	}
	return fmt.Errorf("finsql export %s %d failed (exit %d)", objType, objID, out.ExitCode)
}

// ExportObjects runs exportobjects, decodes the result from finsql.encoding,
// splits multi-object exports, cleans OBJECT-PROPERTIES in each object and
// writes UTF-8 files named according to naming.
func (r *Runner) ExportObjects(ctx context.Context, filter, outDir string, naming config.FileNamingConfig) (ExportResult, error) {
	res := ExportResult{Diagnostics: []Diagnostic{}}
	opCtx, release, err := r.acquire(ctx)
	if err != nil {
		return res, err
	}
	defer release()

	if err := r.cfg.Validate(); err != nil {
		return res, err
	}
	tmpDir, err := os.MkdirTemp("", "prereviewcal-finsql-*")
	if err != nil {
		return res, fmt.Errorf("create finsql temp directory: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	exportFile := filepath.Join(tmpDir, "export.txt")
	exportLog := filepath.Join(tmpDir, "export.log")
	out, err := r.executeFinsql(opCtx, "exportobjects", exportFile, filter, exportLog)
	if err != nil {
		return res, err
	}
	res.ExitCode = out.ExitCode
	res.CommandResult = out.CommandResult.Raw
	res.Diagnostics = BindDiagnostics(nil, out.Issues)
	if !out.OK {
		res.Diagnostics = ensureFailureDiagnostic(out, res.Diagnostics, "Export failed")
		res.OK = false
		return res, nil
	}

	rawExport, err := os.ReadFile(exportFile)
	if err != nil {
		res.OK = false
		return res, fmt.Errorf("finsql export did not create %s: %w", exportFile, err)
	}
	decoded, err := codec.Decode(rawExport, r.cfg.EffectiveEncoding())
	if err != nil {
		res.OK = false
		return res, fmt.Errorf("decode exported objects: %w", err)
	}
	decoded = stripBOM(decoded)
	chunks := splitExportObjects(decoded)
	if len(chunks) == 0 {
		res.OK = false
		return res, fmt.Errorf("exported file contains no NAV objects")
	}
	if strings.TrimSpace(outDir) == "" {
		outDir = "."
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		res.OK = false
		return res, fmt.Errorf("create export output directory: %w", err)
	}
	for _, chunk := range chunks {
		cleaned, err := CleanForExport(chunk)
		if err != nil {
			res.OK = false
			return res, err
		}
		obj, err := objectfile.Parse([]byte(cleaned))
		if err != nil {
			res.OK = false
			return res, fmt.Errorf("parse exported object: %w", err)
		}
		filename := naming.FormatFilename(obj.ObjectType, obj.ObjectID, obj.ObjectName)
		dest := filepath.Join(outDir, filename)
		if err := os.WriteFile(dest, []byte(cleaned), 0o644); err != nil {
			res.OK = false
			return res, fmt.Errorf("write exported object %s: %w", dest, err)
		}
		res.Files = append(res.Files, ExportedObject{
			ObjectType: obj.ObjectType,
			ObjectID:   obj.ObjectID,
			ObjectName: obj.ObjectName,
			FilePath:   dest,
		})
	}
	res.OK = true
	return res, nil
}

var exportHeaderRe = regexp.MustCompile(`(?im)^OBJECT[ \t]+(?:Table|Form|Report|Dataport|Codeunit|XMLport|MenuSuite|Page|Query)[ \t]+\d+\b`)

// topLevelExportObjectStarts returns byte offsets of OBJECT headers found at
// the top level of a multi-object export, ignoring headers inside braces or
// RDLDATA/WORDLAYOUT raw blocks.
func topLevelExportObjectStarts(text string) []int {
	var starts []int
	var st navBlockState
	pos := 0
	for pos <= len(text) {
		end := pos
		for end < len(text) && text[end] != '\n' && text[end] != '\r' {
			end++
		}
		line := text[pos:end]
		if st.rawEnd == "" && st.depth == 0 && (!st.opened || st.closed) && exportHeaderRe.MatchString(line) {
			starts = append(starts, pos)
			st = navBlockState{}
		}
		st.advance(line)
		if end >= len(text) {
			break
		}
		if text[end] == '\r' && end+1 < len(text) && text[end+1] == '\n' {
			pos = end + 2
		} else {
			pos = end + 1
		}
	}
	return starts
}

func splitExportObjects(text string) []string {
	locs := topLevelExportObjectStarts(text)
	if len(locs) == 0 {
		if strings.TrimSpace(text) == "" {
			return nil
		}
		return []string{strings.TrimRight(text, " \t\r\n") + "\r\n"}
	}
	chunks := make([]string, 0, len(locs))
	for i, start := range locs {
		end := len(text)
		if i+1 < len(locs) {
			end = locs[i+1]
		}
		chunk := strings.TrimLeft(text[start:end], "\r\n")
		chunk = strings.TrimRight(chunk, " \t\r\n") + "\r\n"
		if strings.TrimSpace(chunk) != "" {
			chunks = append(chunks, chunk)
		}
	}
	return chunks
}
