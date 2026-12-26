package i18n

// Catalog keys for LSP format-diagnostic grouping: one summary diagnostic per
// rule (CAL030-CAL034) when the file reaches the formatGroupThreshold, plus
// the Quick Fix titles offered for the group.
const (
	UILSPFormatGroupCAL030  = "ui.lsp.format-group.cal030"
	UILSPFormatGroupCAL031  = "ui.lsp.format-group.cal031"
	UILSPFormatGroupCAL032  = "ui.lsp.format-group.cal032"
	UILSPFormatGroupCAL033  = "ui.lsp.format-group.cal033"
	UILSPFormatGroupCAL034  = "ui.lsp.format-group.cal034"
	UILSPFormatGroupGeneric = "ui.lsp.format-group.generic"
	UILSPFormatGroupMore    = "ui.lsp.format-group.more"
	UILSPQuickFixRuleInDiff = "ui.lsp.quickfix.format-rule.diff"
	UILSPQuickFixRuleInFile = "ui.lsp.quickfix.format-rule.file"
)

func init() {
	registerCatalog(map[string]Entry{
		UILSPFormatGroupCAL030: {
			ENU: "incorrect code indentation (%d)",
			RUS: "некорректные отступы кода (%d)",
		},
		UILSPFormatGroupCAL031: {
			ENU: "incorrect BEGIN/END placement (%d)",
			RUS: "некорректное расположение BEGIN/END (%d)",
		},
		UILSPFormatGroupCAL032: {
			ENU: "incorrect spacing (%d)",
			RUS: "некорректные пробелы/интервалы (%d)",
		},
		UILSPFormatGroupCAL033: {
			ENU: "C/AL keyword casing (%d)",
			RUS: "регистр ключевых слов C/AL (%d)",
		},
		UILSPFormatGroupCAL034: {
			ENU: "blank lines / semicolons (%d)",
			RUS: "пустые строки / точки с запятой (%d)",
		},
		UILSPFormatGroupGeneric: {
			ENU: "%s (%d)",
			RUS: "%s (%d)",
		},
		UILSPFormatGroupMore: {
			ENU: "...and %d more",
			RUS: "...и ещё %d",
		},
		UILSPQuickFixRuleInDiff: {
			ENU: "Fix %s in changed procedures",
			RUS: "Исправить %s в изменённых процедурах",
		},
		UILSPQuickFixRuleInFile: {
			ENU: "Fix all %s in file",
			RUS: "Исправить все %s во всём файле",
		},
	})
}
