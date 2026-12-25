package rules

import (
	"sort"
	"strings"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
	"prereviewcal/internal/semantic"
)

// recordFieldArgMethods are Record methods whose arguments may name fields or
// keys without qualification (e.g. Rec.SETRANGE("No.", '10000')). A bare
// identifier inside their argument list is treated as a field/option reference
// by the compiler and must not be reported as an unresolved identifier.
var recordFieldArgMethods = map[string]bool{
	"ASCENDING":         true,
	"CALCFIELDS":        true,
	"CALCSUMS":          true,
	"COPYFILTER":        true,
	"FIELDACTIVE":       true,
	"FIELDERROR":        true,
	"FIELDCAPTION":      true,
	"FIELDNAME":         true,
	"FIELDNO":           true,
	"GETASCENDING":      true,
	"GETFILTER":         true,
	"GETRANGEMAX":       true,
	"GETRANGEMIN":       true,
	"MODIFYALL":         true,
	"RELATION":          true,
	"SETAUTOCALCFIELDS": true,
	"SETCURRENTKEY":     true,
	"SETFILTER":         true,
	"SETRANGE":          true,
	"SETASCENDING":      true,
	"TESTFIELD":         true,
	"VALIDATE":          true,
}

var testPageFieldArgMethods = map[string]bool{
	"FINDFIRSTFIELD":    true,
	"FINDNEXTFIELD":     true,
	"FINDLASTFIELD":     true,
	"FINDPREVIOUSFIELD": true,
}

var queryFieldArgMethods = map[string]bool{
	"COLUMNCAPTION": true,
	"COLUMNNO":      true,
	"FILTERCAPTION": true,
}

// unresolvedSkipReceiverTypes are base types whose member sets are either
// dynamic (COM/.NET/Variant) or too platform-specific to validate safely.
var unresolvedSkipReceiverTypes = map[string]bool{
	"dotnet":          true,
	"automation":      true,
	"ocx":             true,
	"variant":         true,
	"recordref":       true,
	"fieldref":        true,
	"keyref":          true,
	"testpage":        true,
	"testrequestpage": true,
	"query":           true,
	"pagecontrol":     true,
	// Page/Form/Report/XMLport objects expose additional platform methods
	// that are not exhaustively catalogued for NAV 2017.
	"page":    true,
	"form":    true,
	"report":  true,
	"xmlport": true,
	"port":    true,
}

// runUnresolvedIdentCheck implements CAL080 (unresolved-identifier). It is a
// read-only rule that reports unknown identifiers, unknown members of known
// schemas, external calls to LOCAL procedures and unknown Option values.
func runUnresolvedIdentCheck(model *semantic.Model, obj *objectfile.ObjectFile, ws *objectfile.WorkspaceIndex, fscope *diffscope.FileScope) []Diagnostic {
	if model == nil || obj == nil {
		return nil
	}
	if fscope == nil {
		fscope = diffscope.FullFileScope()
	}

	var diags []Diagnostic
	seen := make(map[[2]int]bool)

	// A non-table object (Page/Codeunit/...) may reference fields of its
	// SourceTable implicitly. When that table schema is unavailable we cannot
	// distinguish an implicit field from an unknown identifier.
	sourceTableUnknown := obj.SourceTable > 0 && semantic.LookupTableSchema(obj, ws, obj.SourceTable) == nil

	emit := func(d Diagnostic) {
		key := [2]int{d.Start, d.End}
		if seen[key] {
			return
		}
		seen[key] = true
		diags = append(diags, d)
	}

	for _, u := range model.Units {
		if u == nil {
			continue
		}
		var us *diffscope.UnitScope
		switch u.Kind {
		case semantic.UnitProcedure:
			us = fscope.ProcScope(u.Proc)
		case semantic.UnitTrigger:
			us = fscope.TriggerScope(u.Trigger)
		}
		if us == nil {
			us = fscope.ProcScope(nil)
		}
		if us.Mode == diffscope.ModeSkip {
			continue
		}
		partial := us.Mode == diffscope.ModePartial

		for _, ref := range u.References {
			if ref == nil {
				continue
			}
			line := obj.LineOfOffset(ref.Start)
			if partial && !fscope.LineChanged(line) {
				continue
			}

			switch {
			case ref.Role == semantic.RefUnqualified || (ref.Role == semantic.RefCall && ref.Receiver == nil):
				if ref.Symbol != nil || ref.Builtin || ref.UnknownWith {
					continue
				}
				if ref.Name == "" {
					continue
				}
				if cal.IsSystemQualifier(ref.Name) || cal.IsGlobalBuiltin(ref.Name) {
					continue
				}
				if cal.IsRecordMethod(ref.Name) && (hasOwnRec(model) || hasActiveWith(ref.Scope) || hasImplicitDataItem(ref)) {
					continue
				}
				if hasActiveWithSystemMethod(ref.Scope, ref.Name) {
					continue
				}
				if strings.EqualFold(obj.ObjectType, "Query") && cal.IsSystemTypeMethod("Query", ref.Name) {
					continue
				}
				if sourceTableUnknown {
					continue
				}
				if isRecordMethodFieldArg(model, ref) {
					continue
				}
				d := newDiag(config.RuleUnresolvedIdent, SeverityError, line, false, i18n.MsgCAL080UnknownIdent, ref.Name)
				emit(d.withSpan(ref.Start, ref.End))

			case ref.Role == semantic.RefMember || (ref.Role == semantic.RefCall && ref.Receiver != nil):
				if ref.Symbol != nil || ref.Builtin {
					continue
				}
				if ref.Receiver == nil || ref.Receiver.Schema == nil {
					continue
				}
				if unresolvedSkipReceiverTypes[strings.ToLower(strings.TrimSpace(ref.Receiver.BaseType))] {
					continue
				}
				if cal.IsSystemTypeMethod(ref.Receiver.BaseType, ref.Name) {
					continue
				}
				if ref.Receiver.IsRecord() && cal.IsRecordMethod(ref.Name) {
					continue
				}
				schema := ref.Receiver.Schema
				if schema.LocalProcs[strings.ToLower(ref.Name)] && (model.Symbols == nil || schema != model.Symbols.ObjectSchema) {
					d := newDiag(config.RuleUnresolvedIdent, SeverityError, line, false, i18n.MsgCAL080LocalProcCall,
						ref.Name, schema.ObjectType, schema.TableID, schema.TableName)
					emit(d.withSpan(ref.Start, ref.End))
					continue
				}
				d := newDiag(config.RuleUnresolvedIdent, SeverityError, line, false, i18n.MsgCAL080UnknownMember,
					ref.Name, schema.ObjectType, schema.TableID, schema.TableName)
				emit(d.withSpan(ref.Start, ref.End))

			case ref.Role == semantic.RefOptionMember:
				if ref.Symbol != nil || ref.Builtin {
					continue
				}
				if ref.Receiver == nil || !strings.EqualFold(ref.Receiver.BaseType, "Option") || len(ref.Receiver.OptionValues) == 0 {
					continue
				}
				d := newDiag(config.RuleUnresolvedIdent, SeverityError, line, false, i18n.MsgCAL080UnknownOption, ref.Name)
				emit(d.withSpan(ref.Start, ref.End))
			}
		}
	}
	return diags
}

func hasOwnRec(model *semantic.Model) bool {
	return model != nil && model.Symbols != nil && model.Symbols.HasOwnRec
}

func hasActiveWith(scope *semantic.Scope) bool {
	for s := scope; s != nil; s = s.Parent {
		if s.Kind == semantic.ScopeWith {
			return true
		}
	}
	return false
}

func hasImplicitDataItem(ref *semantic.Reference) bool {
	return ref != nil && ref.Unit != nil && ref.Unit.ImplicitSchema != nil
}

func hasActiveWithSystemMethod(scope *semantic.Scope, name string) bool {
	for s := scope; s != nil; s = s.Parent {
		if s.Kind == semantic.ScopeWith && s.With != nil && s.With.Target.Known() {
			if cal.IsSystemTypeMethod(s.With.Target.BaseType, name) || cal.IsBuiltinMethodForType(s.With.Target.BaseType, name) {
				return true
			}
		}
	}
	return false
}

// isRecordMethodFieldArg reports whether ref occurs inside the argument list
// of a Record method (or an unqualified Record method in a Rec/WITH context)
// that accepts field or key names as bare identifiers.
func isRecordMethodFieldArg(model *semantic.Model, ref *semantic.Reference) bool {
	if model == nil || ref == nil || ref.Unit == nil {
		return false
	}
	toks := ref.Unit.Significant
	if len(toks) == 0 {
		return false
	}
	idx := sort.Search(len(toks), func(i int) bool { return toks[i].Start >= ref.Start })
	if idx >= len(toks) || toks[idx].Start != ref.Start {
		return false
	}

	// Find the innermost '(' that encloses ref.
	openIdx := -1
	depth := 0
	for j := idx - 1; j >= 0; j-- {
		switch toks[j].Kind {
		case cal.TokRParen:
			depth++
		case cal.TokLParen:
			if depth == 0 {
				openIdx = j
			} else {
				depth--
			}
		}
		if openIdx >= 0 {
			break
		}
	}
	if openIdx <= 0 {
		return false
	}

	calleeIdx := openIdx - 1
	callee := toks[calleeIdx]
	if callee.Kind != cal.TokIdent && callee.Kind != cal.TokQuotedIdent {
		return false
	}
	name := callee.IdentName()
	upperName := strings.ToUpper(name)
	isRecFieldMethod := recordFieldArgMethods[upperName] && cal.IsRecordMethod(name)
	isTestPageFieldMethod := testPageFieldArgMethods[upperName]
	isQueryFieldMethod := queryFieldArgMethods[upperName]
	if !isRecFieldMethod && !isTestPageFieldMethod && !isQueryFieldMethod {
		return false
	}

	if calleeIdx >= 2 && toks[calleeIdx-1].Kind == cal.TokDot {
		recvIdx := calleeIdx - 2
		if baseType, _, ok := semantic.DirectReceiverInfo(toks, recvIdx, ref.Scope, model.Symbols); ok {
			if isRecFieldMethod && (strings.EqualFold(baseType, "Record") || strings.EqualFold(baseType, "Query")) {
				return true
			}
			if isQueryFieldMethod && strings.EqualFold(baseType, "Query") {
				return true
			}
			if (isRecFieldMethod || isTestPageFieldMethod) && (strings.EqualFold(baseType, "TestPage") || strings.EqualFold(baseType, "TestRequestPage")) {
				return true
			}
		}
		if (isRecFieldMethod || isTestPageFieldMethod) {
			if rootSym := semantic.ChainRootSymbol(toks, recvIdx, ref.Scope); rootSym != nil {
				rb := rootSym.Type.BaseType
				if strings.EqualFold(rb, "TestPage") || strings.EqualFold(rb, "TestRequestPage") {
					return true
				}
			}
		}
		return false
	}
	if calleeIdx >= 1 && toks[calleeIdx-1].Kind == cal.TokDot {
		return false
	}
	if isQueryFieldMethod {
		return strings.EqualFold(model.Obj.ObjectType, "Query")
	}
	if !isRecFieldMethod {
		return false
	}
	return hasOwnRec(model) || hasActiveWith(ref.Scope) || hasImplicitDataItem(ref) || strings.EqualFold(model.Obj.ObjectType, "Query")
}
