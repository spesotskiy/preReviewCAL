package i18n

// Catalog keys for CAL070 (AL LC0017): direct assignment to a FlowField field
// without an explanatory comment (check-only).
const (
	MsgCAL070FlowFieldAssign = "rule.cal070.flowfield-assign"
)

func init() {
	registerCatalog(map[string]Entry{
		MsgCAL070FlowFieldAssign: {
			ENU: "do not assign directly to FlowField field '%s' on table '%s' without an explanatory comment (LC0017)",
			RUS: "не присваивайте напрямую значение полю FlowField '%s' таблицы '%s' без поясняющего комментария (LC0017)",
		},
	})
}
