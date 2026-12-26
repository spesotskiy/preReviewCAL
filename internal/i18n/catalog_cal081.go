package i18n

// Catalog keys for CAL081 (call-signature): user procedure calls whose
// argument count, omitted argument, VAR argument, argument type or return value
// usage does not match the callee's declaration (check-only).
const (
	MsgCAL081ArgCount            = "rule.cal081.arg-count"
	MsgCAL081MissingArg          = "rule.cal081.missing-arg"
	MsgCAL081VarArgNotAssignable = "rule.cal081.var-arg-not-assignable"
	MsgCAL081ArgTypeMismatch     = "rule.cal081.arg-type-mismatch"
	MsgCAL081VoidInExpr          = "rule.cal081.void-in-expr"
)

func init() {
	registerCatalog(map[string]Entry{
		MsgCAL081ArgCount: {
			ENU: "procedure '%s' expects %d argument(s), got %d",
			RUS: "процедура '%s' ожидает аргументов: %d, передано: %d",
		},
		MsgCAL081MissingArg: {
			ENU: "call to procedure '%s' is missing argument #%d '%s'",
			RUS: "В вызове процедуры '%s' пропущен аргумент №%d '%s'",
		},
		MsgCAL081VarArgNotAssignable: {
			ENU: "argument %d ('%s') of procedure '%s' is passed by VAR and must be a variable or field",
			RUS: "аргумент %d ('%s') процедуры '%s' передаётся по VAR и должен быть переменной или полем",
		},
		MsgCAL081ArgTypeMismatch: {
			ENU: "argument %d ('%s') of procedure '%s' has incompatible type %s (expected %s)",
			RUS: "аргумент %d ('%s') процедуры '%s' имеет несовместимый тип %s (ожидается %s)",
		},
		MsgCAL081VoidInExpr: {
			ENU: "procedure '%s' does not return a value and cannot be used in an expression",
			RUS: "процедура '%s' не возвращает значение и не может использоваться в выражении",
		},
	})
}
