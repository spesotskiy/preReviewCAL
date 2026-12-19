package i18n

// Catalog keys for the CAL014 TextConst suffix rule produced by
// internal/rules/cal014_textconst_suffix.go. The warning entry describes the
// pre-fix state; the Renamed entry describes the applied rename in past tense
// (ENU/RUS) and carries present-tense ProblemENU/ProblemRUS variants.
const (
	MsgCAL014SuffixMissing = "rule.cal014.suffix-missing"
	MsgCAL014Renamed       = "rule.cal014.renamed"
)

func init() {
	registerCatalog(map[string]Entry{
		MsgCAL014SuffixMissing: {
			ENU: "TextConst '%s' is used only as %s text and should be renamed to '%s'",
			RUS: "TextConst '%s' используется только как текст для %s и должен быть переименован в '%s'",
		},
		MsgCAL014Renamed: {
			ENU:        "TextConst '%[1]s' renamed to '%[3]s' for %[2]s text: all references updated",
			RUS:        "TextConst '%[1]s' переименован в '%[3]s' для текста %[2]s: все ссылки обновлены",
			ProblemENU: "TextConst '%s' is used only as %s text and should be renamed to '%s'",
			ProblemRUS: "TextConst '%s' используется только как текст для %s и должен быть переименован в '%s'",
		},
	})
}
