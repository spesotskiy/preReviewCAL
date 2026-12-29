package mrdesc

import (
	"fmt"
	"strings"

	"prereviewcal/internal/config"
)

const maxItemsPerGroup = 10

type renderLabels struct {
	affectedObjects   string
	noChanges         string
	statusAdded       string
	statusModified    string
	statusDeleted     string
	statusRenamed     string
	renamedFrom       string
	catFields         string
	catKeys           string
	catProcedures     string
	catEvents         string
	catTriggers       string
	catControls       string
	catActions        string
	catDataset        string
	catLabels         string
	catElements       string
	catGlobals        string
	catRDLC           string
	catRequestPage    string
	catSections       string
	rdlcChanged       string
	reqPageChanged    string
	actAdded          string
	actRemoved        string
	actModified       string
	actAddedPlural    string
	actRemovedPlural  string
	actModifiedPlural string
	triggerPrefix     string
	publicInterface   string
	publicSignature   string
	moreFormat        string
	otherFiles        string
}

func labelsFor(lang string) renderLabels {
	if strings.EqualFold(strings.TrimSpace(lang), config.LanguageENU) {
		return renderLabels{
			affectedObjects:   "Affected objects",
			noChanges:         "No changes compared to base branch.",
			statusAdded:       "new",
			statusModified:    "modified",
			statusDeleted:     "deleted",
			statusRenamed:     "renamed",
			renamedFrom:       "was",
			catFields:         "Fields",
			catKeys:           "Keys",
			catProcedures:     "Procedures",
			catEvents:         "Events",
			catTriggers:       "Triggers",
			catControls:       "Controls",
			catActions:        "Actions",
			catDataset:        "Dataset",
			catLabels:         "Labels",
			catElements:       "Elements",
			catGlobals:        "Global variables / TextConst",
			catRDLC:           "Layout",
			catRequestPage:    "RequestPage",
			catSections:       "Sections",
			rdlcChanged:       "RDLC layout updated",
			reqPageChanged:    "RequestPage updated",
			actAdded:          "added",
			actRemoved:        "removed",
			actModified:       "modified",
			actAddedPlural:    "added",
			actRemovedPlural:  "removed",
			actModifiedPlural: "modified",
			triggerPrefix:     "triggers",
			publicInterface:   "public interface",
			publicSignature:   "public signature changed",
			moreFormat:        "… and %d more",
			otherFiles:        "Other files",
		}
	}
	return renderLabels{
		affectedObjects:   "Затронутые объекты",
		noChanges:         "Изменений относительно базовой ветки не найдено.",
		statusAdded:       "новый",
		statusModified:    "изменён",
		statusDeleted:     "удалён",
		statusRenamed:     "переименован",
		renamedFrom:       "ранее",
		catFields:         "Поля",
		catKeys:           "Ключи",
		catProcedures:     "Процедуры",
		catEvents:         "События",
		catTriggers:       "Триггеры",
		catControls:       "Контролы",
		catActions:        "Действия",
		catDataset:        "Dataset",
		catLabels:         "Метки (Labels)",
		catElements:       "Элементы",
		catGlobals:        "Глобальные переменные / TextConst",
		catRDLC:           "Макет",
		catRequestPage:    "RequestPage",
		catSections:       "Секции",
		rdlcChanged:       "изменён макет RDLC",
		reqPageChanged:    "изменена секция RequestPage",
		actAdded:          "добавлено",
		actRemoved:        "удалено",
		actModified:       "изменено",
		actAddedPlural:    "добавлены",
		actRemovedPlural:  "удалены",
		actModifiedPlural: "изменены",
		triggerPrefix:     "триггеры",
		publicInterface:   "публичный интерфейс",
		publicSignature:   "изменена публичная сигнатура",
		moreFormat:        "… и ещё %d",
		otherFiles:        "Прочие файлы",
	}
}

// RenderMarkdown renders Summary in compact Variant A format with public
// interface change annotations.
func RenderMarkdown(s Summary, lang string) string {
	l := labelsFor(lang)
	if len(s.Objects) == 0 && len(s.OtherFiles) == 0 {
		return l.noChanges + "\n"
	}

	var b strings.Builder
	if len(s.Objects) > 0 {
		fmt.Fprintf(&b, "## %s (%d)\n", l.affectedObjects, len(s.Objects))
		for _, obj := range s.Objects {
			b.WriteByte('\n')
			fmt.Fprintf(&b, "### %s %d `%s` _(%s)_\n",
				obj.ObjectType, obj.ObjectID, obj.ObjectName, formatObjStatus(obj, l))
			writeObjectBullets(&b, obj, l)
		}
	}

	if len(s.OtherFiles) > 0 {
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "### %s (%d)\n", l.otherFiles, len(s.OtherFiles))
		for _, f := range s.OtherFiles {
			path := f.NewPath
			if path == "" {
				path = f.OldPath
			}
			st := formatStatus(f.Status, l)
			if f.Status == StatusRenamed && f.OldPath != "" && f.OldPath != f.NewPath {
				fmt.Fprintf(&b, "- `%s` _(%s: %s `%s`)_\n", path, st, l.renamedFrom, f.OldPath)
			} else {
				fmt.Fprintf(&b, "- `%s` _(%s)_\n", path, st)
			}
		}
	}

	return b.String()
}

func formatStatus(st ChangeStatus, l renderLabels) string {
	switch st {
	case StatusAdded:
		return l.statusAdded
	case StatusDeleted:
		return l.statusDeleted
	case StatusRenamed:
		return l.statusRenamed
	default:
		return l.statusModified
	}
}

func formatObjStatus(obj ObjectSummary, l renderLabels) string {
	st := formatStatus(obj.Status, l)
	if obj.OldName != "" && obj.OldName != obj.ObjectName {
		return fmt.Sprintf("%s; %s `%s`", st, l.renamedFrom, obj.OldName)
	}
	return st
}

func writeObjectBullets(b *strings.Builder, obj ObjectSummary, l renderLabels) {
	writeCategory(b, l.catFields, obj.Fields, l)
	writeCategory(b, l.catKeys, obj.Keys, l)
	writeCategory(b, l.catProcedures, obj.Procedures, l)
	writeCategory(b, l.catEvents, obj.Events, l)
	writeCategory(b, l.catTriggers, obj.Triggers, l)
	writeCategory(b, l.catControls, obj.Controls, l)
	writeCategory(b, l.catActions, obj.Actions, l)
	writeCategory(b, l.catDataset, obj.Dataset, l)
	writeCategory(b, l.catLabels, obj.Labels, l)
	writeCategory(b, l.catElements, obj.Elements, l)
	if obj.ReqPageDiff {
		fmt.Fprintf(b, "- **%s:** %s\n", l.catRequestPage, l.reqPageChanged)
	}
	if obj.RDLChanged {
		fmt.Fprintf(b, "- **%s:** %s\n", l.catRDLC, l.rdlcChanged)
	}
	writeCategory(b, l.catGlobals, obj.Globals, l)
	if len(obj.OtherSecs) > 0 {
		quoted := make([]string, len(obj.OtherSecs))
		for i, s := range obj.OtherSecs {
			quoted[i] = "`" + s + "`"
		}
		fmt.Fprintf(b, "- **%s:** %s %s\n", l.catSections, l.actModifiedPlural, strings.Join(quoted, ", "))
	}
}

func writeCategory(b *strings.Builder, title string, items []ItemChange, l renderLabels) {
	if len(items) == 0 {
		return
	}
	var added, modified, removed []ItemChange
	for _, it := range items {
		switch it.Action {
		case "added":
			added = append(added, it)
		case "removed":
			removed = append(removed, it)
		default:
			modified = append(modified, it)
		}
	}
	var clauses []string
	if len(added) > 0 {
		clauses = append(clauses, formatActionClause(added, l.actAdded, l.actAddedPlural, l))
	}
	if len(modified) > 0 {
		clauses = append(clauses, formatActionClause(modified, l.actModified, l.actModifiedPlural, l))
	}
	if len(removed) > 0 {
		clauses = append(clauses, formatActionClause(removed, l.actRemoved, l.actRemovedPlural, l))
	}
	fmt.Fprintf(b, "- **%s:** %s\n", title, strings.Join(clauses, "; "))
}

func formatActionClause(items []ItemChange, singular, plural string, l renderLabels) string {
	verb := singular
	if len(items) > 1 {
		verb = plural
	}
	limit := len(items)
	truncated := 0
	if limit > maxItemsPerGroup {
		truncated = limit - maxItemsPerGroup
		limit = maxItemsPerGroup
	}
	parts := make([]string, 0, limit+1)
	for i := 0; i < limit; i++ {
		parts = append(parts, formatItem(items[i], l))
	}
	if truncated > 0 {
		parts = append(parts, fmt.Sprintf(l.moreFormat, truncated))
	}
	return verb + " " + strings.Join(parts, ", ")
}

func formatItem(it ItemChange, l renderLabels) string {
	s := it.Label
	if it.Detail != "" {
		s += fmt.Sprintf(" (%s: %s)", l.triggerPrefix, it.Detail)
	}
	switch {
	case it.PublicSignatureDiff:
		s += fmt.Sprintf(" _(%s)_", l.publicSignature)
	case it.PublicInterface:
		s += fmt.Sprintf(" _(%s)_", l.publicInterface)
	}
	return s
}
