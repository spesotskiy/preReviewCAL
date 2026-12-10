package rules

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"

	"prereviewcal/internal/config"
	"prereviewcal/internal/diffscope"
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
//     MENU items) and TextConst @anchors within the same declaration scope are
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
		diags = append(diags, Diagnostic{
			Rule:     config.RuleNumericIDUniqueness,
			Severity: SeverityInfo,
			Line:     obj.LineOfOffset(obj.ObjectIDStart),
			Message: fmt.Sprintf("duplicate %s ID %d — renumbered to %d (file rename: %s)",
				renum.ObjectType, renum.OldID, renum.NewID, renum.NewFileName),
			Fixed: true,
		})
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
			// Declaration anchors (TextConst and other vars) share one counter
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
		sort.Slice(ids, func(i, j int) bool { return ids[i].Start < ids[j].Start })

		maxVal := 0
		for _, e := range ids {
			if e.Value > maxVal {
				maxVal = e.Value
			}
		}
		seen := make(map[int]bool)
		next := maxVal + 1
		kind := ids[0].Kind
		for _, e := range ids {
			if !seen[e.Value] {
				seen[e.Value] = true
				continue
			}
			line := obj.LineOfOffset(e.Start)
			// Duplicate: the later occurrence is the incoming one. Never touch
			// pre-existing untouched code (git-merge legacy dups).
			if !fscope.LineChanged(line) {
				continue
			}
			newID := next
			next++
			edits = append(edits, objectfile.SpanEdit{Start: e.Start, End: e.End, NewText: strconv.Itoa(newID)})
			diags = append(diags, Diagnostic{
				Rule:     config.RuleNumericIDUniqueness,
				Severity: SeverityInfo,
				Line:     line,
				Message: fmt.Sprintf("duplicate %s ID %d — renumbered to %d",
					kind, e.Value, newID),
				Fixed: true,
			})
			// Element ID references are ambiguous after a duplicate split:
			// references to the retained copy must NOT be rewritten blindly.
			if kind == "Control" {
				old := strconv.Itoa(e.Value)
				for _, m := range elemRefRe.FindAllStringSubmatchIndex(obj.Raw, -1) {
					if m[2] < 0 || obj.Raw[m[2]:m[3]] != old || inRawLayoutSection(obj, m[2]) {
						continue
					}
					diags = append(diags, Diagnostic{
						Rule:     config.RuleNumericIDUniqueness,
						Severity: SeverityWarning,
						Line:     obj.LineOfOffset(m[2]),
						Message: fmt.Sprintf("reference to %s ID %d is ambiguous after renumbering to %d — verify manually",
							kind, e.Value, newID),
					})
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
		diags = append(diags, Diagnostic{
			Rule:     config.RuleNumericIDUniqueness,
			Severity: SeverityWarning,
			Line:     line,
			Message: fmt.Sprintf("reference to %s ID %d — outside changed code, update manually (object renumbered to %d)",
				kind, oldID, newID),
		})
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
