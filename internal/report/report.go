package report

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"sort"
	"strings"

	"prereviewcal/internal/config"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/rules"
	"prereviewcal/internal/uniqueness"
)

// SchemaVersion identifies the JSON output format produced by --format json.
const SchemaVersion = "1"

// Finding is a single normalized diagnostic ready for JSON output, Code Quality
// reporting, or GitLab MR review synchronization.
type Finding struct {
	File       string `json:"file"`
	Line       int    `json:"line"`
	OutputLine int    `json:"outputLine,omitempty"`
	Rule       string `json:"rule"`
	Severity   string `json:"severity"`
	Placement  string `json:"placement"`
	Message    string `json:"message"`
	// Messages carries the localized renderings ("rus"/"enu") of the
	// catalog-keyed message; it is only set when the underlying diagnostic or
	// conflict had a registered i18n key. Message stays the canonical English
	// string for manually constructed findings.
	Messages    map[string]string `json:"messages,omitempty"`
	Fixable     bool              `json:"fixable"`
	CodeSnippet string            `json:"codeSnippet,omitempty"`
	Fingerprint string            `json:"fingerprint"`
}

// MessageFor returns the finding message localized to lang ("rus" or "enu",
// anything unknown normalizes to the default language). It falls back to the
// canonical Message when no localized variant is stored.
func (f Finding) MessageFor(lang string) string {
	norm := i18n.Normalize(lang)
	if msg, ok := f.Messages[norm]; ok && msg != "" {
		return msg
	}
	return f.Message
}

// RenumberInfo records a CAL040 object-ID renumber action proposed for a file.
type RenumberInfo struct {
	NewID       int    `json:"newId"`
	NewFileName string `json:"newFileName,omitempty"`
}

// FileSummary aggregates per-file status.
type FileSummary struct {
	File      string        `json:"file"`
	NeedsFix  bool          `json:"needsFix"`
	FixCount  int           `json:"fixCount"`
	WarnCount int           `json:"warnCount"`
	ErrCount  int           `json:"errCount"`
	Renumber  *RenumberInfo `json:"renumber,omitempty"`
}

// ReportSummary holds aggregate counts across all checked files.
type ReportSummary struct {
	FilesChecked int `json:"filesChecked"`
	FilesNeedFix int `json:"filesNeedFix"`
	Total        int `json:"total"`
	Errors       int `json:"errors"`
	Warnings     int `json:"warnings"`
	Info         int `json:"info"`
	Fixable      int `json:"fixable"`
	Inline       int `json:"inline"`
	Summary      int `json:"summary"`
	Ignored      int `json:"ignored"`
}

// Report is the top-level structured output for `prereviewcal check --format json`.
type Report struct {
	Version  string `json:"version"`
	Language string `json:"language,omitempty"`
	BaseRef  string `json:"baseRef,omitempty"`
	HeadRef  string `json:"headRef,omitempty"`
	// BaseSHA and HeadSHA identify the immutable Git snapshot analyzed by this
	// report. Symbolic refs above are display/input names, not provenance.
	BaseSHA  string        `json:"baseSha,omitempty"`
	HeadSHA  string        `json:"headSha,omitempty"`
	Summary  ReportSummary `json:"summary"`
	Files    []FileSummary `json:"files"`
	Findings []Finding     `json:"findings"`
}

// Builder incrementally collects findings across files and computes stable fingerprints.
type Builder struct {
	cfg      *config.Config
	report   Report
	occCount map[string]int
}

// NewBuilder creates a Report builder using cfg for rule placement gradation.
func NewBuilder(cfg *config.Config, baseRef, headRef string) *Builder {
	if cfg == nil {
		cfg = config.Default()
	}
	return &Builder{
		cfg: cfg,
		report: Report{
			Version:  SchemaVersion,
			Language: cfg.LanguageValue(),
			BaseRef:  baseRef,
			HeadRef:  headRef,
			Files:    []FileSummary{},
			Findings: []Finding{},
		},
		occCount: make(map[string]int),
	}
}

// SetSnapshot records the immutable commits analyzed to produce this report.
func (b *Builder) SetSnapshot(baseSHA, headSHA string) {
	b.report.BaseSHA = baseSHA
	b.report.HeadSHA = headSHA
}

// AddConflict records a cross-file CAL040 uniqueness conflict.
func (b *Builder) AddConflict(c uniqueness.Conflict, sourceBytes []byte) {
	file := filepath.ToSlash(c.RelPath)
	line := c.Line
	if line <= 0 {
		line = 1
	}
	snippet := extractSnippet(sourceBytes, line)
	placement := b.cfg.RulePlacement(config.RuleNumericIDUniqueness)
	// CRITICAL: fingerprints are keyed on the CANONICAL English message so they
	// stay stable across languages and re-renders (the localized Message is a
	// display-only field).
	fp := b.nextFingerprint(file, config.RuleNumericIDUniqueness, snippet, c.Message)
	lang := b.cfg.LanguageValue()

	b.appendFinding(Finding{
		File:        file,
		Line:        line,
		Rule:        config.RuleNumericIDUniqueness,
		Severity:    b.cfg.RuleSeverity(config.RuleNumericIDUniqueness, string(rules.SeverityError)),
		Placement:   placement,
		Message:     c.LocalizedMessage(lang),
		Messages:    localizedMessages(c.MessageKey, c.LocalizedMessage),
		Fixable:     false,
		CodeSnippet: snippet,
		Fingerprint: fp,
	})
}

// AddFile records all diagnostics and status for a single checked file.
func (b *Builder) AddFile(relPath string, sourceBytes []byte, res *rules.Result, renum *uniqueness.Action) {
	file := filepath.ToSlash(relPath)
	lines := splitLines1Based(sourceBytes)

	fs := FileSummary{
		File:     file,
		NeedsFix: res != nil && res.Changed,
	}
	if renum != nil {
		fs.Renumber = &RenumberInfo{
			NewID:       renum.NewID,
			NewFileName: renum.NewFileName,
		}
	}

	if res != nil {
		for _, d := range res.Diagnostics {
			srcLine := d.SourceLine()
			if srcLine <= 0 {
				srcLine = 1
			}
			outLine := 0
			if d.Line > 0 && d.Line != srcLine {
				outLine = d.Line
			}
			snippet := ""
			if srcLine >= 1 && srcLine < len(lines) {
				snippet = strings.TrimSpace(lines[srcLine])
			}
			placement := b.cfg.RulePlacement(d.Rule)
			sev := string(d.Severity)
			if sev == "" {
				sev = string(rules.SeverityWarning)
			}
			sev = b.cfg.RuleSeverity(d.Rule, sev)

			if d.Fixed {
				fs.FixCount++
			} else if sev == string(rules.SeverityError) {
				fs.ErrCount++
			} else if sev == string(rules.SeverityWarning) {
				fs.WarnCount++
			}

			// CRITICAL: fingerprint on the canonical English d.Message so it
			// stays identical across output languages and preserves existing
			// GitLab MR inline thread fingerprints.
			fp := b.nextFingerprint(file, d.Rule, snippet, d.Message)
			lang := b.cfg.LanguageValue()
			msgKey := d.ProblemKey
			if msgKey == "" {
				msgKey = d.MessageKey
			}
			b.appendFinding(Finding{
				File:        file,
				Line:        srcLine,
				OutputLine:  outLine,
				Rule:        d.Rule,
				Severity:    sev,
				Placement:   placement,
				Message:     d.ProblemMessage(lang),
				Messages:    localizedMessages(msgKey, d.ProblemMessage),
				Fixable:     d.Fixed,
				CodeSnippet: snippet,
				Fingerprint: fp,
			})
		}
	}

	b.report.Files = append(b.report.Files, fs)
	b.report.Summary.FilesChecked++
	if fs.NeedsFix {
		b.report.Summary.FilesNeedFix++
	}
}

// localizedMessages builds the per-language rendering map for a catalog-keyed
// message. It returns nil for dynamically composed (keyless) messages, which
// carry only the canonical Message.
func localizedMessages(key string, localize func(lang string) string) map[string]string {
	if key == "" {
		return nil
	}
	return map[string]string{
		i18n.LangENU: localize(i18n.LangENU),
		i18n.LangRUS: localize(i18n.LangRUS),
	}
}

func (b *Builder) appendFinding(f Finding) {
	b.report.Findings = append(b.report.Findings, f)
	b.report.Summary.Total++
	switch f.Severity {
	case string(rules.SeverityError):
		b.report.Summary.Errors++
	case string(rules.SeverityInfo):
		b.report.Summary.Info++
	default:
		b.report.Summary.Warnings++
	}
	if f.Fixable {
		b.report.Summary.Fixable++
	}
	switch f.Placement {
	case config.PlacementInline:
		b.report.Summary.Inline++
	case config.PlacementIgnore:
		b.report.Summary.Ignored++
	default:
		b.report.Summary.Summary++
	}
}

func (b *Builder) nextFingerprint(file, rule, snippet, message string) string {
	key := fingerprintBaseKey(file, rule, snippet, message)
	occ := b.occCount[key]
	b.occCount[key] = occ + 1
	return ComputeFingerprint(file, rule, snippet, message, occ)
}

// Build finalizes and returns the Report with findings sorted deterministically
// by file, line, severity priority, and rule.
func (b *Builder) Build() *Report {
	out := b.report
	sort.SliceStable(out.Findings, func(i, j int) bool {
		a, c := out.Findings[i], out.Findings[j]
		if a.File != c.File {
			return a.File < c.File
		}
		if a.Line != c.Line {
			return a.Line < c.Line
		}
		pa, pc := SeverityRank(a.Severity), SeverityRank(c.Severity)
		if pa != pc {
			return pa < pc
		}
		if a.Rule != c.Rule {
			return a.Rule < c.Rule
		}
		return a.Message < c.Message
	})
	return &out
}

// SeverityRank returns a sort key where smaller means higher severity.
func SeverityRank(sev string) int {
	switch strings.ToLower(sev) {
	case string(rules.SeverityError):
		return 0
	case string(rules.SeverityWarning):
		return 1
	default:
		return 2
	}
}

func fingerprintBaseKey(file, rule, snippet, message string) string {
	normFile := filepath.ToSlash(strings.TrimSpace(file))
	normRule := strings.ToUpper(strings.TrimSpace(rule))
	normSnippet := strings.Join(strings.Fields(snippet), " ")
	normMsg := strings.Join(strings.Fields(message), " ")
	return normFile + "\x00" + normRule + "\x00" + normSnippet + "\x00" + normMsg
}

// ComputeFingerprint produces a stable 16-hex-char SHA-256 fingerprint for a
// finding. Because it keys on file, rule, normalized code snippet, message, and
// occurrence index (rather than line number), inserting lines above an issue
// does not change its fingerprint across MR pushes.
func ComputeFingerprint(file, rule, snippet, message string, occurrence int) string {
	base := fingerprintBaseKey(file, rule, snippet, message)
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%d", base, occurrence)))
	return hex.EncodeToString(sum[:8])
}

// WriteJSON encodes r as indented JSON to w.
func WriteJSON(w io.Writer, r *Report) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(r)
}

// ParseJSON decodes a Report produced by WriteJSON.
func ParseJSON(data []byte) (*Report, error) {
	var r Report
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, fmt.Errorf("parse review report JSON: %w", err)
	}
	return &r, nil
}

// CodeQualityIssue matches the GitLab Code Quality (CodeClimate) JSON schema,
// supported by GitLab CE 19.5+ MR Reports tab (`artifacts:reports:codequality`).
type CodeQualityIssue struct {
	Description string              `json:"description"`
	CheckName   string              `json:"check_name"`
	Fingerprint string              `json:"fingerprint"`
	Severity    string              `json:"severity"`
	Location    CodeQualityLocation `json:"location"`
}

type CodeQualityLocation struct {
	Path  string           `json:"path"`
	Lines CodeQualityLines `json:"lines"`
}

type CodeQualityLines struct {
	Begin int `json:"begin"`
}

// ToCodeQuality converts all non-ignored findings into GitLab Code Quality JSON
// entries, using each report's configured Language for descriptions (empty
// Language falls back to the default language).
func ToCodeQuality(r *Report) []CodeQualityIssue {
	return ToCodeQualityForLanguage(r, r.Language)
}

// ToCodeQualityForLanguage converts all non-ignored findings into GitLab Code
// Quality JSON entries with descriptions localized to lang. Findings without a
// stored localized variant fall back to their canonical Message.
func ToCodeQualityForLanguage(r *Report, lang string) []CodeQualityIssue {
	issues := make([]CodeQualityIssue, 0, len(r.Findings))
	for _, f := range r.Findings {
		if f.Placement == config.PlacementIgnore {
			continue
		}
		line := f.Line
		if line <= 0 {
			line = 1
		}
		issues = append(issues, CodeQualityIssue{
			Description: fmt.Sprintf("[%s] %s", f.Rule, f.MessageFor(lang)),
			CheckName:   f.Rule,
			Fingerprint: f.Fingerprint,
			Severity:    codeQualitySeverity(f),
			Location: CodeQualityLocation{
				Path:  filepath.ToSlash(f.File),
				Lines: CodeQualityLines{Begin: line},
			},
		})
	}
	return issues
}

// WriteCodeQualityJSON writes r in GitLab Code Quality JSON format to w, using
// the report's configured Language for descriptions.
func WriteCodeQualityJSON(w io.Writer, r *Report) error {
	return writeCodeQuality(w, ToCodeQuality(r))
}

// WriteCodeQualityJSONForLanguage writes r in GitLab Code Quality JSON format
// to w with descriptions localized to lang.
func WriteCodeQualityJSONForLanguage(w io.Writer, r *Report, lang string) error {
	return writeCodeQuality(w, ToCodeQualityForLanguage(r, lang))
}

func writeCodeQuality(w io.Writer, issues []CodeQualityIssue) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(issues)
}

func codeQualitySeverity(f Finding) string {
	switch f.Severity {
	case string(rules.SeverityError):
		if f.Rule == config.RuleNumericIDUniqueness || f.Rule == config.RuleDuplicateName {
			return "blocker"
		}
		return "critical"
	case string(rules.SeverityWarning):
		if f.Placement == config.PlacementInline {
			return "major"
		}
		return "minor"
	default:
		return "info"
	}
}

// HasNonIgnoredFindings reports whether r contains at least one finding whose
// placement is not "ignore".
func HasNonIgnoredFindings(r *Report) bool {
	if r == nil {
		return false
	}
	for _, f := range r.Findings {
		if f.Placement != config.PlacementIgnore {
			return true
		}
	}
	return false
}

// ShouldFail reports whether a review run should exit with status 1 under the
// configured failOn policy ("error", "inline", "any", or "never").
func ShouldFail(r *Report, failOn string) bool {
	if r == nil {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(failOn)) {
	case config.FailOnNever:
		return false
	case config.FailOnAny:
		for _, f := range r.Findings {
			if f.Placement != config.PlacementIgnore {
				return true
			}
		}
		return false
	case config.FailOnInline:
		for _, f := range r.Findings {
			if f.Placement == config.PlacementInline {
				return true
			}
		}
		return false
	default: // FailOnError
		for _, f := range r.Findings {
			if f.Placement != config.PlacementIgnore && f.Severity == string(rules.SeverityError) {
				return true
			}
		}
		return false
	}
}

// ShouldFailFiltered applies the failOn policy while treating acknowledged
// non-error findings as suppressed. Errors remain fail-worthy regardless of
// manual thread resolution.
func ShouldFailFiltered(r *Report, failOn string, suppressed map[string]bool) bool {
	if r == nil {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(failOn)) {
	case config.FailOnNever:
		return false
	case config.FailOnError, "":
		for _, f := range r.Findings {
			if f.Placement != config.PlacementIgnore && strings.EqualFold(strings.TrimSpace(f.Severity), string(rules.SeverityError)) {
				return true
			}
		}
	case config.FailOnInline:
		for _, f := range r.Findings {
			if f.Placement == config.PlacementInline &&
				(strings.EqualFold(strings.TrimSpace(f.Severity), string(rules.SeverityError)) || !suppressed[strings.ToLower(f.Fingerprint)]) {
				return true
			}
		}
	case config.FailOnAny:
		for _, f := range r.Findings {
			if f.Placement != config.PlacementIgnore &&
				(strings.EqualFold(strings.TrimSpace(f.Severity), string(rules.SeverityError)) || !suppressed[strings.ToLower(f.Fingerprint)]) {
				return true
			}
		}
	default:
		for _, f := range r.Findings {
			if f.Placement != config.PlacementIgnore && strings.EqualFold(strings.TrimSpace(f.Severity), string(rules.SeverityError)) {
				return true
			}
		}
	}
	return false
}

func splitLines1Based(b []byte) []string {
	if len(b) == 0 {
		return nil
	}
	parts := strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n")
	res := make([]string, len(parts)+1)
	for i, p := range parts {
		res[i+1] = p
	}
	return res
}

func extractSnippet(b []byte, line int) string {
	lines := splitLines1Based(b)
	if line >= 1 && line < len(lines) {
		return strings.TrimSpace(lines[line])
	}
	return ""
}
