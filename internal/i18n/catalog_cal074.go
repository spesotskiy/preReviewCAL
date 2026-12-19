package i18n

// Catalog keys for CAL074 (AL AA0194): a page action with neither an
// executable OnAction trigger nor a RunObject property (check-only).
const (
	MsgCAL074EmptyAction = "rule.cal074.empty-action"
)

func init() {
	registerCatalog(map[string]Entry{
		MsgCAL074EmptyAction: {
			ENU: "page action '%s' has neither an executable OnAction trigger nor a RunObject property (AA0194)",
			RUS: "действие страницы '%s' не имеет ни исполняемого триггера OnAction, ни свойства RunObject (AA0194)",
		},
	})
}
