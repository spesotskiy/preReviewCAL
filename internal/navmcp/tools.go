package navmcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"prereviewcal/internal/finsql"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/linediff"
	"prereviewcal/internal/navsync"
)

const (
	defaultPage    = 100
	maxPage        = 500
	bigTotal       = 1<<31 - 1
	maxTextBytes   = 256 << 10
	maxDiffChanges = 1000
	maxDiagnostics = 500
	maxSteps       = 500
	maxLineBytes   = 500
)

// tool is one MCP tool. minAccess is the lowest access level that lists and
// runs it; the operation itself is checked again by navsync.
type tool struct {
	name        string
	description string
	minAccess   navsync.Access
	readOnly    bool
	input       map[string]any
	run         func(context.Context, *host, json.RawMessage) (any, error)
}

var planModes = []string{
	navsync.Import, navsync.Restore, navsync.Export, navsync.Compare, navsync.Switch,
	navsync.Changed, navsync.ExportByID, navsync.Compile, navsync.Backup, navsync.ClearModified,
}

// registry lists every tool in a fixed order so tools/list is deterministic.
// Tools that change NAV or files require a minimum launch access level.
var registry = []*tool{
	{name: "nav_get_status", description: "Состояние NAV Sync: рабочая папка, ветка, базовый ref и состояние БД.", readOnly: true, input: schema(nil), run: typed(getStatus)},
	{name: "nav_list_branch_changes", description: "Объекты, изменённые в текущей ветке относительно базового ref. Постраничный список.", readOnly: true, input: schema(pageProps()), run: typed(listFor(navsync.Request{Mode: navsync.Import, AllEligible: true}))},
	{name: "nav_list_modified", description: "Объекты с Modified=Yes в NAV, включая новые. Постраничный список.", readOnly: true, input: schema(pageProps()), run: typed(listFor(navsync.Request{Mode: navsync.Export, AllEligible: true}))},
	{name: "nav_list_uncompiled", description: "Нескомпилированные объекты NAV. Постраничный список.", readOnly: true, input: schema(pageProps()), run: typed(listFor(navsync.Request{Mode: navsync.Compile, AllEligible: true}))},
	{name: "nav_get_object", description: "Текст объекта из источника file (рабочая папка), db (NAV) или base (базовый ref). Размер ограничен.", readOnly: true, input: schema(objectProps(), "type", "id", "source"), run: typed(getObject)},
	{name: "nav_diff_object", description: "Построчные различия между файлом рабочей папки и NAV без записи.", readOnly: true, input: schema(keyProps(), "type", "id"), run: typed(diffObject)},
	{name: "nav_compare_branch", description: "Сравнение кандидатов ветки с БД: коды причин без записи. Постраничный список.", readOnly: true, input: schema(pageProps()), run: typed(compareBranch)},
	{name: "nav_get_operation", description: "Результат операции по operationId без повторного запуска.", readOnly: true, input: schema(map[string]any{"operationId": idProp()}, "operationId"), run: typed(getOperation)},
	{name: "nav_get_diagnostics", description: "Диагностики компиляции и импорта операции. Ограниченный список.", readOnly: true, input: schema(map[string]any{"operationId": idProp(), "limit": num("Размер списка, 1–500, по умолчанию 100", 1, maxDiagnostics)}, "operationId"), run: typed(getDiagnostics)},
	{name: "nav_get_history", description: "Последние операции этой рабочей папки.", readOnly: true, input: schema(map[string]any{"limit": num("Количество записей, 1–100, по умолчанию 20", 1, 100)}), run: typed(getHistory)},
	{name: "nav_plan_sync", description: "Строит план без записи по mode и выбору либо возвращает страницу сохранённого плана по planId. canApply=false содержит причины.", readOnly: true, input: schema(planProps()), run: typed(planSync)},
	{name: "nav_apply_plan", description: "Применяет сохранённый план после подтверждения человеком. Право зависит от режима плана.", minAccess: navsync.ExportAccess, input: schema(map[string]any{"planId": idProp()}, "planId"), run: typed(applyPlan)},
	{name: "nav_compile", description: "Компилирует уже загруженные объекты по плану compileExisting после подтверждения человеком.", minAccess: navsync.WriteAccess, input: schema(map[string]any{"planId": idProp()}, "planId"), run: typed(compilePlan)},
}

func (h *host) find(name string) *tool {
	for _, t := range registry {
		if t.name == name && h.t.access >= t.minAccess {
			return t
		}
	}
	return nil
}

func (h *host) listTools(modern bool) json.RawMessage {
	list := make([]map[string]any, 0, len(registry))
	for _, t := range registry {
		if h.t.access < t.minAccess {
			continue
		}
		list = append(list, map[string]any{
			"name":        t.name,
			"description": t.description,
			"inputSchema": t.input,
			"annotations": map[string]any{"readOnlyHint": t.readOnly, "destructiveHint": !t.readOnly, "openWorldHint": false},
		})
	}
	return envelope(modern, map[string]any{"tools": list})
}

// typed decodes tool arguments strictly: unknown fields are an error, so
// agent-supplied approval flags, paths or commands are never silently ignored.
func typed[A any](fn func(context.Context, *host, A) (any, error)) func(context.Context, *host, json.RawMessage) (any, error) {
	return func(ctx context.Context, h *host, args json.RawMessage) (any, error) {
		var a A
		if len(args) > 0 {
			d := json.NewDecoder(bytes.NewReader(args))
			d.DisallowUnknownFields()
			if err := d.Decode(&a); err != nil {
				return nil, h.invalid(i18n.MsgNavMCPBadArguments, h.decodeDetail(err))
			}
		}
		return fn(ctx, h, a)
	}
}

// decodeDetail describes a decoding failure in the host language. The standard
// library text is English, so only the offending field name is kept from it.
func (h *host) decodeDetail(err error) string {
	if field, ok := strings.CutPrefix(err.Error(), "json: unknown field "); ok {
		return i18n.Format(h.t.lang, i18n.MsgNavMCPUnknownField, field)
	}
	return i18n.Format(h.t.lang, i18n.MsgNavMCPMalformedArgs)
}

type none struct{}

// pageArgs uses a pointer for limit so that an omitted limit takes the default,
// while an explicit 0 is an invalid value.
type pageArgs struct {
	Cursor string `json:"cursor"`
	Limit  *int   `json:"limit"`
}

type keyArg struct {
	Type string `json:"type"`
	ID   int    `json:"id"`
}

type objectArgs struct {
	Type   string `json:"type"`
	ID     int    `json:"id"`
	Source string `json:"source"`
}

type planArgs struct {
	pageArgs
	PlanID          string   `json:"planId"`
	Mode            string   `json:"mode"`
	Keys            []keyArg `json:"keys"`
	AllEligible     bool     `json:"allEligible"`
	Modified        *bool    `json:"modified"`
	RestoreModified *bool    `json:"restoreModified"`
	Resolve         []keyArg `json:"resolve"`
	BackupID        string   `json:"backupId"`
}

type planIDArgs struct {
	PlanID string `json:"planId"`
}

type opIDArgs struct {
	OperationID string `json:"operationId"`
}

type diagArgs struct {
	OperationID string `json:"operationId"`
	Limit       *int   `json:"limit"`
}

type historyArgs struct {
	Limit *int `json:"limit"`
}

func getStatus(ctx context.Context, h *host, _ none) (any, error) {
	return h.core.Status(ctx)
}

func listFor(req navsync.Request) func(context.Context, *host, pageArgs) (any, error) {
	return func(ctx context.Context, h *host, a pageArgs) (any, error) {
		if _, _, err := h.pageRange(a, bigTotal); err != nil {
			return nil, err
		}
		p, err := h.core.List(ctx, req)
		if err != nil {
			return nil, err
		}
		return h.viewPlan(p, a)
	}
}

func compareBranch(ctx context.Context, h *host, a pageArgs) (any, error) {
	if _, _, err := h.pageRange(a, bigTotal); err != nil {
		return nil, err
	}
	p, err := h.core.Plan(ctx, navsync.Request{Mode: navsync.Compare, AllEligible: true})
	if err != nil {
		return nil, err
	}
	return h.viewPlan(p, a)
}

func planSync(ctx context.Context, h *host, a planArgs) (any, error) {
	if a.PlanID != "" {
		if a.Mode != "" || len(a.Keys) > 0 || a.AllEligible || a.Modified != nil || a.RestoreModified != nil || len(a.Resolve) > 0 || a.BackupID != "" {
			return nil, h.invalid(i18n.MsgNavMCPBadArguments, i18n.Format(h.t.lang, i18n.MsgNavMCPPlanIDConflict))
		}
		if !validID(a.PlanID) {
			return nil, h.invalid(i18n.MsgNavMCPBadArguments, "planId")
		}
		p, err := h.core.GetPlan(a.PlanID)
		if err != nil {
			return nil, err
		}
		return h.viewPlan(p, a.pageArgs)
	}
	if !contains(planModes, a.Mode) {
		return nil, h.invalid(i18n.MsgNavMCPBadArguments, "mode")
	}
	if _, _, err := h.pageRange(a.pageArgs, bigTotal); err != nil {
		return nil, err
	}
	if a.BackupID != "" && !validID(a.BackupID) {
		return nil, h.invalid(i18n.MsgNavMCPBadArguments, "backupId")
	}
	req := navsync.Request{
		Mode:            a.Mode,
		Keys:            keyList(a.Keys),
		AllEligible:     a.AllEligible,
		Modified:        a.Modified,
		RestoreModified: a.RestoreModified,
		Resolve:         keyList(a.Resolve),
		BackupID:        a.BackupID,
	}
	var targets map[string]bool
	if a.Mode == navsync.Backup {
		targets = h.backupTargets(a.BackupID)
	}
	var p navsync.Plan
	err := h.withMode(a.Mode, targets, func() error {
		var e error
		p, e = h.core.Plan(ctx, req)
		return e
	})
	if err != nil {
		return nil, err
	}
	return h.viewPlan(p, a.pageArgs)
}

func applyPlan(ctx context.Context, h *host, a planIDArgs) (any, error) {
	return h.apply(ctx, a.PlanID, false)
}

func compilePlan(ctx context.Context, h *host, a planIDArgs) (any, error) {
	return h.apply(ctx, a.PlanID, true)
}

// apply runs a saved plan. Before navsync is called it rejects plans of the
// wrong kind and refuses to replace existing worktree files without the launch
// option. navsync repeats the same checks, plus the approval check, under lock.
func (h *host) apply(ctx context.Context, id string, compile bool) (any, error) {
	if !validID(id) {
		return nil, h.invalid(i18n.MsgNavMCPBadArguments, "planId")
	}
	p, err := h.core.GetPlan(id)
	if err != nil {
		return nil, err
	}
	isCompile := p.Request.Mode == navsync.Compile
	if compile && !isCompile {
		return nil, h.invalid(i18n.MsgNavMCPCompileOnly)
	}
	if !compile && isCompile {
		if h.t.access < navsync.WriteAccess {
			return nil, h.codeErr(i18n.NavSyncCodeAccessDenied)
		}
		return nil, h.invalid(i18n.MsgNavMCPUseCompileTool)
	}
	if !h.t.allowOverwrite {
		for _, a := range p.Actions {
			if a.Action == "export" && a.Path != "" && (a.Selected || a.Code == i18n.NavSyncCodeUnsavedDocument) && h.workspacePathTaken(a.Path) {
				return nil, h.toolErr(codeOverwriteDenied, i18n.MsgNavMCPOverwriteDenied)
			}
		}
	}
	var res navsync.Result
	err = h.withMode(p.Request.Mode, h.applyTargets(p), func() error {
		var e error
		res, e = h.core.Apply(ctx, id)
		return e
	})
	if err != nil {
		var ne *navsync.Error
		if errors.As(err, &ne) {
			switch {
			case ne.Code == i18n.NavSyncCodeApprovalRequired:
				return nil, h.toolErr(ne.Code, i18n.MsgNavMCPApprovalHint, id, id)
			case ne.Code == i18n.NavSyncCodeUnsavedDocument && (fileWriteModes[p.Request.Mode] || p.Request.Mode == navsync.Backup):
				return nil, h.toolErr(codeOverwriteDenied, i18n.MsgNavMCPOverwriteDenied)
			}
		}
		return nil, err
	}
	return h.viewOperation(res), nil
}

func getOperation(ctx context.Context, h *host, a opIDArgs) (any, error) {
	if !validID(a.OperationID) {
		return nil, h.invalid(i18n.MsgNavMCPBadArguments, "operationId")
	}
	r, err := h.core.Operation(a.OperationID)
	if err != nil {
		return nil, err
	}
	return h.viewOperation(r), nil
}

func getDiagnostics(ctx context.Context, h *host, a diagArgs) (any, error) {
	if !validID(a.OperationID) {
		return nil, h.invalid(i18n.MsgNavMCPBadArguments, "operationId")
	}
	limit := defaultPage
	if a.Limit != nil {
		limit = *a.Limit
	}
	if limit < 1 || limit > maxDiagnostics {
		return nil, h.invalid(i18n.MsgNavMCPBadArguments, "limit")
	}
	r, err := h.core.Operation(a.OperationID)
	if err != nil {
		return nil, err
	}
	out := []diagnosticView{}
	total := 0
	for _, s := range r.Steps {
		for _, d := range s.Diagnostics {
			total++
			if len(out) < limit {
				msg, _ := clipText(d.Message, maxLineBytes)
				out = append(out, diagnosticView{Key: s.Key, Action: s.Action, Severity: d.Severity, Line: d.Line, Procedure: d.Procedure, Trigger: d.Trigger, Message: msg})
			}
		}
	}
	return map[string]any{"operationId": r.OperationID, "total": total, "diagnostics": out, "truncated": total > len(out)}, nil
}

func getHistory(ctx context.Context, h *host, a historyArgs) (any, error) {
	limit := 20
	if a.Limit != nil {
		limit = *a.Limit
	}
	if limit < 1 || limit > 100 {
		return nil, h.invalid(i18n.MsgNavMCPBadArguments, "limit")
	}
	rs, err := h.core.History(limit)
	if err != nil {
		return nil, err
	}
	out := []historyView{}
	for _, r := range rs {
		out = append(out, historyView{OperationID: r.OperationID, PlanID: r.PlanID, Status: r.Status, Mode: r.Mode, Branch: r.Branch, Started: r.Started, Finished: r.Finished, Succeeded: r.Succeeded, Failed: r.Failed, Steps: len(r.Steps)})
	}
	return map[string]any{"operations": out}, nil
}

func getObject(ctx context.Context, h *host, a objectArgs) (any, error) {
	if a.Source != "file" && a.Source != "db" && a.Source != "base" {
		return nil, h.invalid(i18n.MsgNavMCPBadArguments, "source")
	}
	key := finsql.ObjectKey{Type: a.Type, ID: a.ID}
	d, err := h.core.DiffObject(ctx, key, "")
	if err != nil {
		return nil, err
	}
	text := d.File
	switch a.Source {
	case "db":
		text = d.DB
	case "base":
		text = d.Base
	}
	clipped, truncated := clipText(text, maxTextBytes)
	return objectView{Key: key, Path: d.Path, Source: a.Source, Size: len(text), Truncated: truncated, Text: clipped}, nil
}

func diffObject(ctx context.Context, h *host, a keyArg) (any, error) {
	key := finsql.ObjectKey{Type: a.Type, ID: a.ID}
	d, err := h.core.DiffObject(ctx, key, "")
	if err != nil {
		return nil, err
	}
	fileLines, dbLines := splitLines(d.File), splitLines(d.DB)
	v := diffView{Key: key, Path: d.Path, DBPresent: d.DB != "", Changes: []diffChange{}}
	for _, e := range linediff.Diff(fileLines, dbLines) {
		var c diffChange
		switch e.Kind {
		case '-':
			v.Removed++
			c = diffChange{Op: "delete", FileLine: e.A + 1}
			c.Text, _ = clipText(fileLines[e.A], maxLineBytes)
		case '+':
			v.Added++
			c = diffChange{Op: "insert", DBLine: e.B + 1}
			c.Text, _ = clipText(dbLines[e.B], maxLineBytes)
		default:
			continue
		}
		if len(v.Changes) < maxDiffChanges {
			v.Changes = append(v.Changes, c)
		} else {
			v.Truncated = true
		}
	}
	return v, nil
}

// pageRange validates a page request against total and returns [start, end).
func (h *host) pageRange(a pageArgs, total int) (int, int, error) {
	limit, start := defaultPage, 0
	if a.Limit != nil {
		limit = *a.Limit
	}
	if a.Cursor != "" {
		n, err := strconv.Atoi(a.Cursor)
		if err != nil || n < 0 {
			return 0, 0, h.invalid(i18n.MsgNavMCPBadArguments, "cursor")
		}
		start = n
	}
	if limit < 1 || limit > maxPage || start > total {
		return 0, 0, h.invalid(i18n.MsgNavMCPBadArguments, "cursor or limit")
	}
	return start, min(start+limit, total), nil
}

// viewPlan returns one page of a plan's actions. Each action is listed once in
// the counts, so the summary stays complete when the page is partial.
func (h *host) viewPlan(p navsync.Plan, page pageArgs) (any, error) {
	start, end, err := h.pageRange(page, len(p.Actions))
	if err != nil {
		return nil, err
	}
	v := planView{Status: p.Status, PlanID: p.PlanID, Mode: p.Request.Mode, Total: len(p.Actions), Counts: map[string]int{}, Actions: []navsync.Action{}}
	if !p.Expires.IsZero() {
		t := p.Expires.UTC()
		v.Expires = &t
	}
	// A plan that would replace an existing file is not applicable while the
	// launch forbids overwrites, even when other actions are ready.
	denied := false
	for i, a := range p.Actions {
		if a.Code == i18n.NavSyncCodeUnsavedDocument && (fileWriteModes[p.Request.Mode] || a.Action == "export") {
			a.Code = codeOverwriteDenied
			a.Message = i18n.Format(h.t.lang, i18n.MsgNavMCPOverwriteDenied)
			denied = true
		}
		code := a.Code
		if code == "" {
			code = "READY"
		}
		v.Counts[code]++
		if i >= start && i < end {
			v.Actions = append(v.Actions, a)
		}
	}
	v.CanApply = p.CanApply && !denied
	if end < len(p.Actions) {
		v.NextCursor = strconv.Itoa(end)
	}
	return v, nil
}

func (h *host) viewOperation(r navsync.Result) operationView {
	v := operationView{Result: r, Steps: []stepView{}}
	for i, s := range r.Steps {
		if i == maxSteps {
			v.StepsTruncated = true
			break
		}
		if s.Code == i18n.NavSyncCodeUnsavedDocument && (fileWriteModes[r.Mode] || s.Action == "export") {
			s.Code = codeOverwriteDenied
			s.Message = i18n.Format(h.t.lang, i18n.MsgNavMCPOverwriteDenied)
		}
		v.Steps = append(v.Steps, stepView{Step: s, Diagnostics: len(s.Diagnostics)})
	}
	return v
}

type planView struct {
	navsync.Status
	PlanID     string           `json:"planId,omitempty"`
	Mode       string           `json:"mode"`
	Expires    *time.Time       `json:"expires,omitempty"`
	CanApply   bool             `json:"canApply"`
	Total      int              `json:"total"`
	Counts     map[string]int   `json:"counts"`
	Actions    []navsync.Action `json:"actions"`
	NextCursor string           `json:"nextCursor,omitempty"`
}

type stepView struct {
	navsync.Step
	Diagnostics int `json:"diagnostics"`
}

type operationView struct {
	navsync.Result
	Steps          []stepView `json:"steps"`
	StepsTruncated bool       `json:"stepsTruncated,omitempty"`
}

type diagnosticView struct {
	Key       finsql.ObjectKey `json:"key"`
	Action    string           `json:"action"`
	Severity  string           `json:"severity"`
	Line      int              `json:"line"`
	Procedure string           `json:"procedure,omitempty"`
	Trigger   string           `json:"trigger,omitempty"`
	Message   string           `json:"message"`
}

type historyView struct {
	OperationID string     `json:"operationId"`
	PlanID      string     `json:"planId"`
	Status      string     `json:"status"`
	Mode        string     `json:"mode"`
	Branch      string     `json:"branch"`
	Started     time.Time  `json:"started"`
	Finished    *time.Time `json:"finished,omitempty"`
	Succeeded   int        `json:"succeeded"`
	Failed      int        `json:"failed"`
	Steps       int        `json:"steps"`
}

type objectView struct {
	Key       finsql.ObjectKey `json:"key"`
	Path      string           `json:"path,omitempty"`
	Source    string           `json:"source"`
	Size      int              `json:"size"`
	Truncated bool             `json:"truncated"`
	Text      string           `json:"text"`
}

type diffChange struct {
	Op       string `json:"op"`
	FileLine int    `json:"fileLine,omitempty"`
	DBLine   int    `json:"dbLine,omitempty"`
	Text     string `json:"text"`
}

type diffView struct {
	Key       finsql.ObjectKey `json:"key"`
	Path      string           `json:"path,omitempty"`
	DBPresent bool             `json:"dbPresent"`
	Added     int              `json:"added"`
	Removed   int              `json:"removed"`
	Changes   []diffChange     `json:"changes"`
	Truncated bool             `json:"truncated"`
}

func keyList(in []keyArg) []finsql.ObjectKey {
	if len(in) == 0 {
		return nil
	}
	out := make([]finsql.ObjectKey, len(in))
	for i, k := range in {
		out[i] = finsql.ObjectKey{Type: k.Type, ID: k.ID}
	}
	return out
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(strings.ReplaceAll(s, "\r\n", "\n"), "\n"), "\n")
}

func contains(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

// Schema helpers. Every object schema forbids additional properties.

func schema(props map[string]any, required ...string) map[string]any {
	if props == nil {
		props = map[string]any{}
	}
	s := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func str(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }

func num(desc string, lo, hi int) map[string]any {
	return map[string]any{"type": "integer", "description": desc, "minimum": lo, "maximum": hi}
}

func flag(desc string) map[string]any { return map[string]any{"type": "boolean", "description": desc} }

func idProp() map[string]any {
	return map[string]any{"type": "string", "description": "Идентификатор в формате 32 шестнадцатеричных символа", "pattern": "^[0-9a-f]{32}$"}
}

func keyProps() map[string]any {
	return map[string]any{
		"type": str("Тип объекта NAV, например Codeunit, Table или Page"),
		"id":   num("Номер объекта NAV", 1, bigTotal),
	}
}

func objectProps() map[string]any {
	p := keyProps()
	p["source"] = map[string]any{"type": "string", "enum": []string{"file", "db", "base"}, "description": "Источник текста"}
	return p
}

func pageProps() map[string]any {
	return map[string]any{
		"cursor": str("Курсор следующей страницы из nextCursor"),
		"limit":  num("Размер страницы, 1–500, по умолчанию 100", 1, maxPage),
	}
}

func planProps() map[string]any {
	p := pageProps()
	keys := func(desc string) map[string]any {
		return map[string]any{"type": "array", "description": desc, "items": schema(keyProps(), "type", "id")}
	}
	p["planId"] = idProp()
	p["mode"] = map[string]any{"type": "string", "enum": planModes, "description": "Режим нового плана"}
	p["keys"] = keys("Явный список объектов")
	p["allEligible"] = flag("Все доступные объекты режима")
	p["modified"] = flag("Флаг Modified для импорта")
	p["restoreModified"] = flag("Флаг Modified для Restore")
	p["resolve"] = keys("Объекты, для которых разрешена перезапись")
	p["backupId"] = idProp()
	return p
}
