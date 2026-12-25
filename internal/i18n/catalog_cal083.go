package i18n

// Catalog keys for CAL083 (decl-integrity): declaration integrity checks that
// run over the whole object, independent of diff mode.
const (
	MsgCAL083DupVarName      = "rule.cal083.dup-var-name"
	MsgCAL083DupProcName     = "rule.cal083.dup-proc-name"
	MsgCAL083DupDeclID       = "rule.cal083.dup-decl-id"
	MsgCAL083DupFieldID      = "rule.cal083.dup-field-id"
	MsgCAL083DupFieldName    = "rule.cal083.dup-field-name"
	MsgCAL083NameTooLong     = "rule.cal083.name-too-long"
	MsgCAL083FieldLenInvalid = "rule.cal083.field-len-invalid"
)

func init() {
	registerCatalog(map[string]Entry{
		MsgCAL083DupVarName: {
			ENU: "duplicate variable/parameter name '%s' (first declared at line %d)",
			RUS: "повторяющееся имя переменной/параметра '%s' (впервые объявлено в строке %d)",
		},
		MsgCAL083DupProcName: {
			ENU: "duplicate procedure name '%s' (first declared at line %d)",
			RUS: "повторяющееся имя процедуры '%s' (впервые объявлено в строке %d)",
		},
		MsgCAL083DupDeclID: {
			ENU: "duplicate @%d declaration ID on '%s' (first used by '%s' at line %d)",
			RUS: "повторный ID объявления @%d у '%s' (впервые использован у '%s' в строке %d)",
		},
		MsgCAL083DupFieldID: {
			ENU: "duplicate field ID %d in FIELDS (first declared at line %d)",
			RUS: "повторный ID поля %d в FIELDS (впервые объявлен в строке %d)",
		},
		MsgCAL083DupFieldName: {
			ENU: "duplicate field name '%s' in FIELDS (first declared at line %d)",
			RUS: "повторное имя поля '%s' в FIELDS (впервые объявлено в строке %d)",
		},
		MsgCAL083NameTooLong: {
			ENU: "%s name '%s' exceeds NAV 2017 limit of %d characters (length %d)",
			RUS: "имя (%s) '%s' превышает лимит NAV 2017 в %d символов (длина %d)",
		},
		MsgCAL083FieldLenInvalid: {
			ENU: "field '%s' has invalid %s length %d (allowed 1..250 in NAV 2017 tables)",
			RUS: "поле '%s' имеет недопустимую длину %s %d (допустимо 1..250 в таблицах NAV 2017)",
		},
	})
}
