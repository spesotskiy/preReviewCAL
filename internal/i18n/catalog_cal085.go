package i18n

// Catalog keys for CAL085 (syntax-errors): a syntax error reported by the
// internal/syntax CST parser on the check/gitlab-review CLI path.
const (
	MsgCAL085SyntaxError = "rule.cal085.syntax-error"
)

func init() {
	registerCatalog(map[string]Entry{
		MsgCAL085SyntaxError: {
			ENU: "syntax error: %s",
			RUS: "синтаксическая ошибка: %s",
		},
	})
}
