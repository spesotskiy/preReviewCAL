package i18n

// Catalog keys for the CAL025 caption rule (AL AA0448) produced by
// internal/rules/cal025_captions.go. The warning entries describe the
// pre-fix state; the Fixed entries describe the applied replacement in past
// tense (ENU/RUS) and carry present-tense ProblemENU/ProblemRUS variants.
const (
	MsgCAL025FieldName      = "rule.cal025.fieldname-caption"
	MsgCAL025FieldNameFixed = "rule.cal025.fieldname-caption-fixed"
	MsgCAL025TableName      = "rule.cal025.tablename-caption"
	MsgCAL025TableNameFixed = "rule.cal025.tablename-caption-fixed"
)

func init() {
	registerCatalog(map[string]Entry{
		MsgCAL025FieldName: {
			ENU: "%s returns the field name in a substitution argument of ERROR/MESSAGE/CONFIRM; FIELDCAPTION gives the localized caption",
			RUS: "%s в аргументе подстановки ERROR/MESSAGE/CONFIRM возвращает имя поля; FIELDCAPTION возвращает локализованную подпись",
		},
		MsgCAL025FieldNameFixed: {
			ENU:        "%s changed to FIELDCAPTION: the substitution argument of ERROR/MESSAGE/CONFIRM now shows the localized caption",
			RUS:        "%s заменён на FIELDCAPTION: аргумент подстановки ERROR/MESSAGE/CONFIRM теперь показывает локализованную подпись",
			ProblemENU: "%s returns the field name in a substitution argument of ERROR/MESSAGE/CONFIRM; FIELDCAPTION gives the localized caption",
			ProblemRUS: "%s в аргументе подстановки ERROR/MESSAGE/CONFIRM возвращает имя поля; FIELDCAPTION возвращает локализованную подпись",
		},
		MsgCAL025TableName: {
			ENU: "%s returns the table name in a substitution argument of ERROR/MESSAGE/CONFIRM; TABLECAPTION gives the localized caption",
			RUS: "%s в аргументе подстановки ERROR/MESSAGE/CONFIRM возвращает имя таблицы; TABLECAPTION возвращает локализованную подпись",
		},
		MsgCAL025TableNameFixed: {
			ENU:        "%s changed to TABLECAPTION: the substitution argument of ERROR/MESSAGE/CONFIRM now shows the localized caption",
			RUS:        "%s заменён на TABLECAPTION: аргумент подстановки ERROR/MESSAGE/CONFIRM теперь показывает локализованную подпись",
			ProblemENU: "%s returns the table name in a substitution argument of ERROR/MESSAGE/CONFIRM; TABLECAPTION gives the localized caption",
			ProblemRUS: "%s в аргументе подстановки ERROR/MESSAGE/CONFIRM возвращает имя таблицы; TABLECAPTION возвращает локализованную подпись",
		},
	})
}
