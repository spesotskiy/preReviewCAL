package objectfile

import (
	"strconv"
	"strings"

	"prereviewcal/internal/cal"
)

var idPropertySections = map[string]bool{
	"CONTROLS": true, "DATASET": true, "ELEMENTS": true,
	"MENUNODES": true, "MENUS": true, "LABELS": true, "REQUESTPAGE": true,
}

// AllElementIDs returns all numeric element IDs in the object, lazily
// collecting parameter and variable @anchors from CODE and triggers on first call.
// Safe for concurrent use: the anchors are appended exactly once, and every
// caller observes ElementIDs only after that initialization completes.
func (o *ObjectFile) AllElementIDs() []ElementID {
	if o == nil {
		return nil
	}
	o.anchorsOnce.Do(func() {
		collectTextConstAnchors(o)
	})
	return o.ElementIDs
}

// collectIDProperties records "ID = N;" numeric properties of structured sections.
func collectIDProperties(obj *ObjectFile, sectionName string, cleaned string, bodyOffset int) {
	if !idPropertySections[strings.ToUpper(sectionName)] {
		return
	}
	pos := 0
	for pos < len(cleaned) {
		rel := strings.IndexByte(cleaned[pos:], '=')
		if rel < 0 {
			return
		}
		eq := pos + rel
		nameEnd := eq
		for nameEnd > 0 && isRegexSpaceByte(cleaned[nameEnd-1]) {
			nameEnd--
		}
		if nameEnd >= 2 && cleaned[nameEnd-2] == 'I' && cleaned[nameEnd-1] == 'D' &&
			(nameEnd == 2 || !isRegexWordByte(cleaned[nameEnd-3])) {
			dStart := eq + 1
			for dStart < len(cleaned) && isRegexSpaceByte(cleaned[dStart]) {
				dStart++
			}
			dEnd := dStart
			for dEnd < len(cleaned) && cleaned[dEnd] >= '0' && cleaned[dEnd] <= '9' {
				dEnd++
			}
			if dEnd > dStart {
				semi := dEnd
				for semi < len(cleaned) && isRegexSpaceByte(cleaned[semi]) {
					semi++
				}
				if semi < len(cleaned) && cleaned[semi] == ';' {
					if v, err := strconv.Atoi(cleaned[dStart:dEnd]); err == nil {
						obj.ElementIDs = append(obj.ElementIDs, ElementID{
							Kind:      "IDProperty",
							OwnerPath: sectionName,
							Value:     v,
							Start:     bodyOffset + dStart,
							End:       bodyOffset + dEnd,
						})
					}
					pos = semi + 1
					continue
				}
			}
		}
		pos = eq + 1
	}
}

// collectTextConstAnchors records the @<id> declaration anchors of variable
// declarations (TextConst and others: C/SIDE numbers every declaration in a
// scope with a shared counter, so anchors must be unique per scope). Scopes:
// global VAR, each procedure's parameters and locals, and each embedded trigger's VAR.
func collectTextConstAnchors(obj *ObjectFile) {
	if obj.Code != nil {
		cs := obj.CodeSection()
		base := obj.Code.StartOffset
		if cs.GlobalVars != nil {
			obj.ElementIDs = appendVarAnchors(obj.ElementIDs, obj.Code.Raw, cs.GlobalVars.Decls, base, "CODE")
		}
		for _, p := range cs.Procedures {
			// Merged procedures may share a name, but not a declaration scope.
			scope := "CODE:" + strings.ToLower(p.Name) + ":" + strconv.Itoa(p.HeaderStart)
			obj.ElementIDs = appendVarAnchors(obj.ElementIDs, obj.Code.Raw, p.Params, base, scope)
			if p.LocalVars != nil {
				obj.ElementIDs = appendVarAnchors(obj.ElementIDs, obj.Code.Raw, p.LocalVars.Decls, base, scope)
			}
		}
	}
	for _, tr := range obj.Triggers {
		td := obj.ParseTrigger(tr)
		if td.LocalVars == nil {
			continue
		}
		scope := "TRIG:" + tr.OwnerKey
		if scope == "TRIG:" {
			scope = "TRIG:" + tr.SectionName + ":" + tr.Name
		}
		// Nested triggers can share an OwnerKey. Their VAR blocks are separate
		// scopes, so distinguish them by their offsets within this file.
		scope += ":" + strconv.Itoa(tr.StartOffset)
		obj.ElementIDs = appendVarAnchors(obj.ElementIDs, tr.Raw, td.LocalVars.Decls, tr.StartOffset, scope)
	}
}

func appendVarAnchors(dst []ElementID, raw string, decls []*cal.VarDecl, absBase int, scope string) []ElementID {
	for _, vd := range decls {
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
