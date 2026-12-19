package semantic

import (
	"prereviewcal/internal/cal"
	"prereviewcal/internal/objectfile"
)

// VariableUses is a per-pass, demand-driven view of one immutable object.
// CAL001 and CAL002 can share name sets in analyze mode. A changed buffer
// starts a new view. Skipped bodies never need full expression binding.
type VariableUses struct {
	obj    *objectfile.ObjectFile
	bodies map[[2]int]map[string]bool
}

func NewVariableUses(obj *objectfile.ObjectFile) *VariableUses {
	return &VariableUses{obj: obj, bodies: make(map[[2]int]map[string]bool)}
}

// Body returns a read-only set of unqualified names in [start, end).
func (v *VariableUses) Body(start, end int) map[string]bool {
	key := [2]int{start, end}
	if refs, ok := v.bodies[key]; ok {
		return refs
	}
	refs := UnqualifiedRefs(v.obj.Raw[start:end])
	v.bodies[key] = refs
	return refs
}

// AddGlobals conservatively retains unqualified names unless a declaration
// in the current procedure or trigger shadows them.
func (v *VariableUses) AddGlobals(used map[string]bool, start, end int, params []*cal.VarDecl, ret *cal.VarDecl, locals *cal.VarSection) {
	scope := NewLocalScope(params, ret, locals, nil)
	for name := range v.Body(start, end) {
		if scope.LookupLocal(name) == nil {
			used[name] = true
		}
	}
}
