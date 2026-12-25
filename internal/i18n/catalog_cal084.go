package i18n

// Catalog keys for CAL084 (metadata-refs): dangling field references in a
// table's KEYS section, TableRelation properties, and CalcFormula flow-field
// expressions (check-only).
const (
	MsgCAL084KeyFieldNotFound         = "rule.cal084.key-field-not-found"
	MsgCAL084RelationFieldNotFound    = "rule.cal084.relation-field-not-found"
	MsgCAL084CalcFormulaFieldNotFound = "rule.cal084.calcformula-field-not-found"
)

func init() {
	registerCatalog(map[string]Entry{
		MsgCAL084KeyFieldNotFound: {
			ENU: "key references unknown field '%s' in table %d (%s)",
			RUS: "ключ ссылается на неизвестное поле '%s' в таблице %d (%s)",
		},
		MsgCAL084RelationFieldNotFound: {
			ENU: "TableRelation of field '%s' references unknown field '%s' in table %d (%s)",
			RUS: "TableRelation поля '%s' ссылается на неизвестное поле '%s' в таблице %d (%s)",
		},
		MsgCAL084CalcFormulaFieldNotFound: {
			ENU: "CalcFormula of field '%s' references unknown field '%s' in table %d (%s)",
			RUS: "CalcFormula поля '%s' ссылается на неизвестное поле '%s' в таблице %d (%s)",
		},
	})
}
