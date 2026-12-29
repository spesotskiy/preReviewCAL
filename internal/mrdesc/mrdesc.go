// Package mrdesc analyzes Git diffs of Dynamics NAV 2017 C/AL objects and
// produces concise Markdown Merge Request descriptions (Variant A) with
// public interface change annotations.
package mrdesc

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"prereviewcal/internal/cal"
	"prereviewcal/internal/impact"
	"prereviewcal/internal/objectfile"
)

// ChangeStatus describes how a file changed between base and head.
type ChangeStatus string

const (
	StatusAdded    ChangeStatus = "added"
	StatusModified ChangeStatus = "modified"
	StatusDeleted  ChangeStatus = "deleted"
	StatusRenamed  ChangeStatus = "renamed"
)

// Values of ItemChange.Action.
const (
	actionAdded    = "added"
	actionRemoved  = "removed"
	actionModified = "modified"
)

// ChangeEntry is one file changed between base and head.
type ChangeEntry struct {
	Status  ChangeStatus
	OldPath string
	NewPath string
	Before  []byte
	After   []byte
}

// ItemChange describes a single added, removed, or modified element inside a C/AL object.
type ItemChange struct {
	Action              string // "added", "removed", "modified"
	Label               string // formatted identifier, e.g. `50100 "Skip Credit Check"` (`Boolean`)
	Detail              string // optional short extra context, e.g. trigger name or target event
	PublicInterface     bool   // true when part of public interface (impact.Changed)
	PublicSignatureDiff bool   // true when existing public procedure/event signature changed
}

// ObjectSummary holds the structured changes extracted for one C/AL object.
type ObjectSummary struct {
	ObjectType  string
	ObjectID    int
	ObjectName  string
	OldName     string
	Path        string
	Status      ChangeStatus
	Fields      []ItemChange
	Keys        []ItemChange
	Procedures  []ItemChange
	Events      []ItemChange
	Triggers    []ItemChange
	Controls    []ItemChange
	Actions     []ItemChange
	Dataset     []ItemChange
	Labels      []ItemChange
	Elements    []ItemChange
	Globals     []ItemChange
	RDLChanged  bool
	ReqPageDiff bool
	OtherSecs   []string
	PublicCount int
}

// OtherFileSummary describes a non-C/AL file changed in the branch.
type OtherFileSummary struct {
	Status  ChangeStatus
	OldPath string
	NewPath string
}

// Summary is the complete structured MR change summary.
type Summary struct {
	Objects    []ObjectSummary
	OtherFiles []OtherFileSummary
}

// Build analyzes a list of changed files and returns a sorted Summary.
func Build(entries []ChangeEntry) Summary {
	var out Summary
	for _, e := range entries {
		obj, ok := analyzeEntry(e)
		if ok {
			out.Objects = append(out.Objects, obj)
		} else {
			out.OtherFiles = append(out.OtherFiles, OtherFileSummary{
				Status:  e.Status,
				OldPath: e.OldPath,
				NewPath: e.NewPath,
			})
		}
	}
	sort.Slice(out.Objects, func(i, j int) bool {
		a, b := out.Objects[i], out.Objects[j]
		oa, ob := objectTypeOrder(a.ObjectType), objectTypeOrder(b.ObjectType)
		if oa != ob {
			return oa < ob
		}
		if a.ObjectID != b.ObjectID {
			return a.ObjectID < b.ObjectID
		}
		if a.ObjectName != b.ObjectName {
			return a.ObjectName < b.ObjectName
		}
		return a.Path < b.Path
	})
	sort.Slice(out.OtherFiles, func(i, j int) bool {
		pa := out.OtherFiles[i].NewPath
		if pa == "" {
			pa = out.OtherFiles[i].OldPath
		}
		pb := out.OtherFiles[j].NewPath
		if pb == "" {
			pb = out.OtherFiles[j].OldPath
		}
		return pa < pb
	})
	return out
}

func objectTypeOrder(t string) int {
	switch strings.ToLower(t) {
	case "table":
		return 1
	case "codeunit":
		return 2
	case "page":
		return 3
	case "report":
		return 4
	case "xmlport":
		return 5
	case "query":
		return 6
	case "menusuite":
		return 7
	case "form":
		return 8
	case "dataport":
		return 9
	default:
		return 99
	}
}

func parseObjectBytes(data []byte) *objectfile.ObjectFile {
	if len(data) == 0 {
		return nil
	}
	obj, err := objectfile.Parse(data)
	if err != nil || obj == nil || obj.ObjectType == "" {
		return nil
	}
	return obj
}

func analyzeEntry(e ChangeEntry) (ObjectSummary, bool) {
	beforeObj := parseObjectBytes(e.Before)
	afterObj := parseObjectBytes(e.After)
	if beforeObj == nil && afterObj == nil {
		return ObjectSummary{}, false
	}

	primary := afterObj
	if primary == nil {
		primary = beforeObj
	}
	path := e.NewPath
	if path == "" {
		path = e.OldPath
	}

	status := e.Status
	if status == "" {
		switch {
		case beforeObj == nil:
			status = StatusAdded
		case afterObj == nil:
			status = StatusDeleted
		default:
			status = StatusModified
		}
	}

	res := ObjectSummary{
		ObjectType: primary.ObjectType,
		ObjectID:   primary.ObjectID,
		ObjectName: primary.ObjectName,
		Path:       path,
		Status:     status,
	}
	if beforeObj != nil && afterObj != nil && beforeObj.ObjectName != afterObj.ObjectName {
		res.OldName = beforeObj.ObjectName
	}

	beforeSym := objectfile.ExtractObjectSymbols(beforeObj)
	afterSym := objectfile.ExtractObjectSymbols(afterObj)
	pubChanged := impactMap(impact.Changed(beforeSym, afterSym))

	res.Fields = diffFields(beforeObj, afterObj, beforeSym, afterSym, pubChanged["field"])
	res.Keys = diffKeys(beforeSym, afterSym)
	res.Procedures, res.Events = diffCodeProcsAndEvents(beforeObj, afterObj, beforeSym, afterSym, pubChanged["procedure"], pubChanged["event"])
	res.Triggers = diffObjectTriggers(beforeObj, afterObj)
	if strings.EqualFold(primary.ObjectType, "Page") {
		res.Controls = diffPageControls(beforeObj, afterObj)
		res.Actions = diffPageActions(beforeObj, afterObj)
	}
	if strings.EqualFold(primary.ObjectType, "Report") {
		res.Dataset = diffReportDataset(beforeObj, afterObj)
		res.Labels = diffReportLabels(beforeObj, afterObj)
		res.RDLChanged = sectionChanged(beforeObj, afterObj, "RDLDATA")
		res.ReqPageDiff = sectionChanged(beforeObj, afterObj, "REQUESTPAGE")
	}
	if strings.EqualFold(primary.ObjectType, "XMLport") {
		res.Elements = diffXMLportElements(beforeObj, afterObj)
	}
	res.Globals = diffGlobalVars(beforeObj, afterObj)

	// If no granular changes were extracted for a modified object, record which sections changed.
	if !res.hasDetails() && beforeObj != nil && afterObj != nil {
		res.OtherSecs = diffChangedSectionNames(beforeObj, afterObj)
	}

	res.PublicCount = countPublicItems(res)
	return res, true
}

func (o ObjectSummary) hasDetails() bool {
	return len(o.Fields) > 0 || len(o.Keys) > 0 || len(o.Procedures) > 0 ||
		len(o.Events) > 0 || len(o.Triggers) > 0 || len(o.Controls) > 0 ||
		len(o.Actions) > 0 || len(o.Dataset) > 0 || len(o.Labels) > 0 ||
		len(o.Elements) > 0 || len(o.Globals) > 0 || o.RDLChanged || o.ReqPageDiff
}

func countPublicItems(o ObjectSummary) int {
	n := 0
	for _, list := range [][]ItemChange{o.Fields, o.Procedures, o.Events} {
		for _, it := range list {
			if it.PublicInterface || it.PublicSignatureDiff {
				n++
			}
		}
	}
	return n
}

func impactMap(elems []impact.Element) map[string]map[string]bool {
	m := map[string]map[string]bool{
		"procedure": {},
		"field":     {},
		"event":     {},
	}
	for _, el := range elems {
		if m[el.Kind] == nil {
			m[el.Kind] = map[string]bool{}
		}
		m[el.Kind][el.Name] = true
	}
	return m
}

func normIdent(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		s = strings.ReplaceAll(s[1:len(s)-1], `""`, `"`)
	}
	return strings.ToLower(s)
}

// codeSpan wraps s in a Markdown code span.
func codeSpan(s string) string {
	return "`" + s + "`"
}

// orderedMap holds values by key and remembers the order in which keys were first seen.
type orderedMap[K comparable, V any] struct {
	vals  map[K]V
	order []K
}

// put stores v under k. A later put for the same key replaces the value and keeps the key's position.
func (m *orderedMap[K, V]) put(k K, v V) {
	if m.vals == nil {
		m.vals = make(map[K]V)
	}
	if _, ok := m.vals[k]; !ok {
		m.order = append(m.order, k)
	}
	m.vals[k] = v
}

// indexBy builds an orderedMap from items, keyed by key(item).
func indexBy[K comparable, V any](items []V, key func(V) K) orderedMap[K, V] {
	var m orderedMap[K, V]
	for _, it := range items {
		m.put(key(it), it)
	}
	return m
}

// mergeKeyOrder returns the keys of first in their order, followed by the keys
// that exist only in second, in their order.
func mergeKeyOrder[K comparable, V any](first, second orderedMap[K, V]) []K {
	keys := append([]K(nil), first.order...)
	for _, k := range second.order {
		if _, ok := first.vals[k]; !ok {
			keys = append(keys, k)
		}
	}
	return keys
}

// sortedKeyUnion returns the keys of both maps in ascending order.
func sortedKeyUnion[K cmp.Ordered, V any](first, second orderedMap[K, V]) []K {
	keys := mergeKeyOrder(first, second)
	slices.Sort(keys)
	return keys
}

// change is one key-level difference between two sides of a comparison.
type change[K comparable, V any] struct {
	action string // actionAdded, actionRemoved or actionModified
	key    K
	before V // zero for actionAdded
	after  V // zero for actionRemoved
}

// current returns the value that describes the element in the report: the
// before value for removed elements and the after value otherwise.
func (c change[K, V]) current() V {
	if c.action == actionRemoved {
		return c.before
	}
	return c.after
}

// diffMap reports how the keys differ between before and after, visiting keys in
// the given order. A key present on one side only is added or removed. A key
// present on both sides is modified when changed reports true; a nil changed
// means that keys present on both sides never count as modified.
func diffMap[K comparable, V any](keys []K, before, after orderedMap[K, V], changed func(b, a V) bool) []change[K, V] {
	var out []change[K, V]
	for _, k := range keys {
		b, hasB := before.vals[k]
		a, hasA := after.vals[k]
		switch {
		case !hasB && hasA:
			out = append(out, change[K, V]{action: actionAdded, key: k, after: a})
		case hasB && !hasA:
			out = append(out, change[K, V]{action: actionRemoved, key: k, before: b})
		case hasB && hasA && changed != nil && changed(b, a):
			out = append(out, change[K, V]{action: actionModified, key: k, before: b, after: a})
		}
	}
	return out
}

// diffItems turns the key-level differences into ItemChanges labelled by label.
func diffItems[K comparable, V any](keys []K, before, after orderedMap[K, V], label func(V) string, changed func(b, a V) bool) []ItemChange {
	var out []ItemChange
	for _, c := range diffMap(keys, before, after, changed) {
		out = append(out, ItemChange{Action: c.action, Label: label(c.current())})
	}
	return out
}

func identityLabel(s string) string {
	return s
}

func tableFields(obj *objectfile.ObjectFile) []objectfile.TableField {
	if obj == nil {
		return nil
	}
	return obj.TableFields
}

func formatFieldLabel(f objectfile.TableField) string {
	name := f.Name
	if strings.ContainsAny(name, " -./") {
		name = `"` + name + `"`
	}
	if f.DataType != "" {
		return fmt.Sprintf("`%d %s` (`%s`)", f.ID, name, f.DataType)
	}
	return fmt.Sprintf("`%d %s`", f.ID, name)
}

// fieldTriggerDiffs maps a field ID to the sorted names of its triggers that were added, removed or changed.
func fieldTriggerDiffs(beforeObj, afterObj *objectfile.ObjectFile) map[string][]string {
	before := fieldTriggers(beforeObj)
	after := fieldTriggers(afterObj)
	sets := make(map[string]map[string]bool)
	changed := func(b, a string) bool { return b != a }
	for _, c := range diffMap(mergeKeyOrder(after, before), before, after, changed) {
		// Format: FIELDS:<id>:<triggerName>
		parts := strings.Split(c.key, ":")
		if len(parts) < 3 {
			continue
		}
		fid, tname := parts[1], parts[len(parts)-1]
		if sets[fid] == nil {
			sets[fid] = make(map[string]bool)
		}
		sets[fid][tname] = true
	}
	out := make(map[string][]string, len(sets))
	for fid, set := range sets {
		names := make([]string, 0, len(set))
		for n := range set {
			names = append(names, n)
		}
		sort.Strings(names)
		out[fid] = names
	}
	return out
}

// fieldTriggers returns the normalized text of the FIELDS triggers of obj, keyed by owner key.
func fieldTriggers(obj *objectfile.ObjectFile) orderedMap[string, string] {
	var m orderedMap[string, string]
	if obj == nil {
		return m
	}
	for _, tr := range obj.Triggers {
		if strings.HasPrefix(tr.OwnerKey, "FIELDS:") {
			m.put(tr.OwnerKey, normalizeCodeText(tr.Raw))
		}
	}
	return m
}

// fieldMetaChanged reports whether a field's declaration, option values or table relation changed.
func fieldMetaChanged(bf, af objectfile.TableField, beforeSym, afterSym *objectfile.ObjectSymbols) bool {
	return bf.Name != af.Name ||
		!strings.EqualFold(bf.DataType, af.DataType) ||
		!strings.EqualFold(bf.FieldClass, af.FieldClass) ||
		bf.Enabled != af.Enabled ||
		!equalStringSlicesFold(beforeSym.FieldOptionValues(bf.Name), afterSym.FieldOptionValues(af.Name)) ||
		tableRelationKey(bf.TableRelation) != tableRelationKey(af.TableRelation)
}

func formatTriggerNames(names []string) string {
	quoted := make([]string, len(names))
	for i, n := range names {
		quoted[i] = codeSpan(n)
	}
	return strings.Join(quoted, ", ")
}

func diffFields(beforeObj, afterObj *objectfile.ObjectFile, beforeSym, afterSym *objectfile.ObjectSymbols, pubFields map[string]bool) []ItemChange {
	before := indexBy(tableFields(beforeObj), func(f objectfile.TableField) int { return f.ID })
	after := indexBy(tableFields(afterObj), func(f objectfile.TableField) int { return f.ID })
	trigDiffs := fieldTriggerDiffs(beforeObj, afterObj)
	publicField := func(bf, af objectfile.TableField) bool {
		return pubFields[normIdent(af.Name)] || pubFields[normIdent(bf.Name)]
	}
	changed := func(bf, af objectfile.TableField) bool {
		return fieldMetaChanged(bf, af, beforeSym, afterSym) ||
			len(trigDiffs[strconv.Itoa(af.ID)]) > 0 || publicField(bf, af)
	}

	var out []ItemChange
	for _, c := range diffMap(sortedKeyUnion(before, after), before, after, changed) {
		f := c.current()
		item := ItemChange{Action: c.action, Label: formatFieldLabel(f), PublicInterface: pubFields[normIdent(f.Name)]}
		if c.action == actionModified {
			item.PublicInterface = publicField(c.before, c.after)
			item.Detail = formatTriggerNames(trigDiffs[strconv.Itoa(f.ID)])
		}
		out = append(out, item)
	}
	return out
}

func tableRelationKey(tr *objectfile.TableRelation) string {
	if tr == nil {
		return ""
	}
	return normalizeCodeText(tr.Raw)
}

func equalStringSlicesFold(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !strings.EqualFold(a[i], b[i]) {
			return false
		}
	}
	return true
}

func formatKeyFields(fields []string) string {
	quoted := make([]string, len(fields))
	for i, f := range fields {
		if strings.ContainsAny(f, " -./") && !strings.HasPrefix(f, `"`) {
			quoted[i] = `"` + f + `"`
		} else {
			quoted[i] = f
		}
	}
	return "`" + strings.Join(quoted, ",") + "`"
}

func keyIdentity(k objectfile.TableKeyInfo) string {
	parts := make([]string, len(k.Fields))
	for i, f := range k.Fields {
		parts[i] = normIdent(f)
	}
	return strings.Join(parts, ",")
}

func diffKeys(beforeSym, afterSym *objectfile.ObjectSymbols) []ItemChange {
	before := indexBy(symbolKeys(beforeSym), keyIdentity)
	after := indexBy(symbolKeys(afterSym), keyIdentity)
	changed := func(b, a objectfile.TableKeyInfo) bool {
		return b.Enabled != a.Enabled || b.Clustered != a.Clustered || b.MaintainSQLIndex != a.MaintainSQLIndex
	}
	label := func(k objectfile.TableKeyInfo) string { return formatKeyFields(k.Fields) }
	return diffItems(mergeKeyOrder(before, after), before, after, label, changed)
}

func symbolKeys(sym *objectfile.ObjectSymbols) []objectfile.TableKeyInfo {
	if sym == nil {
		return nil
	}
	return sym.Keys
}

type procSnapshot struct {
	decl     *cal.ProcDecl
	normText string
	isEvent  bool
	evKind   string
	subInfo  *objectfile.EventSubscriberInfo
}

func collectProcs(obj *objectfile.ObjectFile, sym *objectfile.ObjectSymbols) orderedMap[string, procSnapshot] {
	var m orderedMap[string, procSnapshot]
	if obj == nil || obj.Code == nil {
		return m
	}
	cs := obj.CodeSection()
	if cs == nil {
		return m
	}
	subs := make(map[string]objectfile.EventSubscriberInfo)
	pubs := make(map[string]objectfile.EventPublisherInfo)
	if sym != nil {
		for _, s := range sym.EventSubscribers {
			subs[normIdent(s.Name)] = s
		}
		for _, p := range sym.EventPublishers {
			pubs[normIdent(p.Name)] = p
		}
	}
	for _, p := range cs.Procedures {
		key := normIdent(p.Name)
		raw := ""
		if p.StartOffset >= 0 && p.EndOffset <= len(obj.Code.Raw) && p.StartOffset <= p.EndOffset {
			raw = obj.Code.Raw[p.StartOffset:p.EndOffset]
		}
		snap := procSnapshot{
			decl:     p,
			normText: normalizeCodeText(raw),
		}
		if pub, ok := pubs[key]; ok {
			snap.isEvent = true
			snap.evKind = pub.Kind
		} else if p.IsEventPublisher() {
			snap.isEvent = true
			snap.evKind = "Integration"
		}
		if sub, ok := subs[key]; ok {
			snap.isEvent = true
			subCopy := sub
			snap.subInfo = &subCopy
		} else if p.IsEventSubscriber() {
			snap.isEvent = true
		}
		m.put(key, snap)
	}
	return m
}

func formatProcLabel(p *cal.ProcDecl) string {
	name := p.Name
	if p.IsLocal {
		return fmt.Sprintf("`LOCAL %s`", name)
	}
	return fmt.Sprintf("`%s`", name)
}

func formatEventLabel(snap procSnapshot) string {
	if snap.subInfo != nil {
		target := strings.TrimSpace(snap.subInfo.TargetType + " " + snap.subInfo.TargetID)
		if target != "" {
			return fmt.Sprintf("`[EventSubscriber] %s` (%s)", snap.decl.Name, target)
		}
		return fmt.Sprintf("`[EventSubscriber] %s`", snap.decl.Name)
	}
	if snap.decl.IsEventSubscriber() {
		return fmt.Sprintf("`[EventSubscriber] %s`", snap.decl.Name)
	}
	tag := "[IntegrationEvent]"
	if strings.EqualFold(snap.evKind, "Business") {
		tag = "[BusinessEvent]"
	}
	return fmt.Sprintf("`%s %s`", tag, snap.decl.Name)
}

func diffCodeProcsAndEvents(beforeObj, afterObj *objectfile.ObjectFile, beforeSym, afterSym *objectfile.ObjectSymbols, pubProcs, pubEvents map[string]bool) (procs, events []ItemChange) {
	before := collectProcs(beforeObj, beforeSym)
	after := collectProcs(afterObj, afterSym)
	changed := func(b, a procSnapshot) bool { return b.normText != a.normText }
	for _, c := range diffMap(mergeKeyOrder(after, before), before, after, changed) {
		snap := c.current()
		isEv := c.before.isEvent || c.after.isEvent
		label := formatProcLabel(snap.decl)
		pub := pubProcs[c.key]
		if isEv {
			label = formatEventLabel(snap)
			pub = pubEvents[c.key]
		}
		item := ItemChange{Action: c.action, Label: label}
		if c.action == actionModified {
			item.PublicSignatureDiff = pub
		} else {
			item.PublicInterface = pub
		}
		if isEv {
			events = append(events, item)
		} else {
			procs = append(procs, item)
		}
	}
	return procs, events
}

// triggersWhere indexes the triggers of obj that satisfy keep by owner key.
func triggersWhere(obj *objectfile.ObjectFile, keep func(objectfile.TriggerBlock) bool) orderedMap[string, objectfile.TriggerBlock] {
	var m orderedMap[string, objectfile.TriggerBlock]
	if obj == nil {
		return m
	}
	for _, tr := range obj.Triggers {
		if keep(tr) {
			m.put(tr.OwnerKey, tr)
		}
	}
	return m
}

func triggerName(tr objectfile.TriggerBlock) string {
	return codeSpan(tr.Name)
}

func triggerChanged(b, a objectfile.TriggerBlock) bool {
	return normalizeCodeText(b.Raw) != normalizeCodeText(a.Raw)
}

// objectTriggers returns the triggers reported at object level. Field triggers
// are reported under Fields, and Page control and action triggers under Controls and Actions.
func objectTriggers(obj *objectfile.ObjectFile) orderedMap[string, objectfile.TriggerBlock] {
	isPage := obj != nil && strings.EqualFold(obj.ObjectType, "Page")
	return triggersWhere(obj, func(tr objectfile.TriggerBlock) bool {
		if strings.HasPrefix(tr.OwnerKey, "FIELDS:") {
			return false
		}
		return !(isPage && (strings.HasPrefix(tr.OwnerKey, "CONTROLS:") || strings.HasPrefix(tr.OwnerKey, "ACTIONS:")))
	})
}

func diffObjectTriggers(beforeObj, afterObj *objectfile.ObjectFile) []ItemChange {
	before := objectTriggers(beforeObj)
	after := objectTriggers(afterObj)
	return diffItems(mergeKeyOrder(after, before), before, after, triggerName, triggerChanged)
}

func pageControls(obj *objectfile.ObjectFile) orderedMap[string, objectfile.PageControlDecl] {
	return indexBy(objectfile.ExtractPageControls(obj), func(c objectfile.PageControlDecl) string {
		return normIdent(c.Name)
	})
}

func diffPageControls(beforeObj, afterObj *objectfile.ObjectFile) []ItemChange {
	before := pageControls(beforeObj)
	after := pageControls(afterObj)
	changed := func(b, a objectfile.PageControlDecl) bool {
		return !strings.EqualFold(b.ControlType, a.ControlType) || b.PagePartID != a.PagePartID
	}
	label := func(c objectfile.PageControlDecl) string { return codeSpan(c.Name) }
	out := diffItems(mergeKeyOrder(after, before), before, after, label, changed)
	// Changed triggers inside CONTROLS are listed only when no control itself changed.
	if len(out) == 0 {
		out = diffSectionTriggers(beforeObj, afterObj, "CONTROLS:")
	}
	return out
}

var actionNamePropRE = regexp.MustCompile(`(?i)\bName\s*=\s*([^;}\r\n]+)`)

func extractActionNames(obj *objectfile.ObjectFile) orderedMap[string, string] {
	var m orderedMap[string, string]
	if obj == nil {
		return m
	}
	sec, ok := findSection(obj, "PROPERTIES")
	if !ok {
		return m
	}
	body := obj.Raw[sec.BodyStart:sec.BodyEnd]
	idx := strings.Index(strings.ToUpper(body), "ACTIONLIST=ACTIONS")
	if idx < 0 {
		return m
	}
	for _, match := range actionNamePropRE.FindAllStringSubmatch(body[idx:], -1) {
		name := strings.TrimSpace(match[1])
		if name != "" {
			m.put(normIdent(name), name)
		}
	}
	return m
}

func diffPageActions(beforeObj, afterObj *objectfile.ObjectFile) []ItemChange {
	before := extractActionNames(beforeObj)
	after := extractActionNames(afterObj)
	out := diffItems(sortedKeyUnion(before, after), before, after, codeSpan, nil)
	return append(out, diffSectionTriggers(beforeObj, afterObj, "ACTIONS:")...)
}

func diffSectionTriggers(beforeObj, afterObj *objectfile.ObjectFile, ownerPrefix string) []ItemChange {
	hasPrefix := func(tr objectfile.TriggerBlock) bool { return strings.HasPrefix(tr.OwnerKey, ownerPrefix) }
	before := triggersWhere(beforeObj, hasPrefix)
	after := triggersWhere(afterObj, hasPrefix)
	return diffItems(sortedKeyUnion(before, after), before, after, triggerName, triggerChanged)
}

var datasetRowRE = regexp.MustCompile(`(?m)^\s*\{\s*\d+\s*;\s*\d*\s*;\s*(DataItem|Column)\s*;\s*([^;}\r\n]+)`)

func extractDatasetItems(obj *objectfile.ObjectFile) orderedMap[string, string] {
	var m orderedMap[string, string]
	if obj == nil {
		return m
	}
	sec, ok := findSection(obj, "DATASET")
	if !ok {
		return m
	}
	body := obj.Raw[sec.BodyStart:sec.BodyEnd]
	for _, match := range datasetRowRE.FindAllStringSubmatch(body, -1) {
		kind := match[1]
		name := strings.TrimSpace(match[2])
		if name == "" {
			continue
		}
		m.put(strings.ToLower(kind)+":"+normIdent(name), fmt.Sprintf("`%s` (%s)", name, kind))
	}
	return m
}

func diffReportDataset(beforeObj, afterObj *objectfile.ObjectFile) []ItemChange {
	before := extractDatasetItems(beforeObj)
	after := extractDatasetItems(afterObj)
	return diffItems(mergeKeyOrder(after, before), before, after, identityLabel, nil)
}

func diffReportLabels(beforeObj, afterObj *objectfile.ObjectFile) []ItemChange {
	before := indexBy(objectfile.ExtractReportLabels(beforeObj), normIdent)
	after := indexBy(objectfile.ExtractReportLabels(afterObj), normIdent)
	return diffItems(sortedKeyUnion(before, after), before, after, codeSpan, nil)
}

func diffXMLportElements(beforeObj, afterObj *objectfile.ObjectFile) []ItemChange {
	key := func(el objectfile.XMLportElementDecl) string { return normIdent(el.Name) }
	before := indexBy(objectfile.ExtractXMLportElements(beforeObj), key)
	after := indexBy(objectfile.ExtractXMLportElements(afterObj), key)
	changed := func(b, a objectfile.XMLportElementDecl) bool {
		return !strings.EqualFold(b.SourceType, a.SourceType) || b.TableID != a.TableID
	}
	label := func(el objectfile.XMLportElementDecl) string { return codeSpan(el.Name) }
	return diffItems(mergeKeyOrder(after, before), before, after, label, changed)
}

func globalVars(obj *objectfile.ObjectFile) orderedMap[string, *cal.VarDecl] {
	var m orderedMap[string, *cal.VarDecl]
	if obj == nil || obj.Code == nil {
		return m
	}
	cs := obj.CodeSection()
	if cs == nil || cs.GlobalVars == nil {
		return m
	}
	for _, v := range cs.GlobalVars.Decls {
		m.put(normIdent(v.Name), v)
	}
	return m
}

func globalVarLabel(v *cal.VarDecl) string {
	if v.IsTextConst {
		return fmt.Sprintf("`TextConst %s`", v.Name)
	}
	return fmt.Sprintf("`%s` (`%s`)", v.Name, strings.TrimSpace(v.TypeText))
}

func diffGlobalVars(beforeObj, afterObj *objectfile.ObjectFile) []ItemChange {
	before := globalVars(beforeObj)
	after := globalVars(afterObj)
	return diffItems(mergeKeyOrder(after, before), before, after, globalVarLabel, nil)
}

func findSection(obj *objectfile.ObjectFile, name string) (objectfile.Section, bool) {
	if obj == nil {
		return objectfile.Section{}, false
	}
	for _, sec := range obj.Sections {
		if strings.EqualFold(sec.Name, name) {
			return sec, true
		}
	}
	return objectfile.Section{}, false
}

func sectionChanged(beforeObj, afterObj *objectfile.ObjectFile, name string) bool {
	bs, hasB := findSection(beforeObj, name)
	as, hasA := findSection(afterObj, name)
	if !hasB && !hasA {
		return false
	}
	if hasB != hasA {
		return true
	}
	return strings.TrimSpace(beforeObj.Raw[bs.BodyStart:bs.BodyEnd]) != strings.TrimSpace(afterObj.Raw[as.BodyStart:as.BodyEnd])
}

// sectionBodies maps the upper-cased section names of obj to their trimmed text.
func sectionBodies(obj *objectfile.ObjectFile) map[string]string {
	m := make(map[string]string, len(obj.Sections))
	for _, s := range obj.Sections {
		m[strings.ToUpper(s.Name)] = strings.TrimSpace(obj.Raw[s.BodyStart:s.BodyEnd])
	}
	return m
}

func diffChangedSectionNames(beforeObj, afterObj *objectfile.ObjectFile) []string {
	before := sectionBodies(beforeObj)
	after := sectionBodies(afterObj)
	var changed []string
	seen := make(map[string]bool)
	// Names keep the spelling of their first occurrence, before file first.
	for _, obj := range []*objectfile.ObjectFile{beforeObj, afterObj} {
		for _, s := range obj.Sections {
			key := strings.ToUpper(s.Name)
			if seen[key] {
				continue
			}
			seen[key] = true
			if before[key] != after[key] {
				changed = append(changed, s.Name)
			}
		}
	}
	// Ignore noisy OBJECT-PROPERTIES when other sections changed.
	if len(changed) > 1 {
		var filtered []string
		for _, name := range changed {
			if !strings.EqualFold(name, "OBJECT-PROPERTIES") {
				filtered = append(filtered, name)
			}
		}
		if len(filtered) > 0 {
			return filtered
		}
	}
	return changed
}

// normalizeCodeText collapses whitespace outside string literals so formatting-only
// indentation shifts do not falsely mark untouched code as changed.
func normalizeCodeText(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	inSingle := false
	inDouble := false
	prevSpace := false
	for _, r := range s {
		if r == '\'' && !inDouble {
			inSingle = !inSingle
			prevSpace = false
			b.WriteRune(r)
			continue
		}
		if r == '"' && !inSingle {
			inDouble = !inDouble
			prevSpace = false
			b.WriteRune(r)
			continue
		}
		if !inSingle && !inDouble && unicode.IsSpace(r) {
			if !prevSpace {
				b.WriteByte(' ')
				prevSpace = true
			}
			continue
		}
		prevSpace = false
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}
