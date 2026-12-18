package i18n

// Catalog keys for CAL069 (AL LC0076): TableRelation source fields must be at
// least as long as the referenced target field.
const (
	MsgCAL069RelationLength = "rule.cal069.relation-length"
)

func init() {
	registerCatalog(map[string]Entry{
		MsgCAL069RelationLength: {
			ENU: "TableRelation source field '%s' with length %d is shorter than target field '%s.%s' with length %d (LC0076)",
			RUS: "Поле '%s' с TableRelation имеет длину %d меньше длины связанного поля '%s.%s' (%d) (LC0076)",
		},
	})
}
