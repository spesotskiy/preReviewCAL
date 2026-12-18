package i18n

// Catalog keys for the C/AL Record method checks implemented in
// internal/rules/record_calls.go (CAL022 / AL LC0040, CAL068 / AL LC0050,
// CAL071 / AL LC0078).
const (
	// CAL022 (AL LC0040): missing explicit RunTrigger parameter.
	MsgCAL022RunTriggerMissing = "rule.cal022.run-trigger-missing"
	MsgCAL022RunTriggerFixed   = "rule.cal022.run-trigger-fixed"

	// CAL068 (AL LC0050): filter operator mixed with a placeholder.
	MsgCAL068OperatorPlaceholder = "rule.cal068.operator-placeholder"

	// CAL071 (AL LC0078): explicit RunTrigger=TRUE on a temporary record.
	MsgCAL071TempRunTrigger = "rule.cal071.temp-run-trigger"
)

func init() {
	registerCatalog(map[string]Entry{
		MsgCAL022RunTriggerMissing: {
			ENU: "RunTrigger parameter is omitted in %s; specify FALSE explicitly (LC0040)",
			RUS: "параметр RunTrigger не указан в вызове %s; укажите FALSE явно (LC0040)",
		},
		MsgCAL022RunTriggerFixed: {
			ENU:        "added explicit RunTrigger=FALSE to %s (LC0040)",
			RUS:        "в вызов %s добавлен явный параметр RunTrigger=FALSE (LC0040)",
			ProblemENU: "RunTrigger parameter is omitted in %s; specify FALSE explicitly (LC0040)",
			ProblemRUS: "параметр RunTrigger не указан в вызове %s; укажите FALSE явно (LC0040)",
		},
		MsgCAL068OperatorPlaceholder: {
			ENU: "operator '%s' is used together with placeholder '%s' in SETFILTER filter expression, which has unexpected behavior; use STRSUBSTNO instead (LC0050)",
			RUS: "оператор '%s' используется вместе с плейсхолдером '%s' в выражении фильтра SETFILTER, что даёт неожиданный результат; используйте STRSUBSTNO (LC0050)",
		},
		MsgCAL071TempRunTrigger: {
			ENU: "explicit RunTrigger=TRUE on temporary record '%s' in %s runs table triggers; use FALSE (LC0078)",
			RUS: "явный RunTrigger=TRUE для временной записи '%s' в вызове %s запускает триггеры таблицы; используйте FALSE (LC0078)",
		},
	})
}
