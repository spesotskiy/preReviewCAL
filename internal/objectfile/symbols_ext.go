package objectfile

import (
	"sort"
	"strings"

	"prereviewcal/internal/cal"
)

// ParamSignature is the immutable symbol for one procedure/event parameter.
type ParamSignature struct {
	Name     string
	TypeText string
	BaseType string
	MaxLen   int
	IsVar    bool
}

// ProcSignature is the immutable symbol for one procedure declared in CODE.
type ProcSignature struct {
	Name       string
	IsLocal    bool
	Params     []ParamSignature
	ReturnType string
	Line       int
	Start      int
	End        int
}

// TableKeyInfo describes one entry of a Table's KEYS section.
type TableKeyInfo struct {
	Fields           []string
	Enabled          bool
	Clustered        bool
	MaintainSQLIndex bool
	Primary          bool
}

// EventPublisherInfo describes an [Integration]/[Business] procedure.
type EventPublisherInfo struct {
	Name       string
	Kind       string // "Integration" or "Business"
	IsLocal    bool
	Params     []ParamSignature
	ReturnType string
	Line       int
}

// EventSubscriberInfo describes an [EventSubscriber(...)] procedure.
type EventSubscriberInfo struct {
	Name          string
	TargetType    string
	TargetID      string
	TargetEvent   string
	TargetElement string
	Params        []ParamSignature
	Line          int
}

// ObjectSymbols is the immutable, extended symbol table of one parsed NAV
// object. It is safe for concurrent read-only use once ExtractObjectSymbols
// has returned.
type ObjectSymbols struct {
	ObjectType       string
	ObjectID         int
	ObjectName       string
	SourceTable      int
	Schema           *TableSchema
	FieldOptions     map[string][]string // lowercased field name -> OptionString values
	Keys             []TableKeyInfo
	PublicProcs      []ProcSignature
	EventPublishers  []EventPublisherInfo
	EventSubscribers []EventSubscriberInfo
	ReferencedTables []int // distinct table IDs referenced by this object
}

// FieldOptionValues returns a copy of the OptionString values of fieldName
// (case-insensitive), or nil when the field has no OptionString.
func (s *ObjectSymbols) FieldOptionValues(fieldName string) []string {
	if s == nil || len(s.FieldOptions) == 0 {
		return nil
	}
	key := strings.ToLower(strings.TrimSpace(fieldName))
	vals, ok := s.FieldOptions[key]
	if !ok {
		if unquoted, changed := unquoteDoubleQuoted(key); changed {
			vals, ok = s.FieldOptions[unquoted]
		}
	}
	if !ok || len(vals) == 0 {
		return nil
	}
	out := make([]string, len(vals))
	copy(out, vals)
	return out
}

// ExtractObjectSymbols builds the extended symbol table for obj. It is
// nil-safe and does not modify the parsed object contents; callers may share
// the returned value for concurrent reads.
func ExtractObjectSymbols(obj *ObjectFile) *ObjectSymbols {
	if obj == nil {
		return nil
	}
	syms := &ObjectSymbols{
		ObjectType:  obj.ObjectType,
		ObjectID:    obj.ObjectID,
		ObjectName:  obj.ObjectName,
		SourceTable: obj.SourceTable,
		Schema:      SchemaFromObject(obj),
	}
	syms.FieldOptions = syms.Schema.FieldOptions
	syms.Keys = extractTableKeys(obj)

	cs := obj.CodeSection()
	if cs != nil {
		codeBase := 0
		if obj.Code != nil {
			codeBase = obj.Code.StartOffset
		}
		for _, proc := range cs.Procedures {
			if proc == nil {
				continue
			}
			var params []ParamSignature
			var line int
			if !proc.IsLocal && !proc.IsEvent && proc.Name != "" {
				sig := syms.Schema.ProcSignatures[strings.ToLower(proc.Name)]
				// Preserve declaration order and distinct declarations in malformed exports.
				if sig.Start != codeBase+proc.StartOffset {
					sig = obj.procSignature(proc)
				}
				syms.PublicProcs = append(syms.PublicProcs, sig)
				params, line = sig.Params, sig.Line
			} else {
				params = convertParams(proc.Params)
				line = obj.LineOfOffset(codeBase + proc.NameStart)
			}

			if kind, ok := publisherKind(proc); ok {
				syms.EventPublishers = append(syms.EventPublishers, EventPublisherInfo{
					Name:       proc.Name,
					Kind:       kind,
					IsLocal:    proc.IsLocal,
					Params:     convertParamsCopy(params),
					ReturnType: obj.ProcedureReturnType(proc),
					Line:       line,
				})
			}

			if sub, ok := subscriberInfo(proc, params, line); ok {
				syms.EventSubscribers = append(syms.EventSubscribers, sub)
			}
		}
	}

	syms.ReferencedTables = extractReferencedTables(obj)
	return syms
}

func convertParams(decls []*cal.VarDecl) []ParamSignature {
	if len(decls) == 0 {
		return nil
	}
	out := make([]ParamSignature, 0, len(decls))
	for _, vd := range decls {
		if vd == nil {
			continue
		}
		elemText := stripArrayTypePrefix(vd.TypeText)
		base, maxLen := ParseFieldDataType(elemText)
		baseType := vd.BaseType
		if baseType == "" || strings.HasPrefix(strings.ToUpper(strings.TrimSpace(baseType)), "ARRAY") {
			baseType = base
		}
		out = append(out, ParamSignature{
			Name:     vd.Name,
			TypeText: vd.TypeText,
			BaseType: baseType,
			MaxLen:   maxLen,
			IsVar:    vd.IsVarParam,
		})
	}
	return out
}

func stripArrayTypePrefix(typeText string) string {
	s := strings.TrimSpace(typeText)
	upper := strings.ToUpper(s)
	if !strings.HasPrefix(upper, "ARRAY") {
		return s
	}
	if idx := strings.Index(upper, " OF "); idx >= 0 {
		return strings.TrimSpace(s[idx+4:])
	}
	return s
}

func convertParamsCopy(params []ParamSignature) []ParamSignature {
	if len(params) == 0 {
		return nil
	}
	out := make([]ParamSignature, len(params))
	copy(out, params)
	return out
}

func (obj *ObjectFile) procSignature(proc *cal.ProcDecl) ProcSignature {
	base := obj.Code.StartOffset
	start := max(0, base+proc.StartOffset)
	return ProcSignature{
		Name: proc.Name, IsLocal: proc.IsLocal, Params: convertParams(proc.Params),
		ReturnType: obj.ProcedureReturnType(proc), Line: obj.LineOfOffset(base + proc.NameStart),
		Start: start, End: max(start, min(len(obj.Raw), base+proc.EndOffset)),
	}
}

// ProcedureReturnType reads a named or unnamed result from a CODE declaration.
func (obj *ObjectFile) ProcedureReturnType(proc *cal.ProcDecl) string {
	if proc == nil {
		return ""
	}
	if proc.ReturnVar != nil {
		if t := strings.TrimSpace(proc.ReturnVar.TypeText); t != "" {
			return t
		}
	}
	if obj == nil || obj.Code == nil || proc.HeaderEnd <= proc.HeaderStart {
		return ""
	}
	raw := obj.Code.Raw
	start, end := proc.HeaderStart, proc.HeaderEnd
	if start < 0 {
		start = 0
	}
	if end > len(raw) {
		end = len(raw)
	}
	if start >= end {
		return ""
	}
	if rt := returnTypeFromHeader(raw[start:end]); rt != "" {
		return rt
	}
	for _, attr := range proc.Attributes {
		if strings.EqualFold(strings.TrimSpace(attr.Name), "TryFunction") {
			return "Boolean"
		}
	}
	return ""
}

// returnTypeFromHeader extracts the type text after the top-level ':' of a
// procedure header (unnamed return type, e.g. "): Integer;") up to ';'.
func returnTypeFromHeader(header string) string {
	toks := cal.Lex(header)
	depth := 0
	colonEnd := -1
	for _, t := range toks {
		switch t.Kind {
		case cal.TokLParen, cal.TokLBracket:
			depth++
		case cal.TokRParen, cal.TokRBracket:
			if depth > 0 {
				depth--
			}
		case cal.TokColon:
			if depth == 0 && colonEnd < 0 {
				colonEnd = t.End
			}
		case cal.TokSemi:
			if depth == 0 && colonEnd >= 0 {
				return strings.TrimSpace(header[colonEnd:t.Start])
			}
		}
	}
	if colonEnd >= 0 && colonEnd <= len(header) {
		return strings.TrimSpace(header[colonEnd:])
	}
	return ""
}

func publisherKind(proc *cal.ProcDecl) (string, bool) {
	if proc == nil {
		return "", false
	}
	for _, attr := range proc.Attributes {
		switch strings.ToLower(strings.TrimSpace(attr.Name)) {
		case "integration", "integrationevent":
			return "Integration", true
		case "business", "businessevent":
			return "Business", true
		}
	}
	return "", false
}

func subscriberInfo(proc *cal.ProcDecl, params []ParamSignature, line int) (EventSubscriberInfo, bool) {
	if proc == nil {
		return EventSubscriberInfo{}, false
	}
	for _, attr := range proc.Attributes {
		if !strings.EqualFold(strings.TrimSpace(attr.Name), "EventSubscriber") {
			continue
		}
		args := parseAttributeArgs(attr.Raw)
		info := EventSubscriberInfo{
			Name:   proc.Name,
			Params: convertParamsCopy(params),
			Line:   line,
		}
		if len(args) > 0 {
			info.TargetType = args[0]
		}
		if len(args) > 1 {
			info.TargetID = args[1]
		}
		if len(args) > 2 {
			info.TargetEvent = args[2]
		}
		if len(args) > 3 {
			info.TargetElement = args[3]
		}
		return info, true
	}
	return EventSubscriberInfo{}, false
}

// parseAttributeArgs splits the comma-separated argument list of an attribute
// like [EventSubscriber(Codeunit,80,OnAfterPost,”,false)] into trimmed,
// single-quote-unwrapped arguments.
func parseAttributeArgs(raw string) []string {
	open := strings.IndexByte(raw, '(')
	if open < 0 {
		return nil
	}
	depth := 0
	inSingle := false
	inDouble := false
	closeIdx := -1
	for i := open; i < len(raw); i++ {
		c := raw[i]
		if inSingle {
			if c == '\'' {
				if i+1 < len(raw) && raw[i+1] == '\'' {
					i++
					continue
				}
				inSingle = false
			}
			continue
		}
		if inDouble {
			if c == '"' {
				if i+1 < len(raw) && raw[i+1] == '"' {
					i++
					continue
				}
				inDouble = false
			}
			continue
		}
		switch c {
		case '\'':
			inSingle = true
		case '"':
			inDouble = true
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				closeIdx = i
			}
		}
		if closeIdx >= 0 {
			break
		}
	}
	if closeIdx < 0 {
		return nil
	}
	body := raw[open+1 : closeIdx]
	var args []string
	start := 0
	depth = 0
	bracketDepth := 0
	inSingle = false
	inDouble = false
	emit := func(part string) {
		args = append(args, unquoteCALAttributeArg(strings.TrimSpace(part)))
	}
	for i := 0; i < len(body); i++ {
		c := body[i]
		if inSingle {
			if c == '\'' {
				if i+1 < len(body) && body[i+1] == '\'' {
					i++
					continue
				}
				inSingle = false
			}
			continue
		}
		if inDouble {
			if c == '"' {
				if i+1 < len(body) && body[i+1] == '"' {
					i++
					continue
				}
				inDouble = false
			}
			continue
		}
		switch c {
		case '\'':
			inSingle = true
		case '"':
			inDouble = true
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		case '[':
			bracketDepth++
		case ']':
			if bracketDepth > 0 {
				bracketDepth--
			}
		case ',':
			if depth == 0 && bracketDepth == 0 {
				emit(body[start:i])
				start = i + 1
			}
		}
	}
	emit(body[start:])
	return args
}

func unquoteCALAttributeArg(s string) string {
	if len(s) >= 2 && s[0] == '\'' && s[len(s)-1] == '\'' {
		return strings.ReplaceAll(s[1:len(s)-1], "''", "'")
	}
	return s
}

func extractFieldOptions(obj *ObjectFile) map[string][]string {
	out := make(map[string][]string)
	if obj == nil {
		return out
	}
	for _, sec := range obj.Sections {
		if !strings.EqualFold(sec.Name, "FIELDS") {
			continue
		}
		if sec.BodyStart < 0 || sec.BodyEnd > len(obj.Raw) || sec.BodyStart >= sec.BodyEnd {
			continue
		}
		body := obj.Raw[sec.BodyStart:sec.BodyEnd]
		for _, entry := range extractTopLevelBraceEntrySpans(body) {
			parts := splitEntryPartSpans(entry.body)
			if len(parts) < 4 {
				continue
			}
			name := strings.ToLower(strings.TrimSpace(parts[2].text))
			if name == "" {
				continue
			}
			for pi := 4; pi < len(parts); pi++ {
				prop := parts[pi].text
				eq := strings.IndexByte(prop, '=')
				if eq < 0 {
					continue
				}
				key := strings.TrimSpace(prop[:eq])
				if !strings.EqualFold(key, "OptionString") {
					continue
				}
				vals := parseOptionString(prop[eq+1:])
				if len(vals) > 0 {
					out[name] = vals
				}
			}
		}
	}
	return out
}

// parseOptionString splits a NAV OptionString property value into option
// names. Commas inside double-quoted option values are preserved.
func parseOptionString(raw string) []string {
	s := strings.TrimSpace(raw)
	if len(s) >= 2 && s[0] == '[' && s[len(s)-1] == ']' {
		s = s[1 : len(s)-1]
	}
	if s == "" {
		return nil
	}
	var out []string
	var cur strings.Builder
	inQuote := false
	emit := func() {
		v := strings.TrimSpace(cur.String())
		cur.Reset()
		// Empty members still occupy an ordinal in a NAV OptionString.
		out = append(out, v)
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inQuote {
			if c == '"' {
				if i+1 < len(s) && s[i+1] == '"' {
					cur.WriteByte('"')
					i++
					continue
				}
				inQuote = false
				continue
			}
			cur.WriteByte(c)
			continue
		}
		switch c {
		case '"':
			inQuote = true
		case ',':
			emit()
		default:
			cur.WriteByte(c)
		}
	}
	emit()
	if len(out) == 0 {
		return nil
	}
	return out
}

func unquoteDoubleQuoted(s string) (string, bool) {
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		return strings.ReplaceAll(s[1:len(s)-1], `""`, `"`), true
	}
	return s, false
}

func extractTableKeys(obj *ObjectFile) []TableKeyInfo {
	if obj == nil {
		return nil
	}
	for _, sec := range obj.Sections {
		if !strings.EqualFold(sec.Name, "KEYS") {
			continue
		}
		if sec.BodyStart < 0 || sec.BodyEnd > len(obj.Raw) || sec.BodyStart >= sec.BodyEnd {
			continue
		}
		body := obj.Raw[sec.BodyStart:sec.BodyEnd]
		entries := extractTopLevelBraceEntrySpans(body)
		out := make([]TableKeyInfo, 0, len(entries))
		for idx, entry := range entries {
			parts := splitEntryPartSpans(entry.body)
			if len(parts) < 2 {
				continue
			}
			info := TableKeyInfo{
				Fields:           splitCommaFieldNames(parts[1].text),
				Enabled:          true,
				Clustered:        false,
				MaintainSQLIndex: true,
				Primary:          idx == 0,
			}
			for pi := 2; pi < len(parts); pi++ {
				prop := parts[pi].text
				eq := strings.IndexByte(prop, '=')
				if eq < 0 {
					continue
				}
				key := strings.TrimSpace(prop[:eq])
				val := strings.TrimSpace(prop[eq+1:])
				switch {
				case strings.EqualFold(key, "Enabled"):
					info.Enabled = parseNAVBoolDefaultTrue(val)
				case strings.EqualFold(key, "Clustered"):
					info.Clustered = parseNAVBoolYes(val)
				case strings.EqualFold(key, "MaintainSQLIndex"):
					info.MaintainSQLIndex = parseNAVBoolDefaultTrue(val)
				}
			}
			out = append(out, info)
		}
		if len(out) > 0 {
			return out
		}
	}
	return nil
}

func parseNAVBoolDefaultTrue(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "no", "false", "0":
		return false
	default:
		return true
	}
}

func parseNAVBoolYes(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "yes", "true", "1":
		return true
	default:
		return false
	}
}

func extractReferencedTables(obj *ObjectFile) []int {
	if obj == nil {
		return nil
	}
	seen := make(map[int]bool)
	add := func(id int) {
		if id > 0 {
			seen[id] = true
		}
	}
	if obj.SourceTable > 0 {
		add(obj.SourceTable)
	}

	addVarDeclRecord := func(vd *cal.VarDecl) {
		if vd == nil {
			return
		}
		if strings.EqualFold(vd.BaseType, "Record") && vd.SubtypeID > 0 {
			add(vd.SubtypeID)
		}
	}
	addVarSection := func(vs *cal.VarSection) {
		if vs == nil {
			return
		}
		for _, vd := range vs.Decls {
			addVarDeclRecord(vd)
		}
	}

	if cs := obj.CodeSection(); cs != nil {
		addVarSection(cs.GlobalVars)
		for _, proc := range cs.Procedures {
			if proc == nil {
				continue
			}
			for _, vd := range proc.Params {
				addVarDeclRecord(vd)
			}
			addVarDeclRecord(proc.ReturnVar)
			addVarSection(proc.LocalVars)
		}
	}

	for _, tr := range obj.Triggers {
		td := obj.ParseTrigger(tr)
		if td != nil {
			addVarSection(td.LocalVars)
		}
	}

	for _, field := range obj.TableFields {
		if field.TableRelation != nil && field.TableRelation.Valid && field.TableRelation.TargetTableID > 0 {
			add(field.TableRelation.TargetTableID)
		}
	}

	if len(seen) == 0 {
		return nil
	}
	out := make([]int, 0, len(seen))
	for id := range seen {
		out = append(out, id)
	}
	sort.Ints(out)
	return out
}
