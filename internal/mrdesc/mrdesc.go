// Package mrdesc analyzes Git diffs of Dynamics NAV 2017 C/AL objects and
// produces concise Markdown Merge Request descriptions (Variant A) with
// public interface change annotations.
package mrdesc

import (
	"fmt"
	"regexp"
	"sort"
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
	Action               string // "added", "removed", "modified"
	Label                string // formatted identifier, e.g. `50100 "Skip Credit Check"` (`Boolean`)
	Detail               string // optional short extra context, e.g. trigger name or target event
	PublicInterface      bool   // true when part of public interface (impact.Changed)
	PublicSignatureDiff  bool   // true when existing public procedure/event signature changed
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

func fieldTriggerDiffs(beforeObj, afterObj *objectfile.ObjectFile) map[string][]string {
	beforeTrigs := make(map[string]string)
	afterTrigs := make(map[string]string)
	if beforeObj != nil {
		for _, tr := range beforeObj.Triggers {
			if strings.HasPrefix(tr.OwnerKey, "FIELDS:") {
				beforeTrigs[tr.OwnerKey] = normalizeCodeText(tr.Raw)
			}
		}
	}
	if afterObj != nil {
		for _, tr := range afterObj.Triggers {
			if strings.HasPrefix(tr.OwnerKey, "FIELDS:") {
				afterTrigs[tr.OwnerKey] = normalizeCodeText(tr.Raw)
			}
		}
	}
	// Map fieldID -> sorted changed trigger names.
	changed := make(map[string]map[string]bool)
	addTrig := func(ownerKey string) {
		// Format: FIELDS:<id>:<triggerName>
		parts := strings.Split(ownerKey, ":")
		if len(parts) < 3 {
			return
		}
		fid, tname := parts[1], parts[len(parts)-1]
		if changed[fid] == nil {
			changed[fid] = make(map[string]bool)
		}
		changed[fid][tname] = true
	}
	for k, bv := range beforeTrigs {
		if av, ok := afterTrigs[k]; !ok || av != bv {
			addTrig(k)
		}
	}
	for k := range afterTrigs {
		if _, ok := beforeTrigs[k]; !ok {
			addTrig(k)
		}
	}
	out := make(map[string][]string, len(changed))
	for fid, set := range changed {
		names := make([]string, 0, len(set))
		for n := range set {
			names = append(names, n)
		}
		sort.Strings(names)
		out[fid] = names
	}
	return out
}

func diffFields(beforeObj, afterObj *objectfile.ObjectFile, beforeSym, afterSym *objectfile.ObjectSymbols, pubFields map[string]bool) []ItemChange {
	beforeMap := make(map[int]objectfile.TableField)
	afterMap := make(map[int]objectfile.TableField)
	if beforeObj != nil {
		for _, f := range beforeObj.TableFields {
			beforeMap[f.ID] = f
		}
	}
	if afterObj != nil {
		for _, f := range afterObj.TableFields {
			afterMap[f.ID] = f
		}
	}
	trigDiffs := fieldTriggerDiffs(beforeObj, afterObj)

	var ids []int
	seen := make(map[int]bool)
	for id := range beforeMap {
		seen[id] = true
		ids = append(ids, id)
	}
	for id := range afterMap {
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	sort.Ints(ids)

	var out []ItemChange
	for _, id := range ids {
		bf, hasB := beforeMap[id]
		af, hasA := afterMap[id]
		switch {
		case !hasB && hasA:
			out = append(out, ItemChange{
				Action:          "added",
				Label:           formatFieldLabel(af),
				PublicInterface: pubFields[normIdent(af.Name)],
			})
		case hasB && !hasA:
			out = append(out, ItemChange{
				Action:          "removed",
				Label:           formatFieldLabel(bf),
				PublicInterface: pubFields[normIdent(bf.Name)],
			})
		default:
			pub := pubFields[normIdent(af.Name)] || pubFields[normIdent(bf.Name)]
			trigs := trigDiffs[fmt.Sprintf("%d", id)]
			metaChanged := bf.Name != af.Name ||
				!strings.EqualFold(bf.DataType, af.DataType) ||
				!strings.EqualFold(bf.FieldClass, af.FieldClass) ||
				bf.Enabled != af.Enabled ||
				!equalStringSlicesFold(beforeSym.FieldOptionValues(bf.Name), afterSym.FieldOptionValues(af.Name)) ||
				tableRelationKey(bf.TableRelation) != tableRelationKey(af.TableRelation)
			if !metaChanged && len(trigs) == 0 && !pub {
				continue
			}
			detail := ""
			if len(trigs) > 0 {
				quoted := make([]string, len(trigs))
				for i, t := range trigs {
					quoted[i] = "`" + t + "`"
				}
				detail = strings.Join(quoted, ", ")
			}
			out = append(out, ItemChange{
				Action:          "modified",
				Label:           formatFieldLabel(af),
				Detail:          detail,
				PublicInterface: pub,
			})
		}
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
	bMap := make(map[string]objectfile.TableKeyInfo)
	aMap := make(map[string]objectfile.TableKeyInfo)
	var order []string
	seen := make(map[string]bool)
	if beforeSym != nil {
		for _, k := range beforeSym.Keys {
			id := keyIdentity(k)
			bMap[id] = k
			if !seen[id] {
				seen[id] = true
				order = append(order, id)
			}
		}
	}
	if afterSym != nil {
		for _, k := range afterSym.Keys {
			id := keyIdentity(k)
			aMap[id] = k
			if !seen[id] {
				seen[id] = true
				order = append(order, id)
			}
		}
	}
	var out []ItemChange
	for _, id := range order {
		bk, hasB := bMap[id]
		ak, hasA := aMap[id]
		switch {
		case !hasB && hasA:
			out = append(out, ItemChange{Action: "added", Label: formatKeyFields(ak.Fields)})
		case hasB && !hasA:
			out = append(out, ItemChange{Action: "removed", Label: formatKeyFields(bk.Fields)})
		default:
			if bk.Enabled != ak.Enabled || bk.Clustered != ak.Clustered || bk.MaintainSQLIndex != ak.MaintainSQLIndex {
				out = append(out, ItemChange{Action: "modified", Label: formatKeyFields(ak.Fields)})
			}
		}
	}
	return out
}

type procSnapshot struct {
	decl     *cal.ProcDecl
	normText string
	isEvent  bool
	evKind   string
	subInfo  *objectfile.EventSubscriberInfo
}

func collectProcs(obj *objectfile.ObjectFile, sym *objectfile.ObjectSymbols) (map[string]procSnapshot, []string) {
	m := make(map[string]procSnapshot)
	var order []string
	if obj == nil || obj.Code == nil {
		return m, order
	}
	cs := obj.CodeSection()
	if cs == nil {
		return m, order
	}
	subs := make(map[string]objectfile.EventSubscriberInfo)
	if sym != nil {
		for _, s := range sym.EventSubscribers {
			subs[normIdent(s.Name)] = s
		}
	}
	pubs := make(map[string]objectfile.EventPublisherInfo)
	if sym != nil {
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
		if _, exists := m[key]; !exists {
			order = append(order, key)
		}
		m[key] = snap
	}
	return m, order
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
	bMap, bOrder := collectProcs(beforeObj, beforeSym)
	aMap, aOrder := collectProcs(afterObj, afterSym)

	seen := make(map[string]bool)
	var keys []string
	for _, k := range aOrder {
		if !seen[k] {
			seen[k] = true
			keys = append(keys, k)
		}
	}
	for _, k := range bOrder {
		if !seen[k] {
			seen[k] = true
			keys = append(keys, k)
		}
	}

	for _, k := range keys {
		bs, hasB := bMap[k]
		as, hasA := aMap[k]
		isEv := (hasA && as.isEvent) || (hasB && bs.isEvent)
		switch {
		case !hasB && hasA:
			if isEv {
				events = append(events, ItemChange{
					Action:          "added",
					Label:           formatEventLabel(as),
					PublicInterface: pubEvents[k],
				})
			} else {
				procs = append(procs, ItemChange{
					Action:          "added",
					Label:           formatProcLabel(as.decl),
					PublicInterface: pubProcs[k],
				})
			}
		case hasB && !hasA:
			if isEv {
				events = append(events, ItemChange{
					Action:          "removed",
					Label:           formatEventLabel(bs),
					PublicInterface: pubEvents[k],
				})
			} else {
				procs = append(procs, ItemChange{
					Action:          "removed",
					Label:           formatProcLabel(bs.decl),
					PublicInterface: pubProcs[k],
				})
			}
		default:
			if bs.normText == as.normText {
				continue
			}
			if isEv {
				events = append(events, ItemChange{
					Action:              "modified",
					Label:               formatEventLabel(as),
					PublicSignatureDiff: pubEvents[k],
				})
			} else {
				procs = append(procs, ItemChange{
					Action:              "modified",
					Label:               formatProcLabel(as.decl),
					PublicSignatureDiff: pubProcs[k],
				})
			}
		}
	}
	return procs, events
}

func diffObjectTriggers(beforeObj, afterObj *objectfile.ObjectFile) []ItemChange {
	collect := func(obj *objectfile.ObjectFile) (map[string]objectfile.TriggerBlock, []string) {
		m := make(map[string]objectfile.TriggerBlock)
		var order []string
		if obj == nil {
			return m, order
		}
		for _, tr := range obj.Triggers {
			// Skip field triggers (reported under Fields) and Page control/action triggers
			// when they belong to CONTROLS/ACTIONS on a Page (reported under Controls/Actions).
			if strings.HasPrefix(tr.OwnerKey, "FIELDS:") {
				continue
			}
			if strings.EqualFold(obj.ObjectType, "Page") &&
				(strings.HasPrefix(tr.OwnerKey, "CONTROLS:") || strings.HasPrefix(tr.OwnerKey, "ACTIONS:")) {
				continue
			}
			if _, ok := m[tr.OwnerKey]; !ok {
				order = append(order, tr.OwnerKey)
			}
			m[tr.OwnerKey] = tr
		}
		return m, order
	}
	bMap, bOrder := collect(beforeObj)
	aMap, aOrder := collect(afterObj)
	seen := make(map[string]bool)
	var keys []string
	for _, k := range aOrder {
		if !seen[k] {
			seen[k] = true
			keys = append(keys, k)
		}
	}
	for _, k := range bOrder {
		if !seen[k] {
			seen[k] = true
			keys = append(keys, k)
		}
	}
	var out []ItemChange
	for _, k := range keys {
		bt, hasB := bMap[k]
		at, hasA := aMap[k]
		switch {
		case !hasB && hasA:
			out = append(out, ItemChange{Action: "added", Label: "`" + at.Name + "`"})
		case hasB && !hasA:
			out = append(out, ItemChange{Action: "removed", Label: "`" + bt.Name + "`"})
		default:
			if normalizeCodeText(bt.Raw) != normalizeCodeText(at.Raw) {
				out = append(out, ItemChange{Action: "modified", Label: "`" + at.Name + "`"})
			}
		}
	}
	return out
}

func diffPageControls(beforeObj, afterObj *objectfile.ObjectFile) []ItemChange {
	bMap := make(map[string]objectfile.PageControlDecl)
	aMap := make(map[string]objectfile.PageControlDecl)
	var order []string
	seen := make(map[string]bool)
	for _, c := range objectfile.ExtractPageControls(afterObj) {
		k := normIdent(c.Name)
		aMap[k] = c
		if !seen[k] {
			seen[k] = true
			order = append(order, k)
		}
	}
	for _, c := range objectfile.ExtractPageControls(beforeObj) {
		k := normIdent(c.Name)
		bMap[k] = c
		if !seen[k] {
			seen[k] = true
			order = append(order, k)
		}
	}
	var out []ItemChange
	for _, k := range order {
		bc, hasB := bMap[k]
		ac, hasA := aMap[k]
		switch {
		case !hasB && hasA:
			out = append(out, ItemChange{Action: "added", Label: "`" + ac.Name + "`"})
		case hasB && !hasA:
			out = append(out, ItemChange{Action: "removed", Label: "`" + bc.Name + "`"})
		default:
			if !strings.EqualFold(bc.ControlType, ac.ControlType) || bc.PagePartID != ac.PagePartID {
				out = append(out, ItemChange{Action: "modified", Label: "`" + ac.Name + "`"})
			}
		}
	}
	// Also capture changed triggers inside CONTROLS if not already listed.
	if len(out) == 0 {
		out = append(out, diffSectionTriggers(beforeObj, afterObj, "CONTROLS:")...)
	}
	return out
}

var actionNamePropRE = regexp.MustCompile(`(?i)\bName\s*=\s*([^;}\r\n]+)`)

func extractActionNames(obj *objectfile.ObjectFile) map[string]string {
	res := make(map[string]string)
	if obj == nil {
		return res
	}
	sec, ok := findSection(obj, "PROPERTIES")
	if !ok {
		return res
	}
	body := obj.Raw[sec.BodyStart:sec.BodyEnd]
	idx := strings.Index(strings.ToUpper(body), "ACTIONLIST=ACTIONS")
	if idx < 0 {
		return res
	}
	sub := body[idx:]
	for _, m := range actionNamePropRE.FindAllStringSubmatch(sub, -1) {
		name := strings.TrimSpace(m[1])
		if name != "" {
			res[normIdent(name)] = name
		}
	}
	return res
}

func diffPageActions(beforeObj, afterObj *objectfile.ObjectFile) []ItemChange {
	bNames := extractActionNames(beforeObj)
	aNames := extractActionNames(afterObj)
	var out []ItemChange
	var keys []string
	seen := make(map[string]bool)
	for k := range aNames {
		seen[k] = true
		keys = append(keys, k)
	}
	for k := range bNames {
		if !seen[k] {
			seen[k] = true
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		bn, hasB := bNames[k]
		an, hasA := aNames[k]
		switch {
		case !hasB && hasA:
			out = append(out, ItemChange{Action: "added", Label: "`" + an + "`"})
		case hasB && !hasA:
			out = append(out, ItemChange{Action: "removed", Label: "`" + bn + "`"})
		}
	}
	// Check OnAction triggers (PROPERTIES:OnAction or ACTIONS:*).
	for _, tr := range diffSectionTriggers(beforeObj, afterObj, "ACTIONS:") {
		out = append(out, tr)
	}
	return out
}

func diffSectionTriggers(beforeObj, afterObj *objectfile.ObjectFile, ownerPrefix string) []ItemChange {
	bMap := make(map[string]objectfile.TriggerBlock)
	aMap := make(map[string]objectfile.TriggerBlock)
	if beforeObj != nil {
		for _, tr := range beforeObj.Triggers {
			if strings.HasPrefix(tr.OwnerKey, ownerPrefix) {
				bMap[tr.OwnerKey] = tr
			}
		}
	}
	if afterObj != nil {
		for _, tr := range afterObj.Triggers {
			if strings.HasPrefix(tr.OwnerKey, ownerPrefix) {
				aMap[tr.OwnerKey] = tr
			}
		}
	}
	var keys []string
	seen := make(map[string]bool)
	for k := range aMap {
		seen[k] = true
		keys = append(keys, k)
	}
	for k := range bMap {
		if !seen[k] {
			seen[k] = true
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	var out []ItemChange
	for _, k := range keys {
		bt, hasB := bMap[k]
		at, hasA := aMap[k]
		switch {
		case !hasB && hasA:
			out = append(out, ItemChange{Action: "added", Label: "`" + at.Name + "`"})
		case hasB && !hasA:
			out = append(out, ItemChange{Action: "removed", Label: "`" + bt.Name + "`"})
		default:
			if normalizeCodeText(bt.Raw) != normalizeCodeText(at.Raw) {
				out = append(out, ItemChange{Action: "modified", Label: "`" + at.Name + "`"})
			}
		}
	}
	return out
}

var datasetRowRE = regexp.MustCompile(`(?m)^\s*\{\s*\d+\s*;\s*\d*\s*;\s*(DataItem|Column)\s*;\s*([^;}\r\n]+)`)

func extractDatasetItems(obj *objectfile.ObjectFile) (map[string]string, []string) {
	m := make(map[string]string)
	var order []string
	if obj == nil {
		return m, order
	}
	sec, ok := findSection(obj, "DATASET")
	if !ok {
		return m, order
	}
	body := obj.Raw[sec.BodyStart:sec.BodyEnd]
	for _, match := range datasetRowRE.FindAllStringSubmatch(body, -1) {
		kind := match[1]
		name := strings.TrimSpace(match[2])
		if name == "" {
			continue
		}
		key := strings.ToLower(kind) + ":" + normIdent(name)
		if _, exists := m[key]; !exists {
			order = append(order, key)
		}
		m[key] = fmt.Sprintf("`%s` (%s)", name, kind)
	}
	return m, order
}

func diffReportDataset(beforeObj, afterObj *objectfile.ObjectFile) []ItemChange {
	bMap, bOrder := extractDatasetItems(beforeObj)
	aMap, aOrder := extractDatasetItems(afterObj)
	seen := make(map[string]bool)
	var keys []string
	for _, k := range aOrder {
		if !seen[k] {
			seen[k] = true
			keys = append(keys, k)
		}
	}
	for _, k := range bOrder {
		if !seen[k] {
			seen[k] = true
			keys = append(keys, k)
		}
	}
	var out []ItemChange
	for _, k := range keys {
		bl, hasB := bMap[k]
		al, hasA := aMap[k]
		switch {
		case !hasB && hasA:
			out = append(out, ItemChange{Action: "added", Label: al})
		case hasB && !hasA:
			out = append(out, ItemChange{Action: "removed", Label: bl})
		}
	}
	return out
}

func diffReportLabels(beforeObj, afterObj *objectfile.ObjectFile) []ItemChange {
	bSet := make(map[string]string)
	aSet := make(map[string]string)
	for _, l := range objectfile.ExtractReportLabels(beforeObj) {
		bSet[normIdent(l)] = l
	}
	for _, l := range objectfile.ExtractReportLabels(afterObj) {
		aSet[normIdent(l)] = l
	}
	var keys []string
	seen := make(map[string]bool)
	for k := range aSet {
		seen[k] = true
		keys = append(keys, k)
	}
	for k := range bSet {
		if !seen[k] {
			seen[k] = true
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	var out []ItemChange
	for _, k := range keys {
		bl, hasB := bSet[k]
		al, hasA := aSet[k]
		switch {
		case !hasB && hasA:
			out = append(out, ItemChange{Action: "added", Label: "`" + al + "`"})
		case hasB && !hasA:
			out = append(out, ItemChange{Action: "removed", Label: "`" + bl + "`"})
		}
	}
	return out
}

func diffXMLportElements(beforeObj, afterObj *objectfile.ObjectFile) []ItemChange {
	bMap := make(map[string]objectfile.XMLportElementDecl)
	aMap := make(map[string]objectfile.XMLportElementDecl)
	var order []string
	seen := make(map[string]bool)
	for _, el := range objectfile.ExtractXMLportElements(afterObj) {
		k := normIdent(el.Name)
		aMap[k] = el
		if !seen[k] {
			seen[k] = true
			order = append(order, k)
		}
	}
	for _, el := range objectfile.ExtractXMLportElements(beforeObj) {
		k := normIdent(el.Name)
		bMap[k] = el
		if !seen[k] {
			seen[k] = true
			order = append(order, k)
		}
	}
	var out []ItemChange
	for _, k := range order {
		be, hasB := bMap[k]
		ae, hasA := aMap[k]
		switch {
		case !hasB && hasA:
			out = append(out, ItemChange{Action: "added", Label: "`" + ae.Name + "`"})
		case hasB && !hasA:
			out = append(out, ItemChange{Action: "removed", Label: "`" + be.Name + "`"})
		default:
			if !strings.EqualFold(be.SourceType, ae.SourceType) || be.TableID != ae.TableID {
				out = append(out, ItemChange{Action: "modified", Label: "`" + ae.Name + "`"})
			}
		}
	}
	return out
}

func diffGlobalVars(beforeObj, afterObj *objectfile.ObjectFile) []ItemChange {
	collect := func(obj *objectfile.ObjectFile) (map[string]*cal.VarDecl, []string) {
		m := make(map[string]*cal.VarDecl)
		var order []string
		if obj == nil || obj.Code == nil {
			return m, order
		}
		cs := obj.CodeSection()
		if cs == nil || cs.GlobalVars == nil {
			return m, order
		}
		for _, v := range cs.GlobalVars.Decls {
			k := normIdent(v.Name)
			if _, ok := m[k]; !ok {
				order = append(order, k)
			}
			m[k] = v
		}
		return m, order
	}
	bMap, bOrder := collect(beforeObj)
	aMap, aOrder := collect(afterObj)
	seen := make(map[string]bool)
	var keys []string
	for _, k := range aOrder {
		if !seen[k] {
			seen[k] = true
			keys = append(keys, k)
		}
	}
	for _, k := range bOrder {
		if !seen[k] {
			seen[k] = true
			keys = append(keys, k)
		}
	}
	var out []ItemChange
	for _, k := range keys {
		bv, hasB := bMap[k]
		av, hasA := aMap[k]
		label := func(v *cal.VarDecl) string {
			if v.IsTextConst {
				return fmt.Sprintf("`TextConst %s`", v.Name)
			}
			return fmt.Sprintf("`%s` (`%s`)", v.Name, strings.TrimSpace(v.TypeText))
		}
		switch {
		case !hasB && hasA:
			out = append(out, ItemChange{Action: "added", Label: label(av)})
		case hasB && !hasA:
			out = append(out, ItemChange{Action: "removed", Label: label(bv)})
		}
	}
	return out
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

func diffChangedSectionNames(beforeObj, afterObj *objectfile.ObjectFile) []string {
	bSecs := make(map[string]string)
	aSecs := make(map[string]string)
	var names []string
	seen := make(map[string]bool)
	for _, s := range beforeObj.Sections {
		key := strings.ToUpper(s.Name)
		bSecs[key] = strings.TrimSpace(beforeObj.Raw[s.BodyStart:s.BodyEnd])
		if !seen[key] {
			seen[key] = true
			names = append(names, s.Name)
		}
	}
	for _, s := range afterObj.Sections {
		key := strings.ToUpper(s.Name)
		aSecs[key] = strings.TrimSpace(afterObj.Raw[s.BodyStart:s.BodyEnd])
		if !seen[key] {
			seen[key] = true
			names = append(names, s.Name)
		}
	}
	var changed []string
	for _, name := range names {
		key := strings.ToUpper(name)
		// Ignore noisy OBJECT-PROPERTIES when other sections changed.
		if bSecs[key] != aSecs[key] {
			changed = append(changed, name)
		}
	}
	if len(changed) > 1 {
		filtered := changed[:0]
		for _, c := range changed {
			if !strings.EqualFold(c, "OBJECT-PROPERTIES") {
				filtered = append(filtered, c)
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
