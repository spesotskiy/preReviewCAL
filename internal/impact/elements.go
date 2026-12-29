// Package impact compares the public interface of one NAV object between two
// versions, so that a changed element can be checked against its dependents.
package impact

import (
	"fmt"
	"sort"
	"strings"
	"unicode"

	"prereviewcal/internal/objectfile"
)

// Element is one public element whose interface changed. Kind is "procedure",
// "field" or "event"; Name is lower-cased and has no delimiter quotes.
type Element struct {
	Kind string
	Name string
}

const (
	kindProcedure = "procedure"
	kindField     = "field"
	kindEvent     = "event"
)

// Changed returns the public elements whose interface differs between before
// and after, sorted by Kind and then Name. A nil side counts as an object with
// no elements, so the other side's elements are reported as added or removed.
// Both inputs are read only.
//
// An event publisher is reported once, as an event, even though it is also
// present in PublicProcs when it is public. Its event contract (kind, LOCAL,
// return type, parameter names, types, VAR and order) is a superset of the
// procedure signature, so the procedure entry is dropped for that name on both
// sides. The same name therefore never yields two elements.
func Changed(before, after *objectfile.ObjectSymbols) []Element {
	b := surfaceOf(before)
	a := surfaceOf(after)

	publishers := make(map[string]bool, len(b.events)+len(a.events))
	for name := range b.events {
		publishers[name] = true
	}
	for name := range a.events {
		publishers[name] = true
	}
	for name := range publishers {
		delete(b.procs, name)
		delete(a.procs, name)
	}

	var out []Element
	out = appendDiff(out, kindEvent, b.events, a.events)
	out = appendDiff(out, kindProcedure, b.procs, a.procs)
	out = appendDiff(out, kindField, b.fields, a.fields)
	sort.Slice(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// surface is the comparable form of one object: canonical strings keyed by
// normalized name. A name missing from a map does not exist on that side.
type surface struct {
	procs  map[string]string
	events map[string]string
	fields map[string]string
}

func surfaceOf(s *objectfile.ObjectSymbols) surface {
	if s == nil {
		s = &objectfile.ObjectSymbols{}
	}
	procs, events, fields := multi{}, multi{}, multi{}

	returns := make(map[string]string, len(s.PublicProcs))
	for _, sig := range s.PublicProcs {
		name := normName(sig.Name)
		procs.add(name, procKey(sig.ReturnType, sig.Params))
		if _, ok := returns[name]; !ok {
			returns[name] = sig.ReturnType
		}
	}
	for _, pub := range s.EventPublishers {
		name := normName(pub.Name)
		events.add(name, eventKey(pub, returns[name]))
	}

	options := make(map[string][]string, len(s.FieldOptions))
	for name, vals := range s.FieldOptions {
		options[normName(name)] = lowerAll(vals)
	}
	if s.Schema != nil {
		for _, f := range s.Schema.FieldDefs {
			if f == nil {
				continue
			}
			name := normName(f.Name)
			fields.add(name, fmt.Sprintf("%d|%q|%q|%q|%t", f.ID, typeKey(f.DataType), options[name], fieldClassKey(f.FieldClass), f.Enabled))
		}
	}

	return surface{procs: procs.flatten(), events: events.flatten(), fields: fields.flatten()}
}

// multi collects every declaration under one name, so duplicate names in a
// malformed export still take part in the comparison.
type multi map[string][]string

func (m multi) add(name, key string) {
	m[name] = append(m[name], key)
}

func (m multi) flatten() map[string]string {
	out := make(map[string]string, len(m))
	for name, keys := range m {
		sort.Strings(keys)
		out[name] = strings.Join(keys, "\n")
	}
	return out
}

func appendDiff(out []Element, kind string, before, after map[string]string) []Element {
	for name, bv := range before {
		if av, ok := after[name]; !ok || av != bv {
			out = append(out, Element{Kind: kind, Name: name})
		}
	}
	for name := range after {
		if _, ok := before[name]; !ok {
			out = append(out, Element{Kind: kind, Name: name})
		}
	}
	return out
}

// procKey is the public signature of a procedure. Parameter names do not take
// part, because callers bind procedure arguments by position.
func procKey(ret string, params []objectfile.ParamSignature) string {
	return fmt.Sprintf("%q(%s)", typeKey(ret), paramsKey(params, false))
}

// eventKey is the contract of an event publisher: kind, visibility, return
// type and parameter names (CAL072 matches subscriber parameters by name).
// LOCAL publishers are absent from PublicProcs, so ret is only a fallback.
func eventKey(pub objectfile.EventPublisherInfo, ret string) string {
	if pub.ReturnType != "" {
		ret = pub.ReturnType
	}
	return fmt.Sprintf("%q|%t|%q(%s)", pub.Kind, pub.IsLocal, typeKey(ret), paramsKey(pub.Params, true))
}

// fieldClassKey normalizes FieldClass. The parser defaults to "Normal", so an
// omitted FieldClass and an explicit Normal compare equal.
func fieldClassKey(class string) string {
	c := strings.ToLower(strings.TrimSpace(class))
	if c == "" {
		return "normal"
	}
	return c
}

func paramsKey(params []objectfile.ParamSignature, withNames bool) string {
	parts := make([]string, 0, len(params))
	for _, p := range params {
		part := fmt.Sprintf("%t:%q", p.IsVar, typeKey(p.TypeText))
		if withNames {
			part = fmt.Sprintf("%q:%s", normName(p.Name), part)
		}
		parts = append(parts, part)
	}
	return strings.Join(parts, ",")
}

// typeKey normalizes a declared type. Letter case and whitespace outside quoted
// identifiers are not significant; whitespace inside quotes is.
func typeKey(s string) string {
	var b strings.Builder
	quoted := false
	for _, r := range s {
		if r == '"' {
			quoted = !quoted
		} else if !quoted && unicode.IsSpace(r) {
			continue
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}

// normName returns the lower-cased identifier without delimiter quotes, the
// same form as semantic.Symbol.Lower.
func normName(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		s = strings.ReplaceAll(s[1:len(s)-1], `""`, `"`)
	}
	return strings.ToLower(s)
}

func lowerAll(vals []string) []string {
	out := make([]string, len(vals))
	for i, v := range vals {
		out[i] = strings.ToLower(v)
	}
	return out
}
