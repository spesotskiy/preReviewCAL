package i18n

// Catalog keys for CAL080 (unresolved-identifier): unknown identifiers, members,
// external calls to LOCAL procedures and invalid Option values (check-only).
const (
	MsgCAL080UnknownIdent  = "rule.cal080.unknown-ident"
	MsgCAL080UnknownMember = "rule.cal080.unknown-member"
	MsgCAL080LocalProcCall = "rule.cal080.local-proc-call"
	MsgCAL080UnknownOption = "rule.cal080.unknown-option"
)

func init() {
	registerCatalog(map[string]Entry{
		MsgCAL080UnknownIdent: {
			ENU: "unknown identifier '%s'",
			RUS: "неизвестный идентификатор '%s'",
		},
		MsgCAL080UnknownMember: {
			ENU: "unknown member '%s' on %s %d (%s)",
			RUS: "неизвестный член '%s' у %s %d (%s)",
		},
		MsgCAL080LocalProcCall: {
			ENU: "procedure '%s' is LOCAL in %s %d (%s) and cannot be called externally",
			RUS: "процедура '%s' является LOCAL в %s %d (%s) и не может вызываться извне",
		},
		MsgCAL080UnknownOption: {
			ENU: "unknown option value '%s'",
			RUS: "неизвестное значение option '%s'",
		},
	})
}
