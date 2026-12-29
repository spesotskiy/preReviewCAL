package impact

import (
	"context"
	"maps"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"prereviewcal/internal/config"
	"prereviewcal/internal/objectfile"
	"prereviewcal/internal/rules"
	"prereviewcal/internal/semantic"
	"prereviewcal/internal/workspace"
)

// Versions holds the two sides of the Git selection for one project.
// Files are keyed by path. Comparison uses OBJECT headers so that a move
// without declaration changes has no impact.
type Versions struct {
	Before, After map[string][]byte
}

type Selection struct {
	Index      *objectfile.WorkspaceIndex
	Elements   int
	Dependents []string
}

type targets struct {
	byObject       map[workspace.ObjectKey]map[Element]bool
	fields, events bool
}

func (t targets) matches(typ string, id int, kind, name string) bool {
	key := workspace.ObjectKey{Type: workspace.CanonicalObjectType(typ), ID: id}
	return t.byObject[key][Element{Kind: kind, Name: normName(name)}]
}

func (t targets) references(obj *objectfile.ObjectFile, idx *objectfile.WorkspaceIndex) bool {
	if (t.fields || t.events) && rules.ReferencesMetadata(obj, idx, t.matches) {
		return true
	}
	model := semantic.Bind(obj, idx)
	var owners map[int]int
	if t.fields {
		owners = rules.RecordArgumentOwners(model)
	}
	for _, ref := range model.References {
		if table := owners[ref.Start]; table != 0 {
			if t.matches("Table", table, kindField, ref.Lower) {
				return true
			}
			continue
		}
		sym := ref.Symbol
		if sym == nil || !sym.IsExternal || sym.Owner == nil {
			continue
		}
		switch sym.Kind {
		case semantic.SymProcedure:
			// A public publisher is also callable as a procedure.
			if t.matches(sym.Owner.ObjectType, sym.Owner.TableID, kindProcedure, sym.Lower) ||
				t.matches(sym.Owner.ObjectType, sym.Owner.TableID, kindEvent, sym.Lower) {
				return true
			}
		case semantic.SymField:
			if t.matches(sym.Owner.ObjectType, sym.Owner.TableID, kindField, sym.Lower) {
				return true
			}
		}
	}
	return false
}

// prefilterNeedles returns the textual forms in which an element name can
// occur in a dependent: the bare name, a double-quoted identifier, and a
// single-quoted attribute argument. An empty name yields nothing, because an
// empty needle would match every file.
func prefilterNeedles(name string) []string {
	if name == "" {
		return nil
	}
	return []string{
		name,
		strings.ReplaceAll(name, `"`, `""`),
		strings.ReplaceAll(name, "'", "''"),
	}
}

// versionIndex installs only the selected side of the diff over the common
// inventory. In particular a deleted declaration must not leak into After.
func versionIndex(ctx context.Context, naming config.FileNamingConfig, files map[string][]byte, common []objectfile.SchemaSource) (*objectfile.WorkspaceIndex, map[workspace.ObjectKey]*objectfile.ObjectSymbols, error) {
	symbols := make(map[workspace.ObjectKey]*objectfile.ObjectSymbols)
	sources := make([]objectfile.SchemaSource, 0, len(files)+len(common))
	for _, path := range slices.Sorted(maps.Keys(files)) {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		raw := files[path]
		head, _ := objectfile.SplitRawLayoutTail(raw)
		obj, err := objectfile.Parse(head)
		// Syntax diagnostics still run on the original input.
		if err != nil || obj.ObjectID <= 0 {
			continue
		}
		key := workspace.ObjectKey{Type: workspace.CanonicalObjectType(obj.ObjectType), ID: obj.ObjectID}
		if _, ok := symbols[key]; !ok {
			symbols[key] = objectfile.ExtractObjectSymbols(obj)
		}
		sources = append(sources, objectfile.SchemaSource{
			ObjectType: key.Type, ID: key.ID, Name: obj.ObjectName, Path: path,
			Read: func() ([]byte, error) { return raw, nil },
		})
	}
	idx, err := objectfile.PrepareWorkspaceIndex(naming, nil, append(sources, common...))
	return idx, symbols, err
}

// Select searches unchanged workspace entries once, regardless of the number
// of modified declarations. A textual hit alone never selects a dependent.
// Entries must exclude both sides of the Git selection.
func (v Versions) Select(ctx context.Context, naming config.FileNamingConfig, entries []*workspace.Entry) (Selection, error) {
	common := make([]objectfile.SchemaSource, 0, len(entries))
	for _, e := range entries {
		common = append(common, objectfile.SchemaSource{
			ObjectType: e.Key.Type, ID: e.Key.ID, Name: e.Symbols.ObjectName, Path: e.Path,
			Read: func() ([]byte, error) { return e.Raw, nil },
		})
	}
	old, before, err := versionIndex(ctx, naming, v.Before, common)
	if err != nil {
		return Selection{}, err
	}
	current, after, err := versionIndex(ctx, naming, v.After, common)
	if err != nil {
		return Selection{}, err
	}
	result := Selection{Index: current}
	hasBase := len(before) != 0
	changed := targets{byObject: make(map[workspace.ObjectKey]map[Element]bool)}
	names := make(map[string]bool)
	for key := range after {
		if _, ok := before[key]; !ok {
			before[key] = nil
		}
	}
	for key, prev := range before {
		for _, elem := range Changed(prev, after[key]) {
			if changed.byObject[key] == nil {
				changed.byObject[key] = make(map[Element]bool)
			}
			changed.byObject[key][elem] = true
			changed.fields = changed.fields || elem.Kind == kindField
			changed.events = changed.events || elem.Kind == kindEvent
			for _, needle := range prefilterNeedles(elem.Name) {
				names[needle] = true
			}
			result.Elements++
		}
	}
	if result.Elements == 0 {
		return result, ctx.Err()
	}
	// The indexes and input buffers are immutable. Limit concurrent binds to
	// keep peak memory bounded on large reports and shared language servers.
	matches := make([]bool, len(entries))
	var next atomic.Int64
	var wg sync.WaitGroup
	for range min(len(entries), runtime.GOMAXPROCS(0), 4) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for ctx.Err() == nil {
				i := int(next.Add(1) - 1)
				if i >= len(entries) {
					return
				}
				head, _ := objectfile.SplitRawLayoutTail(entries[i].Raw)
				lower := strings.ToLower(string(head))
				for name := range names {
					if !strings.Contains(lower, name) {
						continue
					}
					obj, err := objectfile.Parse(head)
					// Resolve removed/renamed members against the old interface. Only
					// the current index is used to produce diagnostics.
					matches[i] = err == nil && (changed.references(obj, current) || hasBase && changed.references(obj, old))
					break
				}
			}
		}()
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return Selection{}, err
	}
	for i, matched := range matches {
		if matched {
			result.Dependents = append(result.Dependents, entries[i].Path)
		}
	}
	slices.Sort(result.Dependents)
	return result, nil
}
