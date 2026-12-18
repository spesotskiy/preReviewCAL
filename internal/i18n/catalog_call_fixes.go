package i18n

// Catalog keys for the call-argument rules CAL023 (AL AA0231: STRSUBSTNO
// wrapped around ERROR / MESSAGE / CONFIRM format arguments) and CAL024 (AL
// LC0012: numeric object IDs in RUN / RUNMODAL / OPEN). Each diagnostic has a
// check-only key (present tense, used when Fixed == false) and an applied-fix
// key (past tense) whose pre-fix form is the check-only key.
const (
	MsgCAL023StrSubstNoBuiltin      = "rule.cal023.strsubstno-builtin"
	MsgCAL023StrSubstNoBuiltinFixed = "rule.cal023.strsubstno-builtin-fixed"
	MsgCAL023StrSubstNoConfirm      = "rule.cal023.strsubstno-confirm"
	MsgCAL023StrSubstNoConfirmFixed = "rule.cal023.strsubstno-confirm-fixed"

	MsgCAL024ObjectID      = "rule.cal024.object-id"
	MsgCAL024ObjectIDFixed = "rule.cal024.object-id-fixed"
)

func init() {
	registerCatalog(map[string]Entry{
		MsgCAL023StrSubstNoBuiltin: {
			ENU: "STRSUBSTNO is redundant in %s(STRSUBSTNO(%s, ...)): pass the format text and its arguments directly (AA0231)",
			RUS: "STRSUBSTNO избыточен в %s(STRSUBSTNO(%s, ...)): передайте текст формата и его аргументы напрямую (AA0231)",
		},
		MsgCAL023StrSubstNoBuiltinFixed: {
			ENU: "STRSUBSTNO removed from %s(STRSUBSTNO(%s, ...)): the format text and its arguments are passed directly (AA0231)",
			RUS: "STRSUBSTNO удалён из %s(STRSUBSTNO(%s, ...)): текст формата и его аргументы переданы напрямую (AA0231)",
		},
		MsgCAL023StrSubstNoConfirm: {
			ENU: "STRSUBSTNO is redundant in CONFIRM(STRSUBSTNO(%s, ...), %s): pass the question, the default and the arguments directly (AA0231)",
			RUS: "STRSUBSTNO избыточен в CONFIRM(STRSUBSTNO(%s, ...), %s): передайте вопрос, значение по умолчанию и аргументы напрямую (AA0231)",
		},
		MsgCAL023StrSubstNoConfirmFixed: {
			ENU: "STRSUBSTNO removed from CONFIRM(STRSUBSTNO(%s, ...), %s): the question is passed directly, the arguments follow the default (AA0231)",
			RUS: "STRSUBSTNO удалён из CONFIRM(STRSUBSTNO(%s, ...), %s): вопрос передан напрямую, аргументы следуют за значением по умолчанию (AA0231)",
		},
		MsgCAL024ObjectID: {
			ENU: "numeric object ID %d in %s.%s() should be replaced by %s (LC0012)",
			RUS: "числовой ID объекта %d в %s.%s() следует заменить на %s (LC0012)",
		},
		MsgCAL024ObjectIDFixed: {
			ENU: "numeric object ID %d in %s.%s() replaced by %s (LC0012)",
			RUS: "числовой ID объекта %d в %s.%s() заменён на %s (LC0012)",
		},
	})
}
