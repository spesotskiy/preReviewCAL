package i18n

// Catalog keys for the CAL015 local VAR type-order rule (AL AA0021 port)
// produced by internal/rules/cal015_var_order.go. The OutOfOrder variants
// describe the pre-fix state in present tense; the Reordered entry describes
// the applied reordering in past tense (ENU/RUS) with present-tense
// ProblemENU/ProblemRUS variants for pre-fix rendering of a fixable finding.
const (
	MsgCAL015OutOfOrder = "rule.cal015.out-of-order"
	MsgCAL015Reordered  = "rule.cal015.reordered"
)

func init() {
	registerCatalog(map[string]Entry{
		MsgCAL015OutOfOrder: {
			ENU: "local variable '%s' is out of type order in VAR block",
			RUS: "локальная переменная '%s' не соответствует порядку типов в блоке VAR",
		},
		MsgCAL015Reordered: {
			ENU:        "reordered local variable '%s' into type order (VAR block sorted by type)",
			RUS:        "локальная переменная '%s' перемещена в соответствии с порядком типов (блок VAR отсортирован по типам)",
			ProblemENU: "local variable '%s' is out of type order in VAR block",
			ProblemRUS: "локальная переменная '%s' не соответствует порядку типов в блоке VAR",
		},
	})
}
