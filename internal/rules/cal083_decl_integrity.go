package rules

import (
	"strconv"
	"strings"
	"unicode/utf8"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
)

// CAL083 (decl-integrity) checks declaration integrity over the whole object,
// independent of diff mode (LSP Tier-1 and CLI):
//
//   - duplicate variable, parameter and return-value names within one scope
//     (global VAR, each procedure, each trigger), case-insensitively;
//   - duplicate non-EVENT procedure names in CODE;
//   - duplicate numeric @IDs in the same scopes (IDs are unique per scope, so
//     a parameter and a local variable may not share @1002, and parameter IDs
//     are checked together with local IDs);
//   - duplicate FIELDS IDs and names, and Code/Text field lengths outside 1..250;
//   - NAV 2017 name limits: 30 characters for objects and fields, 128 for
//     variables, parameters and procedures.
//
// Name duplicates of variables, parameters and procedures are left to CAL041
// while it is enabled in diff mode, which already reports them for changed
// code. ID and length checks always run here.
//
// Diagnostics are reported only for lines in the diff scope when a diff is
// present. Local scopes of units untouched by the diff are skipped.

const (
	cal083MaxObjectNameLen = 30
	cal083MaxFieldNameLen  = 30
	cal083MaxIdentNameLen  = 128
	cal083MaxFieldTextLen  = 250
)

// cal083Site is one named declaration (variable, parameter, return value or
// procedure) with its resolved file position.
type cal083Site struct {
	name     string
	lower    string
	id       int
	line     int
	start    int
	end      int
	kind     string // length diagnostic subject: "parameter", "variable" or "procedure"
	isReturn bool   // return value: takes part in name checks but not in ID checks
}

// cal083Field is one FIELDS entry header located in the raw section text.
type cal083Field struct {
	id    int
	name  string
	line  int
	start int
	end   int
}

type cal083Checker struct {
	obj          *objectfile.ObjectFile
	fscope       *diffscope.FileScope
	skipDupNames bool
	diags        []Diagnostic
}

func runDeclIntegrityCheck(obj *objectfile.ObjectFile, cfg *config.Config, fscope *diffscope.FileScope) []Diagnostic {
	if obj == nil {
		return nil
	}
	c := &cal083Checker{
		obj:          obj,
		fscope:       fscope,
		skipDupNames: fscope.HasDiff() && cfg != nil && cfg.IsRuleEnabled(config.RuleDuplicateName),
	}
	c.checkObjectName()
	c.checkCode()
	c.checkTriggers()
	c.checkFields()
	return c.diags
}

func (c *cal083Checker) add(line, start, end int, key string, args ...any) {
	if c.fscope.HasDiff() && !c.fscope.LineChanged(line) {
		return
	}
	c.diags = append(c.diags, newDiag(config.RuleDeclIntegrity, SeverityError, line, false, key, args...).withSpan(start, end))
}

func (c *cal083Checker) checkObjectName() {
	name := c.obj.ObjectName
	n := utf8.RuneCountInString(name)
	if n <= cal083MaxObjectNameLen {
		return
	}
	start, end := c.objectNameSpan()
	line := c.obj.LineOfOffset(c.obj.ObjectIDStart)
	c.add(line, start, end, i18n.MsgCAL083NameTooLong, "object", name, cal083MaxObjectNameLen, n)
}

// objectNameSpan locates the object name on the OBJECT header line, after the
// object ID digits.
func (c *cal083Checker) objectNameSpan() (int, int) {
	raw := c.obj.Raw
	from := c.obj.ObjectIDEnd
	if c.obj.ObjectName == "" || from <= 0 || from > len(raw) {
		return -1, -1
	}
	lineEnd := len(raw)
	if i := strings.IndexByte(raw[from:], '\n'); i >= 0 {
		lineEnd = from + i
	}
	idx := strings.Index(raw[from:lineEnd], c.obj.ObjectName)
	if idx < 0 {
		return -1, -1
	}
	start := from + idx
	return start, start + len(c.obj.ObjectName)
}

func (c *cal083Checker) checkCode() {
	cs := c.obj.CodeSection()
	if cs == nil {
		return
	}
	codeBase := c.obj.Code.StartOffset

	if cs.GlobalVars != nil {
		sites := c.varSites(cs.GlobalVars.Decls, codeBase, "variable", false)
		c.checkDupNames(sites, i18n.MsgCAL083DupVarName)
		c.checkDupIDs(sites)
		c.checkLengths(sites)
	}

	var procSites []cal083Site
	for _, p := range cs.Procedures {
		if p == nil {
			continue
		}
		if !p.IsEvent {
			procSites = append(procSites, cal083Site{
				name:  p.Name,
				lower: strings.ToLower(p.Name),
				id:    cal083ParseID(p.ID),
				line:  c.obj.LineOfOffset(codeBase + p.NameStart),
				start: codeBase + p.NameStart,
				end:   codeBase + p.NameEnd,
				kind:  "procedure",
			})
		}
		if c.fscope.ProcScope(p).Mode == diffscope.ModeSkip {
			continue
		}
		sites := c.procLocalSites(p, codeBase)
		c.checkDupNames(sites, i18n.MsgCAL083DupVarName)
		c.checkDupIDs(sites)
		c.checkLengths(sites)
	}
	c.checkDupNames(procSites, i18n.MsgCAL083DupProcName)
	c.checkDupIDs(procSites)
	c.checkLengths(procSites)
}

func (c *cal083Checker) checkTriggers() {
	for _, tr := range c.obj.Triggers {
		if c.fscope.TriggerScope(tr).Mode == diffscope.ModeSkip {
			continue
		}
		td := c.obj.ParseTrigger(tr)
		if td == nil || td.LocalVars == nil {
			continue
		}
		sites := c.varSites(td.LocalVars.Decls, tr.StartOffset, "variable", false)
		c.checkDupNames(sites, i18n.MsgCAL083DupVarName)
		c.checkDupIDs(sites)
		c.checkLengths(sites)
	}
}

// procLocalSites lists the parameters, return value and local variables of p in
// declaration order. The return value is kept apart from the ID space.
func (c *cal083Checker) procLocalSites(p *cal.ProcDecl, base int) []cal083Site {
	sites := c.varSites(p.Params, base, "parameter", false)
	if p.ReturnVar != nil {
		sites = append(sites, c.varSites([]*cal.VarDecl{p.ReturnVar}, base, "variable", true)...)
	}
	if p.LocalVars != nil {
		sites = append(sites, c.varSites(p.LocalVars.Decls, base, "variable", false)...)
	}
	return sites
}

func (c *cal083Checker) varSites(decls []*cal.VarDecl, base int, kind string, isReturn bool) []cal083Site {
	sites := make([]cal083Site, 0, len(decls))
	for _, vd := range decls {
		if vd == nil {
			continue
		}
		sites = append(sites, cal083Site{
			name:     vd.Name,
			lower:    strings.ToLower(vd.Name),
			id:       cal083ParseID(vd.ID),
			line:     c.obj.LineOfOffset(base + vd.NameStart),
			start:    base + vd.NameStart,
			end:      base + vd.NameEnd,
			kind:     kind,
			isReturn: isReturn,
		})
	}
	return sites
}

// checkDupNames reports every name that repeats an earlier one in sites. It is
// suppressed while CAL041 handles duplicate names in diff mode.
func (c *cal083Checker) checkDupNames(sites []cal083Site, key string) {
	if c.skipDupNames {
		return
	}
	first := make(map[string]cal083Site, len(sites))
	for _, s := range sites {
		if s.name == "" {
			continue
		}
		f, ok := first[s.lower]
		if !ok {
			first[s.lower] = s
			continue
		}
		c.add(s.line, s.start, s.end, key, s.name, f.line)
	}
}

// checkDupIDs reports numeric @IDs (> 0) that repeat within one ID space.
func (c *cal083Checker) checkDupIDs(sites []cal083Site) {
	first := make(map[int]cal083Site, len(sites))
	for _, s := range sites {
		if s.isReturn || s.id <= 0 || s.name == "" {
			continue
		}
		f, ok := first[s.id]
		if !ok {
			first[s.id] = s
			continue
		}
		c.add(s.line, s.start, s.end, i18n.MsgCAL083DupDeclID, s.id, s.name, f.name, f.line)
	}
}

func (c *cal083Checker) checkLengths(sites []cal083Site) {
	for _, s := range sites {
		if s.name == "" {
			continue
		}
		if n := utf8.RuneCountInString(s.name); n > cal083MaxIdentNameLen {
			c.add(s.line, s.start, s.end, i18n.MsgCAL083NameTooLong, s.kind, s.name, cal083MaxIdentNameLen, n)
		}
	}
}

func (c *cal083Checker) checkFields() {
	if !strings.EqualFold(c.obj.ObjectType, "Table") || len(c.obj.TableFields) == 0 {
		return
	}
	sec, ok := c.fieldsSection()
	if !ok {
		return
	}
	headers := c.scanFieldHeaders(sec)
	sectionLine := c.obj.LineOfOffset(sec.StartOffset)

	cursor := 0
	firstID := make(map[int]cal083Field)
	firstName := make(map[string]cal083Field)
	for _, f := range c.obj.TableFields {
		name := cal083Unquote(f.Name)
		if name == "" {
			continue
		}
		pos := cal083Field{id: f.ID, name: name, line: sectionLine, start: -1, end: -1}
		if h, found := findFieldHeader(headers, &cursor, f.ID, name); found {
			pos = h
		}

		if prev, ok := firstID[f.ID]; ok {
			c.add(pos.line, pos.start, pos.end, i18n.MsgCAL083DupFieldID, f.ID, prev.line)
		} else {
			firstID[f.ID] = pos
		}

		lower := strings.ToLower(name)
		if prev, ok := firstName[lower]; ok {
			c.add(pos.line, pos.start, pos.end, i18n.MsgCAL083DupFieldName, name, prev.line)
		} else {
			firstName[lower] = pos
		}

		if n := utf8.RuneCountInString(name); n > cal083MaxFieldNameLen {
			c.add(pos.line, pos.start, pos.end, i18n.MsgCAL083NameTooLong, "field", name, cal083MaxFieldNameLen, n)
		}

		if (f.BaseType == "Code" || f.BaseType == "Text") && (f.Length <= 0 || f.Length > cal083MaxFieldTextLen) {
			c.add(pos.line, pos.start, pos.end, i18n.MsgCAL083FieldLenInvalid, name, f.BaseType, f.Length)
		}
	}
}

func (c *cal083Checker) fieldsSection() (objectfile.Section, bool) {
	for _, sec := range c.obj.Sections {
		if strings.EqualFold(sec.Name, "FIELDS") {
			return sec, true
		}
	}
	return objectfile.Section{}, false
}

// scanFieldHeaders collects the "{ ID ; Enabled ; Name ; Type ..." entry headers
// of the FIELDS section in source order, with the position of each name.
func (c *cal083Checker) scanFieldHeaders(sec objectfile.Section) []cal083Field {
	if sec.BodyStart < 0 || sec.BodyEnd > len(c.obj.Raw) || sec.BodyStart > sec.BodyEnd {
		return nil
	}
	body := c.obj.Raw[sec.BodyStart:sec.BodyEnd]
	var out []cal083Field
	for off := 0; off < len(body); {
		lineEnd := len(body)
		if i := strings.IndexByte(body[off:], '\n'); i >= 0 {
			lineEnd = off + i
		}
		if id, from, to, ok := parseFieldHeaderLine(body[off:lineEnd]); ok {
			start := sec.BodyStart + off + from
			end := sec.BodyStart + off + to
			out = append(out, cal083Field{
				id:    id,
				name:  cal083Unquote(body[off+from : off+to]),
				line:  c.obj.LineOfOffset(start),
				start: start,
				end:   end,
			})
		}
		off = lineEnd + 1
	}
	return out
}

// findFieldHeader returns the first header at or after *cursor that matches the
// field ID and name, and advances the cursor past it.
func findFieldHeader(headers []cal083Field, cursor *int, id int, name string) (cal083Field, bool) {
	for j := *cursor; j < len(headers); j++ {
		h := headers[j]
		if h.id == id && strings.EqualFold(h.name, name) {
			*cursor = j + 1
			return h, true
		}
	}
	return cal083Field{}, false
}

// parseFieldHeaderLine recognises a FIELDS entry header line and returns the
// field ID and the byte range [from, to) of its trimmed name within line.
func parseFieldHeaderLine(line string) (id, from, to int, ok bool) {
	i := cal083SkipSpaces(line, 0)
	if i >= len(line) || line[i] != '{' {
		return 0, 0, 0, false
	}
	i = cal083SkipSpaces(line, i+1)
	j := i
	for j < len(line) && line[j] >= '0' && line[j] <= '9' {
		j++
	}
	if j == i {
		return 0, 0, 0, false
	}
	id, err := strconv.Atoi(line[i:j])
	if err != nil {
		return 0, 0, 0, false
	}
	semis := cal083Semicolons(line[j:], 3)
	if len(semis) < 3 {
		return 0, 0, 0, false
	}
	nameFrom := cal083SkipSpaces(line, j+semis[1]+1)
	nameTo := j + semis[2]
	for nameTo > nameFrom && (line[nameTo-1] == ' ' || line[nameTo-1] == '\t' || line[nameTo-1] == '\r') {
		nameTo--
	}
	if nameTo <= nameFrom {
		return 0, 0, 0, false
	}
	return id, nameFrom, nameTo, true
}

// cal083Semicolons returns the offsets of the first n ';' separators in s that
// are outside double-quoted identifiers.
func cal083Semicolons(s string, n int) []int {
	var out []int
	inQuote := false
	for i := 0; i < len(s) && len(out) < n; i++ {
		switch s[i] {
		case '"':
			inQuote = !inQuote
		case ';':
			if !inQuote {
				out = append(out, i)
			}
		}
	}
	return out
}

func cal083SkipSpaces(s string, i int) int {
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	return i
}

func cal083Unquote(v string) string {
	v = strings.TrimSpace(v)
	if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
		return strings.ReplaceAll(v[1:len(v)-1], `""`, `"`)
	}
	return v
}

func cal083ParseID(s string) int {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		return 0
	}
	return n
}
