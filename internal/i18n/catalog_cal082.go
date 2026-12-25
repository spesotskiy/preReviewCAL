package i18n

// Catalog keys for CAL082 (type-mismatch): statically provable type
// incompatibilities in assignments, conditions, EXIT values and FOR loops.
const (
	MsgCAL082AssignMismatch   = "rule.cal082.assign-mismatch"
	MsgCAL082ConditionNotBool = "rule.cal082.condition-not-bool"
	MsgCAL082ExitNoReturn     = "rule.cal082.exit-no-return"
	MsgCAL082ExitTypeMismatch = "rule.cal082.exit-type-mismatch"
	MsgCAL082ForVarType       = "rule.cal082.for-var-type"
	MsgCAL082ForBoundType     = "rule.cal082.for-bound-type"
)

func init() {
	registerCatalog(map[string]Entry{
		MsgCAL082AssignMismatch: {
			ENU: "cannot assign %s to %s",
			RUS: "нельзя присвоить %s переменной типа %s",
		},
		MsgCAL082ConditionNotBool: {
			ENU: "%s condition must be Boolean, got %s",
			RUS: "условие %s должно быть типа Boolean, получен %s",
		},
		MsgCAL082ExitNoReturn: {
			ENU: "EXIT with a value in procedure '%s' that has no return type",
			RUS: "EXIT со значением в процедуре '%s', не имеющей типа возврата",
		},
		MsgCAL082ExitTypeMismatch: {
			ENU: "EXIT value type %s is incompatible with return type %s of procedure '%s'",
			RUS: "тип значения EXIT %s несовместим с типом возврата %s процедуры '%s'",
		},
		MsgCAL082ForVarType: {
			ENU: "FOR loop variable cannot have type %s",
			RUS: "переменная цикла FOR не может иметь тип %s",
		},
		MsgCAL082ForBoundType: {
			ENU: "FOR loop bound type %s is incompatible with loop variable type %s",
			RUS: "тип границы цикла FOR %s несовместим с типом переменной цикла %s",
		},
	})
}
