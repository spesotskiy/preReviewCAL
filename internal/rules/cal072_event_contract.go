package rules

import (
	"strconv"
	"strings"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
	"prereviewcal/internal/semantic"
)

// CAL072 (AL LC0065, check-only) verifies each [EventSubscriber] procedure
// against the publisher it binds to. A subscriber whose target object is
// resolvable must name an existing [Integration]/[Business] publisher (LOCAL
// publishers included). Every subscriber parameter that matches a publisher
// parameter by name must agree on the VAR modifier and on the type. Subscribers
// may accept a subset of the publisher parameters, and a Sender parameter is
// accepted implicitly because the publisher may use IncludeSender. Standard
// platform trigger events are not looked up in EventPublishers; for
// Table/Database validate events the ElementName must be a known field.
//
// Targets that cannot be resolved safely (unknown or ambiguous ID, object not
// in the workspace, non-table name, virtual table) are skipped silently. The
// rule reports SeverityError with Fixed=false and never modifies file bytes.
func runEventContractCheck(obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex, fscope *diffscope.FileScope) []Diagnostic {
	if obj == nil || obj.Code == nil {
		return nil
	}
	if fscope == nil {
		fscope = diffscope.FullFileScope()
	}
	cs := obj.CodeSection()
	if cs == nil {
		return nil
	}
	var subs map[cal072SubKey]objectfile.EventSubscriberInfo
	var diags []Diagnostic
	for _, proc := range cs.Procedures {
		if proc == nil || !proc.IsEventSubscriber() || !cal055ProcReportable(obj, proc, fscope, nil) {
			continue
		}
		if subs == nil {
			subs = cal072Subscribers(obj)
		}
		key := cal072SubKey{obj.LineOfOffset(obj.Code.StartOffset + proc.NameStart), strings.ToLower(proc.Name)}
		sub, ok := subs[key]
		if !ok {
			continue
		}
		diags = append(diags, cal072CheckSubscriber(obj, ws, proc, sub)...)
	}
	return diags
}

// cal072SubKey identifies an [EventSubscriber] procedure by its header line and
// lowercased name, matching the keys used by objectfile.ExtractObjectSymbols.
type cal072SubKey struct {
	line int
	name string
}

// cal072Subscribers indexes the parsed [EventSubscriber] attribute arguments of
// obj so the attribute values can be reused without re-parsing them here.
func cal072Subscribers(obj *objectfile.ObjectFile) map[cal072SubKey]objectfile.EventSubscriberInfo {
	syms := objectfile.ExtractObjectSymbols(obj)
	out := make(map[cal072SubKey]objectfile.EventSubscriberInfo, len(syms.EventSubscribers))
	for _, s := range syms.EventSubscribers {
		out[cal072SubKey{s.Line, strings.ToLower(s.Name)}] = s
	}
	return out
}

// cal072Target is a subscriber target object resolved through obj or ws.
type cal072Target struct {
	objType string // canonical object type ("Table", "Codeunit", ...)
	id      int
	schema  *objectfile.TableSchema
}

func cal072CheckSubscriber(obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex, proc *cal.ProcDecl, sub objectfile.EventSubscriberInfo) []Diagnostic {
	target, ok := cal072ResolveTarget(obj, ws, sub.TargetType, sub.TargetID)
	if !ok {
		return nil
	}
	eventName := cal072Unquote(sub.TargetEvent)
	if eventName == "" {
		return nil
	}
	nameStart := obj.Code.StartOffset + proc.NameStart
	nameEnd := obj.Code.StartOffset + proc.NameEnd
	nameLine := obj.LineOfOffset(nameStart)

	if cal.IsStandardTriggerEvent(target.objType, eventName) {
		element := cal072Unquote(sub.TargetElement)
		if target.objType == "Table" && cal072IsValidateEvent(eventName) && element != "" &&
			len(target.schema.Fields) > 0 && !target.schema.HasField(element) {
			return []Diagnostic{newDiag(config.RuleEventContract, SeverityError, nameLine, false,
				i18n.MsgCAL072TriggerElementNotFound, element, target.objType, target.id, target.schema.TableName).
				withSpan(nameStart, nameEnd)}
		}
		return nil
	}

	pub, found := target.schema.EventPublishers[strings.ToLower(eventName)]
	if !found {
		// Platform triggers such as OnRun are not publisher-backed.
		if cal.IsSystemTriggerName(eventName) {
			return nil
		}
		return []Diagnostic{newDiag(config.RuleEventContract, SeverityError, nameLine, false,
			i18n.MsgCAL072PublisherNotFound, eventName, target.objType, target.id, target.schema.TableName).
			withSpan(nameStart, nameEnd)}
	}

	var diags []Diagnostic
	for _, sp := range proc.Params {
		if sp == nil {
			continue
		}
		spStart := obj.Code.StartOffset + sp.NameStart
		spEnd := obj.Code.StartOffset + sp.NameEnd
		spLine := obj.LineOfOffset(spStart)

		pp, ok := cal072FindParam(pub.Params, sp.Name)
		if !ok {
			if strings.EqualFold(sp.Name, "Sender") {
				continue
			}
			diags = append(diags, newDiag(config.RuleEventContract, SeverityError, spLine, false,
				i18n.MsgCAL072ParamNotFound, sp.Name, pub.Name).withSpan(spStart, spEnd))
			continue
		}
		// In NAV 2017 C/SIDE a subscriber may drop VAR when the publisher passes
		// a parameter by VAR (read-only copy, used across standard Workflow Event
		// Handling), whereas declaring VAR on a subscriber when the publisher is
		// non-VAR breaks the event binding.
		if sp.IsVarParam && !pp.IsVar {
			diags = append(diags, newDiag(config.RuleEventContract, SeverityError, spLine, false,
				i18n.MsgCAL072VarMismatch, sp.Name, proc.Name, pub.Name).withSpan(spStart, spEnd))
		}
		if !cal072TypesCompatible(sp.TypeText, pp.TypeText) {
			diags = append(diags, newDiag(config.RuleEventContract, SeverityError, spLine, false,
				i18n.MsgCAL072ParamTypeMismatch, sp.Name, proc.Name, sp.TypeText, pp.TypeText).withSpan(spStart, spEnd))
		}
	}
	return diags
}

// cal072ResolveTarget resolves the subscriber target. The object type may also
// come from a prefix on the ID argument ("Database::Customer"). Numeric IDs and
// table names are supported; a name of any other object type is skipped.
func cal072ResolveTarget(obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex, typeArg, idArg string) (cal072Target, bool) {
	objType := cal072CanonicalType(strings.TrimSpace(typeArg))
	ref := strings.TrimSpace(idArg)
	if i := strings.LastIndex(ref, "::"); i >= 0 {
		objType = cal072CanonicalType(strings.TrimSpace(ref[:i]))
		ref = strings.TrimSpace(ref[i+2:])
	}
	if objType == "" || ref == "" {
		return cal072Target{}, false
	}

	id, numeric := 0, false
	name := ""
	if n, err := strconv.Atoi(ref); err == nil {
		id, numeric = n, true
	} else {
		name = cal072Unquote(ref)
		if name == "" {
			return cal072Target{}, false
		}
	}

	if !numeric && strings.EqualFold(objType, obj.ObjectType) && strings.EqualFold(name, obj.ObjectName) {
		return cal072SelfTarget(obj, objType)
	}
	if numeric {
		if id <= 0 {
			return cal072Target{}, false
		}
		if strings.EqualFold(objType, obj.ObjectType) && id == obj.ObjectID {
			return cal072SelfTarget(obj, objType)
		}
	} else {
		if !strings.EqualFold(objType, "Table") {
			return cal072Target{}, false
		}
		if ws == nil {
			return cal072Target{}, false
		}
		id = ws.TableNameLookup()(name)
		if id <= 0 {
			return cal072Target{}, false
		}
	}

	if ws == nil || ws.AmbiguousID(objType, id) {
		return cal072Target{}, false
	}
	schema := ws.LookupObject(objType, id)
	if schema == nil || schema.IsVirtual {
		return cal072Target{}, false
	}
	return cal072Target{objType: objType, id: id, schema: schema}, true
}

// cal072SelfTarget returns obj itself as the subscriber target, so
// self-subscriptions see LOCAL publishers declared in the same object.
func cal072SelfTarget(obj *objectfile.ObjectFile, objType string) (cal072Target, bool) {
	schema := objectfile.SchemaFromObject(obj)
	if schema == nil {
		return cal072Target{}, false
	}
	return cal072Target{objType: objType, id: obj.ObjectID, schema: schema}, true
}

// cal072CanonicalType maps the Database/Record synonyms to "Table", keeping
// the other object type names unchanged.
func cal072CanonicalType(s string) string {
	switch strings.ToLower(s) {
	case "database", "record":
		return "Table"
	}
	return s
}

// cal072IsValidateEvent reports whether eventName is a standard Table
// OnBefore/OnAfterValidate trigger event, whose ElementName names a field.
func cal072IsValidateEvent(eventName string) bool {
	return strings.EqualFold(eventName, "OnBeforeValidateEvent") || strings.EqualFold(eventName, "OnAfterValidateEvent")
}

// cal072FindParam returns the publisher parameter with the given name
// (case-insensitive).
func cal072FindParam(params []objectfile.ParamSignature, name string) (objectfile.ParamSignature, bool) {
	for _, p := range params {
		if strings.EqualFold(p.Name, name) {
			return p, true
		}
	}
	return objectfile.ParamSignature{}, false
}

// cal072TypesCompatible compares declared parameter types. Only the base type
// and the record/object subtype are used, so no workspace lookups are needed.
// Unknown or wildcard types stay compatible.
func cal072TypesCompatible(subscriberType, publisherType string) bool {
	sub := semantic.ParseTypeText(subscriberType, nil, nil)
	pub := semantic.ParseTypeText(publisherType, nil, nil)
	return semantic.TypesCompatibleForParam(sub, pub)
}

// cal072Unquote removes surrounding double quotes (with "" escapes) and
// trims spaces. Single quotes are already removed by the attribute parser.
func cal072Unquote(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		return strings.ReplaceAll(s[1:len(s)-1], `""`, `"`)
	}
	return s
}
