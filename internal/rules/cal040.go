package rules

import (
	"regexp"
	"sort"
	"strconv"

	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/objectfile"
	"prereviewcal/internal/uniqueness"
)

// CAL040 (numeric-id-uniqueness): renumbers numeric IDs introduced by git
// merges. Two levels:
//
//  1. Object-level: the cross-file plan (internal/uniqueness) decided this
//     object's numeric ID collides with the priority baseline or another
//     incoming object; Pass 0 rewrites the OBJECT header and every numeric
//     cross-reference (SourceTable=TableN, Page=N, Codeunit.Run(N, ...)) that
//     lies inside diff-changed code. References in untouched code produce a
//     warning instead of an edit.
//  2. Intra-object: duplicate numeric element IDs (FIELDS, PAGE CONTROLS /
//     ACTIONS "N" column and ID= property, REPORT DATASET, XMLPORT elements,
//     MENU items) and parameter/variable @anchors within the same scope are
//     renumbered to max(group)+1 upward, again only on diff-changed lines.

var (
	objRefTableRe = regexp.MustCompile(`(?i)\b(?:SourceTable|DataItemTable|TableNo)\s*=\s*Table(\d+)`)
	objRefPropRe  = regexp.MustCompile(`(?i)\b(?:Page|Report|Codeunit|XMLport|Form|Query|PagePartType)\s*=\s*(\d+)\s*;`)
	objRefCallRe  = regexp.MustCompile(`(?i)\b(?:Codeunit|Page|Report|XMLport|Form|Query)\.Run(?:Model|Modal)?\s*\(\s*(\d+)\b`)

	elemRefRe = regexp.MustCompile(`(?i)\b(?:PageField|PageActionReference)\s*=\s*(\d+)\b`)
)

func runCAL040Rule(obj *objectfile.ObjectFile, cfg *config.Config, fscope *diffscope.FileScope, renum *uniqueness.Action) ([]objectfile.SpanEdit, []Diagnostic) {
	var edits []objectfile.SpanEdit
	var diags []Diagnostic

	// 1. Object-level renumber from the cross-file plan.
	if renum != nil && renum.NewID > 0 && obj.ObjectID == renum.OldID && obj.ObjectIDStart > 0 {
		newText := strconv.Itoa(renum.NewID)
		edits = append(edits, objectfile.SpanEdit{Start: obj.ObjectIDStart, End: obj.ObjectIDEnd, NewText: newText})
		diags = append(diags, newDiag(config.RuleNumericIDUniqueness, SeverityInfo,
			obj.LineOfOffset(obj.ObjectIDStart), true,
			i18n.MsgCAL040RenumberedFileRename, renum.ObjectType, renum.OldID, renum.NewID, renum.NewFileName).
			withSpan(obj.ObjectIDStart, obj.ObjectIDEnd))
		for _, re := range []*regexp.Regexp{objRefTableRe, objRefPropRe, objRefCallRe} {
			e, d := renumberReferences(obj, re, renum.OldID, renum.NewID, fscope, "Object")
			edits = append(edits, e...)
			diags = append(diags, d...)
		}
	}

	// 2. Intra-object element duplicates.
	groups := make(map[string][]objectfile.ElementID)
	for _, e := range obj.AllElementIDs() {
		if e.Kind == "Object" || e.Value <= 0 || e.Start <= 0 {
			continue
		}
		key := e.OwnerPath + "\x00" + e.Kind
		if e.Kind == "Anchor" {
			// Declaration anchors (parameters, TextConst and other vars) share one counter
			// per scope.
			key = e.OwnerPath + "\x00TextConst"
		}
		groups[key] = append(groups[key], e)
	}
	keys := make([]string, 0, len(groups))
	for k := range groups {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	for _, k := range keys {
		ids := groups[k]
		if len(ids) < 2 {
			continue
		}
		sort.Slice(ids, func(i, j int) bool { return ids[i].Start < ids[j].Start })

		kind := ids[0].Kind
		declarations := kind == "Anchor" || kind == "TextConst"
		seen := make(map[int]bool)
		maxVal := 0
		for _, e := range ids {
			if e.Value > maxVal {
				maxVal = e.Value
			}
			// Reserve unchanged declarations first: a changed parameter can
			// precede the local variable that already owns its ID.
			if declarations && !fscope.LineChanged(obj.LineOfOffset(e.Start)) {
				seen[e.Value] = true
			}
		}
		next := maxVal + 1
		for _, e := range ids {
			if !seen[e.Value] {
				seen[e.Value] = true
				continue
			}
			line := obj.LineOfOffset(e.Start)
			if !fscope.LineChanged(line) {
				continue
			}
			newID := next
			next++
			edits = append(edits, objectfile.SpanEdit{Start: e.Start, End: e.End, NewText: strconv.Itoa(newID)})
			diags = append(diags, newDiag(config.RuleNumericIDUniqueness, SeverityInfo,
				line, true, i18n.MsgCAL040Renumbered, kind, e.Value, newID).
				withSpan(e.Start, e.End))
			// Element ID references are ambiguous after a duplicate split:
			// references to the retained copy must NOT be rewritten blindly.
			if kind == "Control" {
				old := strconv.Itoa(e.Value)
				for _, m := range elemRefRe.FindAllStringSubmatchIndex(obj.Raw, -1) {
					if m[2] < 0 || obj.Raw[m[2]:m[3]] != old || inRawLayoutSection(obj, m[2]) {
						continue
					}
					diags = append(diags, newDiag(config.RuleNumericIDUniqueness, SeverityWarning,
						obj.LineOfOffset(m[2]), false,
						i18n.MsgCAL040AmbiguousRef, kind, e.Value, newID).
						withSpan(m[2], m[3]))
				}
			}
		}
	}

	return edits, diags
}

// renumberReferences rewrites digit-group occurrences of oldID captured by re.
// Occurrences on diff-changed lines become edits; occurrences in untouched code
// only produce a warning diagnostic.
func renumberReferences(obj *objectfile.ObjectFile, re *regexp.Regexp, oldID, newID int, fscope *diffscope.FileScope, kind string) ([]objectfile.SpanEdit, []Diagnostic) {
	var edits []objectfile.SpanEdit
	var diags []Diagnostic
	old := strconv.Itoa(oldID)
	for _, m := range re.FindAllStringSubmatchIndex(obj.Raw, -1) {
		if m[2] < 0 || m[3] > len(obj.Raw) || inRawLayoutSection(obj, m[2]) {
			continue
		}
		if obj.Raw[m[2]:m[3]] != old {
			continue
		}
		line := obj.LineOfOffset(m[2])
		if fscope.LineChanged(line) {
			edits = append(edits, objectfile.SpanEdit{Start: m[2], End: m[3], NewText: strconv.Itoa(newID)})
			continue
		}
		diags = append(diags, newDiag(config.RuleNumericIDUniqueness, SeverityWarning,
			line, false, i18n.MsgCAL040OutsideChangedRef, kind, oldID, newID).
			withSpan(m[2], m[3]))
	}
	return edits, diags
}

func inRawLayoutSection(obj *objectfile.ObjectFile, offset int) bool {
	for _, s := range obj.Sections {
		if (s.Name == "RDLDATA" || s.Name == "WORDLAYOUT") && offset >= s.StartOffset && offset < s.EndOffset {
			return true
		}
	}
	return false
}
