package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
)

var regexCache sync.Map // map[string]*regexp.Regexp

func compileRegexpCached(pattern string) (*regexp.Regexp, error) {
	if v, ok := regexCache.Load(pattern); ok {
		return v.(*regexp.Regexp), nil
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, err
	}
	actual, _ := regexCache.LoadOrStore(pattern, re)
	return actual.(*regexp.Regexp), nil
}

const (
	RuleUnusedLocalVar     = "CAL001"
	RuleUnusedGlobalVar    = "CAL002"
	RuleUnusedParam        = "CAL003"
	RuleLocalTextConst     = "CAL004"
	RuleHardcodedTextConst = "CAL006"
	RuleNoWith             = "CAL005"
	RuleLocalVarSuffix     = "CAL010"
	RuleParamSuffix        = "CAL011"
	RuleIdentifierCasing   = "CAL012"
	RuleTempPrefix         = "CAL013"
	RuleTextConstSuffix    = "CAL014"
	// RuleLocalVarOrder (CAL015, AL AA0021) checks that local VAR declarations
	// in procedures and triggers are ordered by NAV type group (Record, Report,
	// Codeunit, XMLport, Page, Query, Form/Dataport, complex/system types,
	// scalars/others). Diagnostic-only by default; autoFix is opt-in.
	RuleLocalVarOrder   = "CAL015"
	RuleCallParens      = "CAL020"
	RuleRedundantParens = "CAL021"
	RuleRunTrigger      = "CAL022"
	RuleStrSubstNo      = "CAL023"
	RuleObjectID        = "CAL024"
	// RuleFieldCaption (CAL025, AL AA0448) suggests replacing FIELDNAME with
	// FIELDCAPTION and TABLENAME with TABLECAPTION in immediate substitution
	// arguments of ERROR / MESSAGE / CONFIRM. Diagnostic-only by default;
	// autoFix is opt-in.
	RuleFieldCaption          = "CAL025"
	RuleIndentation           = "CAL030"
	RuleBeginPlacement        = "CAL031"
	RuleSpacing               = "CAL032"
	RuleKeywordCasing         = "CAL033"
	RuleBlankLinesAndSemicols = "CAL034"
	RuleCommentedCode         = "CAL035"
	// RuleNumericIDUniqueness (CAL040) enforces uniqueness of numeric object/element
	// IDs introduced by git merges: object IDs against a priority baseline and
	// numeric element IDs (fields, page sections, report sections, menu items,
	// TextConst anchors) inside each object.
	RuleNumericIDUniqueness = "CAL040"
	// RuleDuplicateName (CAL041) enforces uniqueness of variable/parameter/
	// procedure names within their scope, cleaning up duplicates introduced
	// by git merges.
	RuleDuplicateName = "CAL041"
	// RuleStringPlaceholders (CAL050, AL AA0131) checks the number of %1..%99
	// placeholders in the format string of unqualified STRSUBSTNO / ERROR /
	// MESSAGE / CONFIRM calls against the number of supplied value arguments.
	// Read-only: it only reports warnings and never modifies the file.
	RuleStringPlaceholders = "CAL050"
	// RuleCalcDateFormula (CAL051, AL AA0462) warns when an unqualified builtin
	// CALCDATE() call uses a string date formula whose tokens are not enclosed
	// in angle brackets <...>. Only verified ENU offsets allow opt-in edits.
	RuleCalcDateFormula = "CAL051"
	// RuleRecordAccess (CAL052) checks Record data-access patterns (AL AA0181 +
	// AA0233 + LC0081): FINDSET without NEXT, GET/FINDFIRST/FINDLAST used with
	// NEXT, and existence checks that should use ISEMPTY. AutoFix opts in to
	// rewriting standalone COUNT comparisons.
	RuleRecordAccess = "CAL052"
	// RuleSetRangeFilter (CAL053, AL LC0008) warns (check-only) when a
	// SETRANGE FromValue/ToValue argument contains C/AL filter expression
	// operators (.., *, |, &, <, > or a leading @): SETFILTER must be used
	// for filter expressions instead.
	RuleSetRangeFilter = "CAL053"
	// RuleOptionCaptionCount (CAL054, AL AA0224) warns when an OptionCaptionML
	// language entry lists a different number of comma-separated options than
	// the OptionString of the same field/control/element. Read-only check.
	RuleOptionCaptionCount = "CAL054"
	// RuleEventSignature (CAL055) checks NAV 2017 / AL event signatures
	// (AL AA0207 + LC0073). AA0207: a non-LOCAL [EventSubscriber] procedure is
	// auto-fixed by inserting LOCAL before PROCEDURE (Pass 9b). LC0073: the
	// Boolean "handled" flags of event publishers ([Integration]/[Business] and
	// AL [IntegrationEvent]/[BusinessEvent]) that are not passed by VAR are
	// reported as warnings only; they are never auto-fixed.
	RuleEventSignature = "CAL055"
	// RuleCommitComment (CAL056) warns on unqualified built-in COMMIT() calls
	// without a leading or trailing explanatory comment (AL LC0002). Read-only:
	// it never modifies the file.
	RuleCommitComment = "CAL056"
	// RuleUnusedLocalProc (CAL057, AL AA0228) warns on LOCAL PROCEDURE
	// declarations in CODE that are never referenced anywhere else in the
	// object. Check-only: it never edits the file (unlike CAL001 Pass 9, which
	// auto-removes empty unreferenced local procedures).
	RuleUnusedLocalProc = "CAL057"
	// RuleUnreachableCode (CAL058, AL AA0136) reports statements that can
	// never execute because they follow an unconditional EXIT / ERROR in a
	// BEGIN..END, REPEAT..UNTIL or CASE ELSE statement sequence. Check-only.
	RuleUnreachableCode = "CAL058"
	// RuleStringTruncation (CAL059, AL AA0139) warns when a Text/Code value
	// with a statically known length exceeds the declared maximum length of
	// the assignment / VALIDATE target (potential silent truncation).
	// Check-only: never modifies file bytes.
	RuleStringTruncation = "CAL059"
	// RuleCalcFieldsTarget (CAL060, AL AA0211) warns when an argument of a
	// CALCFIELDS / SETAUTOCALCFIELDS call on a resolvable Record receiver is a
	// single identifier that is neither a FlowField nor a BLOB field of the
	// target table. Check-only: it never modifies file bytes.
	RuleCalcFieldsTarget = "CAL060"
	// RuleTransferFields (CAL061, AL LC0044) warns when fields with the same
	// ID in the source and destination tables of a TRANSFERFIELDS call have
	// incompatible types, or string source values may be truncated by the
	// destination length. Check-only: it never modifies file bytes.
	RuleTransferFields = "CAL061"
	// RuleFlowFilterAssign (CAL062, AL LC0074) warns (check-only) on direct
	// writes to FlowFilter fields: assignment operators (:=, +=, -=, *=, /=)
	// and VALIDATE(Field, ...) calls on Record variables or the implicit Rec of
	// the object - filters must be set with SETRANGE / SETFILTER instead.
	RuleFlowFilterAssign = "CAL062"
	// RuleRecordGetArgs (CAL063, AL LC0075) warns when a Record.GET() call
	// receives a number of arguments different from the table's primary key
	// or an argument whose statically known type/length is incompatible with
	// the corresponding primary key field. The single-Code-PK Setup-table
	// idiom (GLSetup.GET()) is exempt. Check-only: never modifies file bytes.
	RuleRecordGetArgs = "CAL063"

	RuleFilterMask     = "CAL068"
	RuleRelationLength = "CAL069"
	// RuleFlowFieldAssign (CAL070, AL LC0017) warns (check-only) on direct
	// assignments (:=, +=, -=, *=, /=) to a FlowField without an explanatory
	// comment.
	RuleFlowFieldAssign = "CAL070"
	RuleTempTrigger     = "CAL071"
	// RuleIsHandledReset (CAL073, AL LC0071) warns (check-only) when an
	// [EventSubscriber] procedure resets its VAR handled flag parameter back
	// to FALSE via direct assignment or CLEAR().
	RuleIsHandledReset = "CAL073"
	RuleEmptyAction    = "CAL074"

	// Read-only pre-compiler rules.
	RuleEventContract   = "CAL072"
	RuleUnresolvedIdent = "CAL080"
	RuleCallSignature   = "CAL081"
	RuleTypeMismatch    = "CAL082"
	RuleDeclIntegrity   = "CAL083"
	RuleMetadataRefs    = "CAL084"
	RuleSyntaxErrors    = "CAL085"
)

// DefaultObjectIDRange is used for object types without a configured range.
const DefaultObjectIDRange = "50000-99999"

// DefaultSuffixExcludePattern excludes objects under a TEST/ directory from
// variable/parameter suffix rules (CAL010, CAL011) by default.
const DefaultSuffixExcludePattern = `(?i)(^|/)TEST/`

// Output language codes (locale-neutral identifiers, not C/AL TextConst
// language codes): "rus" = Russian, "enu" = English.
const (
	LanguageRUS     = "rus"
	LanguageENU     = "enu"
	DefaultLanguage = LanguageRUS
)

// NormalizeLanguage maps a user-supplied language value to a canonical code.
// Leading/trailing spaces are trimmed and casing is ignored. It returns
// ok = false for any value other than "rus"/"enu".
func NormalizeLanguage(v string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case LanguageRUS:
		return LanguageRUS, true
	case LanguageENU:
		return LanguageENU, true
	default:
		return "", false
	}
}

// DefaultOnConflict is the default conflict policy.
const DefaultOnConflict = "error"

// IsKnownRuleCode reports whether code names a built-in rule. The check
// normalizes the input with strings.ToUpper(strings.TrimSpace(code)), so it is
// case-insensitive and tolerates surrounding whitespace. It reads the rule
// registry (see registry.go).
func IsKnownRuleCode(code string) bool {
	_, ok := LookupRuleMeta(code)
	return ok
}

// ParseRuleList splits a raw --only / --skip flag value by commas and returns
// the trimmed, non-empty tokens. Original casing is preserved (ApplyRuleFilter
// normalizes codes itself). It returns nil when no non-empty token remains.
func ParseRuleList(raw string) []string {
	var out []string
	for _, part := range strings.Split(raw, ",") {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

// Review placement tiers control where each rule's findings appear in MR review.
const (
	PlacementInline  = "inline"
	PlacementSummary = "summary"
	PlacementIgnore  = "ignore"
)

// Review resolved policies control what happens to bot inline threads once the
// underlying issue is fixed in a newer push.
const (
	ResolvedPolicyAutoResolve = "auto-resolve"
	ResolvedPolicyDeleteEmpty = "delete-empty"
	ResolvedPolicyKeep        = "keep"
)

// Review fail-on policies control the exit code of review commands.
const (
	FailOnError  = "error"
	FailOnInline = "inline"
	FailOnAny    = "any"
	FailOnNever  = "never"
)

// DefaultMaxInlineComments is the default cap on inline MR diff discussions.
const DefaultMaxInlineComments = 7

// ReviewConfig configures MR review gradation and GitLab comment synchronization.
type ReviewConfig struct {
	// DefaultPlacement is the fallback placement ("inline", "summary", or "ignore")
	// for rules that do not specify an explicit placement. Defaults to "summary".
	DefaultPlacement string `json:"defaultPlacement"`
	// MaxInlineComments caps the number of active inline MR diff threads.
	// Findings beyond the cap automatically spill into the summary comment.
	// 0 means unlimited. Default: 7.
	MaxInlineComments int `json:"maxInlineComments"`
	// ResolvedPolicy defines how fixed bot inline discussions are handled:
	// "auto-resolve" (default), "delete-empty", or "keep".
	ResolvedPolicy string `json:"resolvedPolicy"`
	// PostSummaryWhenClean controls whether a sticky summary comment is created
	// when no issues are found (existing summary notes are always updated).
	// Default: true.
	PostSummaryWhenClean *bool `json:"postSummaryWhenClean,omitempty"`
	// FailOn determines the CI exit code policy for gitlab-review:
	// "error" (default), "inline", "any", or "never".
	FailOn string `json:"failOn"`
	// WarnExitCode sets an optional non-zero exit code (3..125, e.g. 10) returned
	// by gitlab-review when non-ignored findings exist that do not trigger FailOn.
	// Combine with GitLab CI `allow_failure: { exit_codes: [10] }` to show a
	// 3-state pipeline traffic light: green (0), yellow warning (10), red fail (1).
	// 0 disables warning exit codes (returns 0 when FailOn does not trigger).
	WarnExitCode int `json:"warnExitCode,omitempty"`
}

// ShouldPostSummaryWhenClean reports whether a summary comment should be created
// when a review finds zero issues (default true).
func (r ReviewConfig) ShouldPostSummaryWhenClean() bool {
	return r.PostSummaryWhenClean == nil || *r.PostSummaryWhenClean
}

// DefaultRulePlacement returns the built-in default review placement for a rule code.
// High-signal bug, merge-conflict, and WITH-elimination rules default to "inline";
// formatting, style, naming, and other auto-fixable rules default to "summary".
// The value comes from the rule registry; unknown codes default to "summary".
func DefaultRulePlacement(code string) string {
	if meta, ok := LookupRuleMeta(code); ok {
		return meta.DefaultPlacement
	}
	return PlacementSummary
}

const defaultFileTemplate = "{prefix}{id} - {name}.txt"

type FileNamingConfig struct {
	Template     string            `json:"template"`
	TypePrefixes map[string]string `json:"typePrefixes"`
}

type RuleConfig struct {
	// CAL051 only. VerifiedFormulas lists exact literals checked in the
	// target NAV installation, without quotes or angle brackets.
	SourceLocale     string   `json:"sourceLocale,omitempty"`
	VerifiedFormulas []string `json:"verifiedFormulas,omitempty"`
	// AutoFix overrides the edit policy for CAL013–015, CAL022–025 and CAL051–052.
	AutoFix    *bool  `json:"autoFix,omitempty"`
	Enabled    *bool  `json:"enabled,omitempty"`
	Suffix     string `json:"suffix,omitempty"`
	IndentSize int    `json:"indentSize,omitempty"`
	// RenameSuffix is the CAL041 option: when non-empty (e.g. "P"), conflicting
	// (non-identical) merge duplicates are renamed with this suffix instead of
	// only being reported; references are updated within diff-changed code.
	RenameSuffix string `json:"renameSuffix,omitempty"`
	// Placement controls MR review gradation for this rule:
	// "inline" (attach to diff line), "summary" (grouped list), or "ignore".
	Placement string `json:"placement,omitempty"`
	// Severity optionally overrides the reported severity ("error", "warning",
	// or "info") for findings produced by this rule in JSON/Code Quality/GitLab
	// review output. Empty keeps each rule's built-in severity.
	Severity string `json:"severity,omitempty"`
	// ExcludePattern is an optional regexp matched against the normalized
	// ('/'-separated, cleaned) object file path. When it matches, the rule is
	// disabled for that file. Used by CAL010/CAL011 to exempt test objects
	// (which do not use L/P variable suffixes) from suffix enforcement.
	// Empty disables path-based exclusion for the rule; the default for
	// CAL010/CAL011 is DefaultSuffixExcludePattern.
	ExcludePattern string `json:"excludePattern,omitempty"`
}

type DiffConfig struct {
	// MaxOldFunctionLines is the maximum line count of an existing function/trigger BEGIN..END body
	// that will be transformed as a whole when touched in diff mode.
	// 0 means no limit (any touched old function is transformed as a whole).
	MaxOldFunctionLines int `json:"maxOldFunctionLines"`
}

// DefaultMaxLineLength is the default maximum line length in characters (task 4.1).
const DefaultMaxLineLength = 132

// Default patterns for the CAL035 commented-code cleanup (task 6.3).
const (
	DefaultCodeMarkerPattern = `^\s*//\s*LCG\s+[A-Za-z]{2,4}\s+(?:[A-Za-z]+-?\d+)\s+\d{2}\.\d{2}\.\d{4}(?:\s*(?:<<|>>).*)?$`
	// Pieces of DefaultCommentedCodePattern. An identifier or a dotted chain is
	// unquoted or "quoted"; call arguments allow nested (...), quoted literals and
	// spaced binary minus, but reject an unquoted ident-ident minus (mime-type).
	commentIdentRE = `(?:[\p{L}_][\p{L}\p{N}_]*|"[^"]*")`
	commentChainRE = commentIdentRE + `(?:\s*\.\s*` + commentIdentRE + `)*`
	commentArgsRE  = `(?:"[^"]*"|'(?:[^']|'')*'|\([^()]*\)|[^-'"()]|\s-\s|-\d)*`
	commentCallRE  = commentChainRE + `\(` + commentArgsRE + `\)`
	// commentBodyRE is the optional statement after THEN / DO that closes a
	// control header: nothing, BEGIN, EXIT, an assignment or a call.
	commentBodyRE = `(?:\s+(?:BEGIN\b|EXIT\b|` + commentChainRE + `\s*:=|` + commentCallRE + `)[^;]*)?\s*;?\s*$`
	// DefaultCommentedCodePattern is a compatibility sentinel for existing
	// configs. Keep its exact spelling so they continue to use the parser.
	DefaultCommentedCodePattern = `(?i)^(?:` +
		commentChainRE + `(?:\[[^\]]*\])?\s*(?::=|[-+*/]=)` + `|` +
		`(?:BEGIN|END|REPEAT|ELSE|THEN|EXIT)(?:\s+(?:BEGIN|END|REPEAT|ELSE|THEN|EXIT))*\s*;?\s*$` + `|` +
		`(?:THEN|ELSE)\s+(?:BEGIN\b|EXIT\b|IF\b|CASE\b|WITH\b|FOR\b|WHILE\b|REPEAT\b|` + commentChainRE + `\s*:=|` + commentCallRE + `)` + `|` +
		`IF\s+[^;]+\s+THEN` + commentBodyRE + `|` +
		`IF\s+(?:\([^;]*\)\s*$|NOT\s+` + commentChainRE + `\(|` + commentChainRE + `\s*(?:<>|<=|>=|=|<|>))` + `|` +
		`WHILE\s+[^;]+\s+DO` + commentBodyRE + `|` +
		`WITH\s+[^;]+\s+DO` + commentBodyRE + `|` +
		`FOR\s+[^;]*:=[^;]*\s+(?:TO|DOWNTO)\s+[^;]*\s+DO` + commentBodyRE + `|` +
		`CASE\s+[^;]+\s+OF\s*$` + `|` +
		`UNTIL\s+[^;]*(?:<>|<=|>=|=|<|>)[^;]*;?\s*$` + `|` +
		commentChainRE + `\s*;\s*$` + `|` +
		commentCallRE + `\s*;?\s*$` +
		`)`
	// LegacyDefaultCommentedCodePattern is the classifier shipped before the
	// parser-based CAL035 check. It is never compiled either; configs that still
	// carry it get the parser classifier (see UsesDefaultCommentedCodeClassifier).
	LegacyDefaultCommentedCodePattern = `(?i)(:=|;\s*$|^(IF\b.*\bTHEN\b|IF\b\s+(\(|NOT\b|[\p{L}_"][^;]*(=|<>|<|>|\.))|FOR\b.*\bDO\b|WHILE\b.*\bDO\b|WITH\b.*\bDO\b|CASE\b.*\bOF\b|UNTIL\b.*(=|<>|<|>|\()|(BEGIN|END|REPEAT|ELSE|THEN|EXIT)(\s+(BEGIN|ELSE))*\s*;?$|(THEN|ELSE)\s+(([\p{L}_][\p{L}\p{N}_"]*(\.[\p{L}\p{N}_"]+)*\s*\()|(BEGIN|IF|EXIT|WITH|CASE|FOR|WHILE|REPEAT)\b))|^[\p{L}_][\p{L}\p{N}_]*(\.[\p{L}\p{N}_"]+)*\s*\(.*\)\s*;?$)`
	DefaultKeepCommentPrefix          = "-"
)

// CommentsConfig configures the CAL035 commented-code rule (task 6.3).
//
// CommentedCodePattern is optional. When it is unset or holds a built-in value
// (see UsesDefaultCommentedCodeClassifier), the syntax parser classifies
// commented-out code. Any other value is a custom line-by-line regexp.
type CommentsConfig struct {
	CodeMarkerPattern    string `json:"codeMarkerPattern"`
	CommentedCodePattern string `json:"commentedCodePattern,omitempty"`
	KeepCommentPrefix    string `json:"keepCommentPrefix"`
}

// Patterns compiles the code-marker regexp and the custom commented-code regexp.
// The second value is nil for the built-in parser classifier, which is not
// compiled, and for an invalid custom pattern; use
// UsesDefaultCommentedCodeClassifier to tell these cases apart.
func (cc CommentsConfig) Patterns() (marker, commented *regexp.Regexp) {
	marker, _ = compileRegexpCached(cc.CodeMarkerPattern)
	if cc.UsesDefaultCommentedCodeClassifier() {
		return marker, nil
	}
	commented, _ = compileRegexpCached(cc.CommentedCodePattern)
	return
}

// UsesDefaultCommentedCodeClassifier reports whether commentedCodePattern is
// unset or one of the built-in values (current or legacy default). Those configs
// use the parser-based CAL035 classifier; a custom regex keeps line-by-line matching.
func (cc CommentsConfig) UsesDefaultCommentedCodeClassifier() bool {
	switch cc.CommentedCodePattern {
	case "", DefaultCommentedCodePattern, LegacyDefaultCommentedCodePattern:
		return true
	}
	return false
}

// TextConstConfig configures CAL006 (hardcoded-textconst, task 6.4).
type TextConstConfig struct {
	Languages         []string `json:"languages"`
	SkipTestCodeunits *bool    `json:"skipTestCodeunits,omitempty"`
	ExcludeFunctions  []string `json:"excludeFunctions"`
	ExcludePatterns   []string `json:"excludePatterns"`
}

// SkipTestObjects reports whether CAL006 must skip objects with
// Subtype=Test / Subtype=TestRunner (default true).
func (tc TextConstConfig) SkipTestObjects() bool {
	return tc.SkipTestCodeunits == nil || *tc.SkipTestCodeunits
}

// DefaultTextConst returns the default CAL006 configuration: ENU/RUS languages,
// technical argument-position functions excluded (plus the ASSERT.* test-helper
// prefix mask), SQL-statement / JSON-brace default exclude patterns
// (overridable in .prereviewcal.json).
func DefaultTextConst() TextConstConfig {
	return TextConstConfig{
		Languages:        []string{"ENU", "RUS"},
		ExcludeFunctions: []string{"SETFILTER", "SETRANGE", "CALCDATE", "DELCHR", "CONVERTSTR", "STRPOS", "ASSERT.*"},
		ExcludePatterns: []string{
			`(?i)^\s*(SELECT\b|INSERT\s+INTO|UPDATE\s+\w+\s+SET|DELETE\s+FROM|EXEC(UTE)?\s)`,
			`^\s*[\{\["]`,
		},
	}
}

// CompiledExcludes compiles ExcludePatterns, skipping invalid regexps
// (validated at config Parse time).
func (tc TextConstConfig) CompiledExcludes() []*regexp.Regexp {
	var res []*regexp.Regexp
	for _, p := range tc.ExcludePatterns {
		if re, err := compileRegexpCached(p); err == nil {
			res = append(res, re)
		}
	}
	return res
}

// UniquenessConfig configures CAL040 (numeric ID uniqueness across git merges).
//
// PrioritySource is a git ref whose tree is authoritative: numeric object IDs
// present in that ref are never changed; duplicate IDs among diff-changed
// (incoming) objects get renumbered upward from the maximum used ID in the
// configured range (e.g. "origin/TEST" when merging into TEST,
// "origin/master" when pulling master).
//
// ObjectIDRanges maps a NAV object type (or "Default") to an "min-max" ID range.
// OnConflict is "error" (default: duplicate involving a changed existing object
// is reported as an unresolvable conflict) or "renumber" (auto-renumber anyway).
type UniquenessConfig struct {
	PrioritySource string            `json:"prioritySource"`
	ObjectIDRanges map[string]string `json:"objectIDRanges"`
	OnConflict     string            `json:"onConflict"`
}

// RangeFor returns the numeric object ID range for an object type
// (case-insensitive lookup, falls back to "Default", then 50000-99999).
func (u UniquenessConfig) RangeFor(objectType string) (min, max int) {
	spec, ok := u.ObjectIDRanges[objectType]
	if !ok {
		for k, v := range u.ObjectIDRanges {
			if strings.EqualFold(k, objectType) {
				spec, ok = v, true
				break
			}
		}
	}
	if !ok {
		spec = u.ObjectIDRanges["Default"]
	}
	if strings.TrimSpace(spec) == "" {
		spec = DefaultObjectIDRange
	}
	return parseIDRange(spec)
}

func parseIDRange(spec string) (min, max int) {
	spec = strings.TrimSpace(spec)
	if dash := strings.IndexByte(spec, '-'); dash > 0 {
		lo, err1 := strconv.Atoi(strings.TrimSpace(spec[:dash]))
		hi, err2 := strconv.Atoi(strings.TrimSpace(spec[dash+1:]))
		if err1 == nil && err2 == nil && lo <= hi {
			return lo, hi
		}
		return 0, 0
	}
	v, err := strconv.Atoi(spec)
	if err != nil {
		return 0, 0
	}
	return v, v
}

// ConflictMode returns the normalized onConflict policy ("error" or "renumber").
func (u UniquenessConfig) ConflictMode() string {
	switch strings.ToLower(strings.TrimSpace(u.OnConflict)) {
	case "renumber", "auto", "auto-renumber":
		return "renumber"
	default:
		return DefaultOnConflict
	}
}

type Config struct {
	Encoding      string                `json:"encoding"`
	LineEnding    string                `json:"lineEnding"`
	Language      string                `json:"language"`
	SymbolsDir    string                `json:"symbolsDir"`
	MaxLineLength int                   `json:"maxLineLength"`
	Comments      CommentsConfig        `json:"comments"`
	TextConst     TextConstConfig       `json:"textConst"`
	FileNaming    FileNamingConfig      `json:"fileNaming"`
	Diff          DiffConfig            `json:"diff"`
	Uniqueness    UniquenessConfig      `json:"uniqueness"`
	Review        ReviewConfig          `json:"review"`
	GitLab        GitLabConfig          `json:"gitlab,omitempty"`
	Jira          JiraConfig            `json:"jira,omitempty"`
	Finsql        FinsqlConfig          `json:"-"` // Local only.
	LSP           LSPConfig             `json:"lsp"`
	NavSync       NavSyncConfig         `json:"navSync"`
	Rules         map[string]RuleConfig `json:"rules"`
}

func boolPtr(v bool) *bool { return &v }

// Default returns the default PreReviewCAL configuration.
func Default() *Config {
	rules := make(map[string]RuleConfig, len(AllRuleCodes))
	for _, code := range AllRuleCodes {
		rc := RuleConfig{
			Enabled:   boolPtr(true),
			Placement: DefaultRulePlacement(code),
		}
		switch code {
		case RuleLocalVarSuffix:
			rc.Suffix = "L"
			rc.ExcludePattern = DefaultSuffixExcludePattern
		case RuleParamSuffix:
			rc.Suffix = "P"
			rc.ExcludePattern = DefaultSuffixExcludePattern
		case RuleIndentation:
			rc.IndentSize = 2
		}
		rules[code] = rc
	}
	return &Config{
		Encoding:      "utf-8-nobom",
		LineEnding:    "preserve",
		Language:      DefaultLanguage,
		MaxLineLength: DefaultMaxLineLength,
		Comments: CommentsConfig{
			CodeMarkerPattern: DefaultCodeMarkerPattern,
			KeepCommentPrefix: DefaultKeepCommentPrefix,
		},
		TextConst: TextConstConfig{
			Languages:         append([]string{}, DefaultTextConst().Languages...),
			SkipTestCodeunits: boolPtr(true),
			ExcludeFunctions:  append([]string{}, DefaultTextConst().ExcludeFunctions...),
			ExcludePatterns:   append([]string{}, DefaultTextConst().ExcludePatterns...),
		},
		FileNaming: FileNamingConfig{
			Template: defaultFileTemplate,
			TypePrefixes: map[string]string{
				"Table":     "t",
				"Page":      "p",
				"Report":    "r",
				"Codeunit":  "c",
				"XMLport":   "x",
				"Query":     "q",
				"MenuSuite": "m",
				"Form":      "f",
				"Dataport":  "d",
			},
		},
		Diff: DiffConfig{
			MaxOldFunctionLines: 50,
		},
		Uniqueness: UniquenessConfig{
			PrioritySource: "",
			ObjectIDRanges: map[string]string{"Default": DefaultObjectIDRange},
			OnConflict:     DefaultOnConflict,
		},
		Review: ReviewConfig{
			DefaultPlacement:     PlacementSummary,
			MaxInlineComments:    DefaultMaxInlineComments,
			ResolvedPolicy:       ResolvedPolicyAutoResolve,
			PostSummaryWhenClean: boolPtr(true),
			FailOn:               FailOnError,
		},
		Finsql:  DefaultFinsql(),
		LSP:     DefaultLSP(),
		NavSync: DefaultNavSync(),
		Rules:   rules,
	}
}

// AllDisabled returns a copy of Default with every rule disabled (useful for round-trip tests).
func AllDisabled() *Config {
	cfg := Default()
	for _, code := range AllRuleCodes {
		rc := cfg.Rules[code]
		rc.Enabled = boolPtr(false)
		cfg.Rules[code] = rc
	}
	return cfg
}

// Load reads only project settings. Analysis and GitLab review use this path.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Parse(data)
}

// rawRuleConfig mirrors RuleConfig for unmarshaling, with ExcludePattern as a
// pointer so that omitting it in JSON keeps the default value while an explicit
// "" clears (disables) the exclusion.
type rawRuleConfig struct {
	SourceLocale     string   `json:"sourceLocale,omitempty"`
	VerifiedFormulas []string `json:"verifiedFormulas,omitempty"`
	AutoFix          *bool    `json:"autoFix,omitempty"`
	Enabled          *bool    `json:"enabled,omitempty"`
	Suffix           string   `json:"suffix,omitempty"`
	IndentSize       int      `json:"indentSize,omitempty"`
	RenameSuffix     string   `json:"renameSuffix,omitempty"`
	Placement        string   `json:"placement,omitempty"`
	Severity         string   `json:"severity,omitempty"`
	ExcludePattern   *string  `json:"excludePattern,omitempty"`
}

// Parse unmarshals JSON config bytes on top of Default().
func Parse(data []byte) (*Config, error) {
	cfg := Default()

	var raw struct {
		Encoding      string            `json:"encoding"`
		LineEnding    string            `json:"lineEnding"`
		Language      string            `json:"language"`
		SymbolsDir    string            `json:"symbolsDir"`
		MaxLineLength *int              `json:"maxLineLength"`
		Comments      *CommentsConfig   `json:"comments"`
		TextConst     *TextConstConfig  `json:"textConst"`
		FileNaming    *FileNamingConfig `json:"fileNaming"`
		Diff          *struct {
			MaxOldFunctionLines *int `json:"maxOldFunctionLines"`
		} `json:"diff"`
		Uniqueness *UniquenessConfig `json:"uniqueness"`
		Review     *struct {
			DefaultPlacement     string `json:"defaultPlacement"`
			MaxInlineComments    *int   `json:"maxInlineComments"`
			ResolvedPolicy       string `json:"resolvedPolicy"`
			PostSummaryWhenClean *bool  `json:"postSummaryWhenClean"`
			FailOn               string `json:"failOn"`
			WarnExitCode         *int   `json:"warnExitCode"`
		} `json:"review"`
		GitLab  json.RawMessage          `json:"gitlab"`
		Jira    json.RawMessage          `json:"jira"`
		LSP     json.RawMessage          `json:"lsp"`
		NavSync *NavSyncConfig           `json:"navSync"`
		Rules   map[string]rawRuleConfig `json:"rules"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}

	if raw.Encoding != "" {
		cfg.Encoding = raw.Encoding
	}
	if raw.LineEnding != "" {
		cfg.LineEnding = raw.LineEnding
	}
	if raw.Language != "" {
		norm, ok := NormalizeLanguage(raw.Language)
		if !ok {
			return nil, fmt.Errorf("language must be %q or %q, got %q", LanguageRUS, LanguageENU, raw.Language)
		}
		cfg.Language = norm
	}
	if raw.SymbolsDir != "" {
		cfg.SymbolsDir = raw.SymbolsDir
	}
	if raw.MaxLineLength != nil {
		if *raw.MaxLineLength < 0 {
			return nil, fmt.Errorf("maxLineLength must be >= 0, got %d", *raw.MaxLineLength)
		}
		cfg.MaxLineLength = *raw.MaxLineLength
	}
	if raw.Comments != nil {
		if raw.Comments.CodeMarkerPattern != "" {
			if _, err := regexp.Compile(raw.Comments.CodeMarkerPattern); err != nil {
				return nil, fmt.Errorf("comments.codeMarkerPattern: invalid regexp: %w", err)
			}
			cfg.Comments.CodeMarkerPattern = raw.Comments.CodeMarkerPattern
		}
		if !raw.Comments.UsesDefaultCommentedCodeClassifier() {
			if _, err := regexp.Compile(raw.Comments.CommentedCodePattern); err != nil {
				return nil, fmt.Errorf("comments.commentedCodePattern: invalid regexp: %w", err)
			}
			cfg.Comments.CommentedCodePattern = raw.Comments.CommentedCodePattern
		}
		cfg.Comments.KeepCommentPrefix = raw.Comments.KeepCommentPrefix
		if cfg.Comments.KeepCommentPrefix == "" {
			cfg.Comments.KeepCommentPrefix = DefaultKeepCommentPrefix
		}
	}
	if raw.TextConst != nil {
		if len(raw.TextConst.Languages) > 0 {
			cfg.TextConst.Languages = raw.TextConst.Languages
		}
		if raw.TextConst.SkipTestCodeunits != nil {
			cfg.TextConst.SkipTestCodeunits = raw.TextConst.SkipTestCodeunits
		}
		if raw.TextConst.ExcludeFunctions != nil {
			cfg.TextConst.ExcludeFunctions = raw.TextConst.ExcludeFunctions
		}
		if raw.TextConst.ExcludePatterns != nil {
			for _, p := range raw.TextConst.ExcludePatterns {
				if _, err := regexp.Compile(p); err != nil {
					return nil, fmt.Errorf("textConst.excludePatterns: invalid regexp %q: %w", p, err)
				}
			}
			cfg.TextConst.ExcludePatterns = raw.TextConst.ExcludePatterns
		}
	}
	if raw.FileNaming != nil {
		if raw.FileNaming.Template != "" {
			cfg.FileNaming.Template = raw.FileNaming.Template
		}
		for k, v := range raw.FileNaming.TypePrefixes {
			cfg.FileNaming.TypePrefixes[canonicalObjectType(k)] = v
		}
	}
	if raw.Diff != nil && raw.Diff.MaxOldFunctionLines != nil {
		if *raw.Diff.MaxOldFunctionLines < 0 {
			return nil, fmt.Errorf("diff.maxOldFunctionLines must be >= 0, got %d", *raw.Diff.MaxOldFunctionLines)
		}
		cfg.Diff.MaxOldFunctionLines = *raw.Diff.MaxOldFunctionLines
	}
	if raw.Uniqueness != nil {
		if raw.Uniqueness.PrioritySource != "" {
			cfg.Uniqueness.PrioritySource = raw.Uniqueness.PrioritySource
		}
		for k, v := range raw.Uniqueness.ObjectIDRanges {
			lo, hi := parseIDRange(v)
			if lo == 0 && hi == 0 {
				return nil, fmt.Errorf("uniqueness.objectIDRanges: invalid range %q for %q (expected \"min-max\")", v, k)
			}
			cfg.Uniqueness.ObjectIDRanges[k] = v
		}
		if raw.Uniqueness.OnConflict != "" {
			switch strings.ToLower(raw.Uniqueness.OnConflict) {
			case "error", "renumber", "auto", "auto-renumber":
				cfg.Uniqueness.OnConflict = strings.ToLower(raw.Uniqueness.OnConflict)
			default:
				return nil, fmt.Errorf("uniqueness.onConflict must be \"error\" or \"renumber\", got %q", raw.Uniqueness.OnConflict)
			}
		}
	}
	if raw.Review != nil {
		if raw.Review.DefaultPlacement != "" {
			p, ok := normalizePlacement(raw.Review.DefaultPlacement)
			if !ok {
				return nil, fmt.Errorf("review.defaultPlacement must be \"inline\", \"summary\", or \"ignore\", got %q", raw.Review.DefaultPlacement)
			}
			cfg.Review.DefaultPlacement = p
		}
		if raw.Review.MaxInlineComments != nil {
			if *raw.Review.MaxInlineComments < 0 {
				return nil, fmt.Errorf("review.maxInlineComments must be >= 0, got %d", *raw.Review.MaxInlineComments)
			}
			cfg.Review.MaxInlineComments = *raw.Review.MaxInlineComments
		}
		if raw.Review.ResolvedPolicy != "" {
			switch strings.ToLower(strings.TrimSpace(raw.Review.ResolvedPolicy)) {
			case ResolvedPolicyAutoResolve, ResolvedPolicyDeleteEmpty, ResolvedPolicyKeep:
				cfg.Review.ResolvedPolicy = strings.ToLower(strings.TrimSpace(raw.Review.ResolvedPolicy))
			default:
				return nil, fmt.Errorf("review.resolvedPolicy must be %q, %q, or %q, got %q",
					ResolvedPolicyAutoResolve, ResolvedPolicyDeleteEmpty, ResolvedPolicyKeep, raw.Review.ResolvedPolicy)
			}
		}
		if raw.Review.PostSummaryWhenClean != nil {
			cfg.Review.PostSummaryWhenClean = boolPtr(*raw.Review.PostSummaryWhenClean)
		}
		if raw.Review.FailOn != "" {
			switch strings.ToLower(strings.TrimSpace(raw.Review.FailOn)) {
			case FailOnError, FailOnInline, FailOnAny, FailOnNever:
				cfg.Review.FailOn = strings.ToLower(strings.TrimSpace(raw.Review.FailOn))
			default:
				return nil, fmt.Errorf("review.failOn must be %q, %q, %q, or %q, got %q",
					FailOnError, FailOnInline, FailOnAny, FailOnNever, raw.Review.FailOn)
			}
		}
		if raw.Review.WarnExitCode != nil {
			if !ValidWarnExitCode(*raw.Review.WarnExitCode) {
				return nil, fmt.Errorf("review.warnExitCode must be 0 or between 3 and 125, got %d", *raw.Review.WarnExitCode)
			}
			cfg.Review.WarnExitCode = *raw.Review.WarnExitCode
		}
	}
	if trimmed := strings.TrimSpace(string(raw.GitLab)); trimmed != "" && trimmed != "null" {
		gitlabCfg, err := MergeGitLab(cfg.GitLab, raw.GitLab)
		if err != nil {
			return nil, err
		}
		cfg.GitLab = gitlabCfg
	}
	if trimmed := strings.TrimSpace(string(raw.Jira)); trimmed != "" && trimmed != "null" {
		jiraCfg, err := MergeJira(cfg.Jira, raw.Jira)
		if err != nil {
			return nil, err
		}
		cfg.Jira = jiraCfg
	}
	if trimmed := strings.TrimSpace(string(raw.LSP)); trimmed != "" && trimmed != "null" {
		lspCfg, err := MergeLSP(cfg.LSP, raw.LSP)
		if err != nil {
			return nil, err
		}
		cfg.LSP = lspCfg
	}
	if raw.NavSync != nil {
		navSyncCfg, err := raw.NavSync.normalized()
		if err != nil {
			return nil, err
		}
		cfg.NavSync = navSyncCfg
	}
	for code, rc := range raw.Rules {
		upper := strings.ToUpper(strings.TrimSpace(code))
		existing := cfg.Rules[upper]
		if upper == RuleCalcDateFormula {
			existing.SourceLocale = strings.ToUpper(strings.TrimSpace(rc.SourceLocale))
			existing.VerifiedFormulas = rc.VerifiedFormulas
		}
		if rc.AutoFix != nil {
			existing.AutoFix = boolPtr(*rc.AutoFix)
		}
		if rc.Enabled != nil {
			existing.Enabled = boolPtr(*rc.Enabled)
		}
		if rc.Suffix != "" {
			existing.Suffix = rc.Suffix
		}
		if rc.RenameSuffix != "" {
			existing.RenameSuffix = rc.RenameSuffix
		}
		if rc.IndentSize > 0 {
			existing.IndentSize = rc.IndentSize
		}
		if rc.Placement != "" {
			p, ok := normalizePlacement(rc.Placement)
			if !ok {
				return nil, fmt.Errorf("rules.%s.placement must be \"inline\", \"summary\", or \"ignore\", got %q", upper, rc.Placement)
			}
			existing.Placement = p
		}
		if rc.Severity != "" {
			s, ok := normalizeSeverity(rc.Severity)
			if !ok {
				return nil, fmt.Errorf("rules.%s.severity must be \"error\", \"warning\", or \"info\", got %q", upper, rc.Severity)
			}
			existing.Severity = s
		}
		if rc.ExcludePattern != nil {
			if *rc.ExcludePattern != "" {
				if _, err := regexp.Compile(*rc.ExcludePattern); err != nil {
					return nil, fmt.Errorf("rules.%s.excludePattern: invalid regexp: %w", upper, err)
				}
			}
			existing.ExcludePattern = *rc.ExcludePattern
		}
		cfg.Rules[upper] = existing
	}

	return cfg, nil
}

// ValidWarnExitCode reports whether code is 0 (disabled) or a safe custom exit
// code (3..125) that does not collide with 0 (clean), 1 (fail), 2 (CLI/API
// error), or POSIX signal codes (126+).
func ValidWarnExitCode(code int) bool {
	return code == 0 || (code >= 3 && code <= 125)
}

func normalizePlacement(v string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case PlacementInline, PlacementSummary, PlacementIgnore:
		return strings.ToLower(strings.TrimSpace(v)), true
	default:
		return "", false
	}
}

func normalizeSeverity(v string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "error", "warning", "info":
		return strings.ToLower(strings.TrimSpace(v)), true
	default:
		return "", false
	}
}

// RuleSeverity returns the configured severity override ("error", "warning",
// or "info") for a rule code, or fallback when no override is configured.
func (c *Config) RuleSeverity(code, fallback string) string {
	if c != nil {
		if rc, ok := c.Rules[strings.ToUpper(strings.TrimSpace(code))]; ok && rc.Severity != "" {
			return rc.Severity
		}
	}
	return fallback
}

// RulePlacement returns the configured review placement ("inline", "summary",
// or "ignore") for a rule code, falling back to Review.DefaultPlacement.
func (c *Config) RulePlacement(code string) string {
	upper := strings.ToUpper(strings.TrimSpace(code))
	if c == nil {
		return DefaultRulePlacement(upper)
	}
	if rc, ok := c.Rules[upper]; ok && rc.Placement != "" {
		return rc.Placement
	}
	if c.Review.DefaultPlacement != "" {
		return c.Review.DefaultPlacement
	}
	return DefaultRulePlacement(upper)
}

// IsRuleEnabled reports whether a rule code is enabled.
func (c *Config) IsRuleEnabled(code string) bool {
	if c == nil {
		return true
	}
	rc, ok := c.Rules[strings.ToUpper(code)]
	if !ok || rc.Enabled == nil {
		return true
	}
	return *rc.Enabled
}

// AutoFixEnabled selects edits vs diagnostics for the configurable fixes.
// CAL014, CAL015, CAL025, CAL051 and CAL052 remain read-only by default unless explicitly opted in.
func (c *Config) AutoFixEnabled(code string) bool {
	if !c.IsRuleEnabled(code) {
		return false
	}
	code = strings.ToUpper(code)
	switch code {
	case RuleCalcDateFormula:
		if c == nil {
			return false
		}
		rc := c.Rules[code]
		return rc.AutoFix != nil && *rc.AutoFix && strings.EqualFold(rc.SourceLocale, "ENU") && len(rc.VerifiedFormulas) > 0
	case RuleTempPrefix, RuleTextConstSuffix, RuleLocalVarOrder, RuleRunTrigger, RuleStrSubstNo, RuleObjectID, RuleFieldCaption, RuleRecordAccess:
	default:
		return false
	}
	if c != nil {
		if v := c.Rules[code].AutoFix; v != nil {
			return *v
		}
	}
	return code != RuleTextConstSuffix && code != RuleRecordAccess && code != RuleLocalVarOrder && code != RuleFieldCaption
}

// SetRuleEnabled toggles a rule in-memory.
func (c *Config) SetRuleEnabled(code string, enabled bool) {
	upper := strings.ToUpper(code)
	rc := c.Rules[upper]
	rc.Enabled = boolPtr(enabled)
	c.Rules[upper] = rc
}

// normalizeRuleCodes uppercases and trims rule codes, dropping empty entries.
func normalizeRuleCodes(codes []string) []string {
	var out []string
	for _, code := range codes {
		if trimmed := strings.TrimSpace(code); trimmed != "" {
			out = append(out, strings.ToUpper(trimmed))
		}
	}
	return out
}

// ApplyRuleFilter restricts the set of active rules from CLI --only / --skip
// flag values. Codes are normalized (uppercased, whitespace-trimmed); empty
// entries are ignored and unknown codes are rejected. The config is only
// mutated after the whole validation succeeds, so a rejected call never leaves
// a partially applied filter behind.
//
// only uses whitelist semantics: every built-in rule (and every other key
// already present in c.Rules) is disabled unless it is listed; listed rules
// are enabled even when they were disabled before. All other RuleConfig fields
// (Suffix, IndentSize, Placement, Severity, ExcludePattern, RenameSuffix) of
// touched rules are preserved.
//
// skip uses blacklist semantics: only the listed rules are disabled, every
// other rule keeps its previous enabled state and fields.
//
// only and skip are mutually exclusive. When both lists are empty the call is
// a no-op.
func (c *Config) ApplyRuleFilter(only, skip []string) error {
	if c == nil {
		return fmt.Errorf("config is nil")
	}
	normOnly := normalizeRuleCodes(only)
	normSkip := normalizeRuleCodes(skip)
	for _, code := range normOnly {
		if !IsKnownRuleCode(code) {
			return fmt.Errorf("unknown rule code %q", code)
		}
	}
	for _, code := range normSkip {
		if !IsKnownRuleCode(code) {
			return fmt.Errorf("unknown rule code %q", code)
		}
	}
	if len(normOnly) > 0 && len(normSkip) > 0 {
		return fmt.Errorf("--only and --skip cannot be used together")
	}
	if len(normOnly) == 0 && len(normSkip) == 0 {
		return nil
	}
	if c.Rules == nil {
		c.Rules = make(map[string]RuleConfig, len(AllRuleCodes))
	}
	if len(normOnly) > 0 {
		keep := make(map[string]bool, len(normOnly))
		for _, code := range normOnly {
			keep[code] = true
		}
		known := make(map[string]bool, len(AllRuleCodes))
		for _, code := range AllRuleCodes {
			known[code] = true
			rc := c.Rules[code]
			rc.Enabled = boolPtr(keep[code])
			c.Rules[code] = rc
		}
		// Extra non-builtin keys can never be in keep (they fail validation
		// above), so the whitelist disables them too.
		for code := range c.Rules {
			if known[code] {
				continue
			}
			rc := c.Rules[code]
			rc.Enabled = boolPtr(false)
			c.Rules[code] = rc
		}
		return nil
	}
	for _, code := range normSkip {
		rc := c.Rules[code]
		rc.Enabled = boolPtr(false)
		c.Rules[code] = rc
	}
	return nil
}

// normalizeMatchPath converts an object file path into the form used for
// per-file rule exclusions: '/' separators, cleaned via stdlib path.Clean
// (OS-independent, unlike filepath.Clean) and without a leading "./".
// It returns "" for empty or current-directory paths.
func normalizeMatchPath(p string) string {
	if p == "" {
		return ""
	}
	p = path.Clean(strings.ReplaceAll(p, "\\", "/"))
	if p == "." {
		return ""
	}
	return p
}

// RuleExcludePattern returns the configured path-exclusion regexp of a rule
// ("" when unset, disabled or for an unknown rule code).
func (c *Config) RuleExcludePattern(code string) string {
	if c == nil {
		return ""
	}
	return c.Rules[strings.ToUpper(strings.TrimSpace(code))].ExcludePattern
}

// IsRuleExcluded reports whether a rule's excludePattern matches filePath.
// It returns false for a nil config, an empty path or pattern, and for an
// invalid pattern (patterns are validated by Parse).
func (c *Config) IsRuleExcluded(code, filePath string) bool {
	if c == nil || filePath == "" {
		return false
	}
	pattern := c.RuleExcludePattern(code)
	if pattern == "" {
		return false
	}
	re, err := compileRegexpCached(pattern)
	if err != nil {
		return false
	}
	return re.MatchString(normalizeMatchPath(filePath))
}

// IsRuleEnabledForFile combines the global rule toggle with the per-file path
// exclusion: a rule is active for a file only when enabled and not excluded.
func (c *Config) IsRuleEnabledForFile(code, filePath string) bool {
	return c.IsRuleEnabled(code) && !c.IsRuleExcluded(code, filePath)
}

// ForFile returns a per-file view of the config in which every enabled rule
// whose excludePattern matches filePath is disabled. The receiver is never
// mutated (a Config is shared across parallel per-file goroutines): a shallow
// copy with a cloned Rules map is returned. When no rule matches, c itself is
// returned unchanged (zero allocations, the common case).
func (c *Config) ForFile(filePath string) *Config {
	if c == nil || filePath == "" {
		return c
	}
	normalized := normalizeMatchPath(filePath)
	if normalized == "" {
		return c
	}
	var excluded []string
	for code, rc := range c.Rules {
		if rc.ExcludePattern == "" || !c.IsRuleEnabled(code) {
			continue
		}
		re, err := compileRegexpCached(rc.ExcludePattern)
		if err != nil {
			continue
		}
		if re.MatchString(normalized) {
			excluded = append(excluded, code)
		}
	}
	if len(excluded) == 0 {
		return c
	}
	rules := make(map[string]RuleConfig, len(c.Rules))
	for code, rc := range c.Rules {
		rules[code] = rc
	}
	for _, code := range excluded {
		rc := rules[code]
		rc.Enabled = boolPtr(false)
		rules[code] = rc
	}
	out := *c
	out.Rules = rules
	return &out
}

func (c *Config) LocalVarSuffix() string {
	if rc, ok := c.Rules[RuleLocalVarSuffix]; ok && rc.Suffix != "" {
		return rc.Suffix
	}
	return "L"
}

func (c *Config) ParamSuffix() string {
	if rc, ok := c.Rules[RuleParamSuffix]; ok && rc.Suffix != "" {
		return rc.Suffix
	}
	return "P"
}

// DuplicateRenameSuffix returns the CAL041 rename suffix (default "" = conflicting
// duplicates are only reported as errors, never renamed automatically).
// CAL041 is enabled by default but is a no-op outside diff mode: without a base
// version there is no "incoming vs untouched baseline" distinction to key on.
func (c *Config) DuplicateRenameSuffix() string {
	if c == nil {
		return ""
	}
	if rc, ok := c.Rules[RuleDuplicateName]; ok {
		return rc.RenameSuffix
	}
	return ""
}

func (c *Config) IndentSize() int {
	if rc, ok := c.Rules[RuleIndentation]; ok && rc.IndentSize > 0 {
		return rc.IndentSize
	}
	return 2
}

// MaxLineLengthValue returns the configured line length limit (default 132; 0 disables line wrapping).
func (c *Config) MaxLineLengthValue() int {
	if c == nil {
		return DefaultMaxLineLength
	}
	return c.MaxLineLength
}

// LanguageValue returns the configured output language ("rus" or "enu"),
// falling back to DefaultLanguage for unset, invalid or nil configs.
func (c *Config) LanguageValue() string {
	if c == nil || c.Language == "" {
		return DefaultLanguage
	}
	if norm, ok := NormalizeLanguage(c.Language); ok {
		return norm
	}
	return DefaultLanguage
}

// PrefixForType returns the configured filename prefix for a NAV object type (case-insensitive).
func (f FileNamingConfig) PrefixForType(objectType string) (string, bool) {
	for k, v := range f.TypePrefixes {
		if strings.EqualFold(k, objectType) {
			return v, true
		}
	}
	return "", false
}

// TypeForPrefix resolves a filename prefix back to canonical NAV object type.
func (f FileNamingConfig) TypeForPrefix(prefix string) (string, bool) {
	for k, v := range f.TypePrefixes {
		if strings.EqualFold(v, prefix) {
			return k, true
		}
	}
	return "", false
}

var sourceSuffix = regexp.MustCompile(`^\.[\pL\pN][\pL\pN_-]*$`)

// Extension returns the final source suffix, including its leading dot.
func (f FileNamingConfig) Extension() string {
	ext := filepath.Ext(f.Template)
	if !sourceSuffix.MatchString(ext) {
		return filepath.Ext(defaultFileTemplate)
	}
	return strings.ToLower(ext)
}

// IsObjectFile filters candidates by extension. The object header identifies
// the object even if its filename does not match the rest of the template.
func (f FileNamingConfig) IsObjectFile(filename string) bool {
	return !strings.EqualFold(filepath.Base(filename), ".prereviewcal.json") &&
		strings.EqualFold(filepath.Ext(filename), f.Extension())
}

// EffectiveTemplate keeps discovery, export and editor associations in sync.
func (f FileNamingConfig) EffectiveTemplate() string {
	tmpl := f.Template
	if !sourceSuffix.MatchString(filepath.Ext(tmpl)) {
		return defaultFileTemplate
	}
	if !strings.Contains(tmpl, "{id}") || (!strings.Contains(tmpl, "{prefix}") && !strings.Contains(tmpl, "{type}")) {
		return strings.TrimSuffix(defaultFileTemplate, filepath.Ext(defaultFileTemplate)) + f.Extension()
	}
	return tmpl
}

// FormatFilename builds the expected filename for a NAV object according to FileNamingConfig.
func (f FileNamingConfig) FormatFilename(objectType string, id int, name string) string {
	tmpl := f.EffectiveTemplate()
	prefix, ok := f.PrefixForType(objectType)
	if !ok && len(objectType) > 0 {
		prefix = strings.ToLower(objectType[:1])
	}
	r := strings.NewReplacer(
		"{prefix}", prefix,
		"{type}", objectType,
		"{id}", strconv.Itoa(id),
		"{name}", sanitizeFilenamePart(name),
	)
	return r.Replace(tmpl)
}

// ParseFilename matches the complete template, including its literal suffix.
func (f FileNamingConfig) ParseFilename(filename string) (objectType string, id int, name string, ok bool) {
	base := filepath.Base(filename)
	if !f.IsObjectFile(base) {
		return "", 0, "", false
	}
	re, err := f.buildTemplateRegex(f.EffectiveTemplate())
	if err != nil {
		return "", 0, "", false
	}
	m := re.FindStringSubmatch(base)
	if m == nil {
		return "", 0, "", false
	}

	var prefix, typ, idStr string
	for i, groupName := range re.SubexpNames() {
		switch groupName {
		case "prefix":
			prefix = m[i]
		case "type":
			typ = m[i]
		case "id":
			idStr = m[i]
		case "name":
			name = m[i]
		}
	}

	if typ != "" {
		objectType = canonicalObjectType(typ)
	} else if prefix != "" {
		resolved, found := f.TypeForPrefix(prefix)
		if !found {
			return "", 0, "", false
		}
		objectType = resolved
	} else {
		return "", 0, "", false
	}

	parsedID, err := strconv.Atoi(idStr)
	if err != nil {
		return "", 0, "", false
	}
	return objectType, parsedID, name, true
}

func (f FileNamingConfig) buildTemplateRegex(tmpl string) (*regexp.Regexp, error) {
	var prefixes []string
	for _, p := range f.TypePrefixes {
		if p != "" {
			prefixes = append(prefixes, regexp.QuoteMeta(p))
		}
	}
	sort.Strings(prefixes)
	prefixPattern := `[A-Za-z]+`
	if len(prefixes) > 0 {
		prefixPattern = `(?:` + strings.Join(prefixes, `|`) + `)`
	}

	// Tokenize template by placeholders.
	placeholders := map[string]string{
		"{prefix}": `(?P<prefix>` + prefixPattern + `)`,
		"{type}":   `(?P<type>Table|Page|Report|Codeunit|XMLport|Query|MenuSuite|Form|Dataport)`,
		"{id}":     `(?P<id>[0-9]+)`,
		"{name}":   `(?P<name>.+?)`,
	}

	var b strings.Builder
	b.WriteString(`(?i)^`)
	for i := 0; i < len(tmpl); {
		matched := false
		for ph, pat := range placeholders {
			if strings.HasPrefix(tmpl[i:], ph) {
				b.WriteString(pat)
				i += len(ph)
				matched = true
				break
			}
		}
		if !matched {
			b.WriteString(regexp.QuoteMeta(tmpl[i : i+1]))
			i++
		}
	}
	b.WriteString(`$`)
	return compileRegexpCached(b.String())
}

func sanitizeFilenamePart(name string) string {
	replacer := strings.NewReplacer(
		"/", "_",
		"\\", "_",
		":", "_",
		"*", "_",
		"?", "_",
		"\"", "_",
		"<", "_",
		">", "_",
		"|", "_",
	)
	return replacer.Replace(name)
}

func canonicalObjectType(s string) string {
	switch strings.ToLower(s) {
	case "table":
		return "Table"
	case "page":
		return "Page"
	case "report":
		return "Report"
	case "codeunit":
		return "Codeunit"
	case "xmlport":
		return "XMLport"
	case "query":
		return "Query"
	case "menusuite":
		return "MenuSuite"
	case "form":
		return "Form"
	case "dataport":
		return "Dataport"
	default:
		return s
	}
}
