package objectfile

import (
	"regexp"
	"strconv"
	"strings"

	"prereviewcal/internal/cal"
)

// idPropertyRe matches explicit "ID = <num>;" properties inside entry blocks
// (page section/action ids, menu item ids).
var idPropertyRe = regexp.MustCompile(`\bID\s*=\s*(\d+)\s*;`)

var idPropertySections = map[string]bool{
	"CONTROLS": true, "DATASET": true, "ELEMENTS": true,
	"MENUNODES": true, "MENUS": true, "LABELS": true, "REQUESTPAGE": true,
}

// collectIDProperties records "ID = N;" numeric properties of structured sections.
func collectIDProperties(obj *ObjectFile, sectionName string, cleaned string, bodyOffset int) {
	if !idPropertySections[strings.ToUpper(sectionName)] {
		return
	}
	for _, m := range idPropertyRe.FindAllStringSubmatchIndex(cleaned, -1) {
		v, err := strconv.Atoi(cleaned[m[2]:m[3]])
		if err != nil {
			continue
		}
		obj.ElementIDs = append(obj.ElementIDs, ElementID{
			Kind:      "IDProperty",
			OwnerPath: sectionName,
			Value:     v,
			Start:     bodyOffset + m[2],
			End:       bodyOffset + m[3],
		})
	}
}

// collectTextConstAnchors records the @<id> declaration anchors of variable
// declarations (TextConst and others: C/SIDE numbers every declaration in a
// scope with a shared counter, so anchors must be unique per scope). Scopes:
// global VAR, each procedure's local VAR, and each embedded trigger's VAR.
func collectTextConstAnchors(obj *ObjectFile) {
	if obj.Code != nil {
		cs := cal.ParseCodeSection(obj.Code.Raw)
		base := obj.Code.StartOffset
		if cs.GlobalVars != nil {
			obj.ElementIDs = appendVarAnchors(obj.ElementIDs, obj.Code.Raw, cs.GlobalVars, base, "CODE")
		}
		for _, p := range cs.Procedures {
			if p.LocalVars == nil {
				continue
			}
			scope := "CODE:" + strings.ToLower(p.Name)
			obj.ElementIDs = appendVarAnchors(obj.ElementIDs, obj.Code.Raw, p.LocalVars, base, scope)
		}
	}
	for _, tr := range obj.Triggers {
		td := cal.ParseTrigger(tr.Raw)
		if td.LocalVars == nil {
			continue
		}
		scope := "TRIG:" + tr.OwnerKey
		if scope == "TRIG:" {
			scope = "TRIG:" + tr.SectionName + ":" + tr.Name
		}
		obj.ElementIDs = appendVarAnchors(obj.ElementIDs, tr.Raw, td.LocalVars, tr.StartOffset, scope)
	}
}

func appendVarAnchors(dst []ElementID, raw string, vs *cal.VarSection, absBase int, scope string) []ElementID {
	for _, vd := range vs.Decls {
		if vd.ID == "" {
			continue
		}
		v, err := strconv.Atoi(vd.ID)
		if err != nil {
			continue
		}
		start, end, ok := anchorSpan(raw, vd.NameEnd, vd.ID)
		if !ok {
			continue
		}
		kind := "Anchor"
		if vd.IsTextConst || strings.EqualFold(vd.BaseType, "TextConst") {
			kind = "TextConst"
		}
		dst = append(dst, ElementID{
			Kind:      kind,
			OwnerPath: scope,
			Value:     v,
			Start:     absBase + start,
			End:       absBase + end,
		})
	}
	return dst
}

// anchorSpan locates the "@<id>" digit run following an identifier end offset.
func anchorSpan(raw string, pos int, id string) (start, end int, ok bool) {
	i := pos
	for i < len(raw) && (raw[i] == ' ' || raw[i] == '\t') {
		i++
	}
	if i >= len(raw) || raw[i] != '@' {
		return 0, 0, false
	}
	i++
	start = i
	for i < len(raw) && raw[i] >= '0' && raw[i] <= '9' {
		i++
	}
	if i == start {
		return 0, 0, false
	}
	if raw[start:i] != id {
		return 0, 0, false
	}
	return start, i, true
}

// ParseHeader reads just the OBJECT header line of a NAV object file.
func ParseHeader(data []byte) (objectType string, id int, name string, ok bool) {
	if strings.HasPrefix(string(data), "\xEF\xBB\xBF") {
		data = data[3:]
	}
	s := string(data)
	pos := 0
	for pos < len(s) {
		lineEnd := nextLineEnd(s, pos)
		line := strings.TrimSpace(s[pos:lineEnd])
		if line != "" {
			m := objectHeaderRe.FindStringSubmatch(line)
			if m == nil {
				return "", 0, "", false
			}
			v, err := strconv.Atoi(m[2])
			if err != nil {
				return "", 0, "", false
			}
			return canonicalType(m[1]), v, strings.TrimSpace(m[3]), true
		}
		pos = lineEnd
	}
	return "", 0, "", false
}
