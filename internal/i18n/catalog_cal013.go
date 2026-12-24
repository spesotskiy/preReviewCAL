package i18n

// Catalog keys for the CAL013 temporary-record Temp prefix rule (AL AA0073 /
// AA0237 port) produced by internal/rules/cal013_temp.go. The Problem variants
// describe the pre-fix state in present tense; the plain ENU / RUS templates
// describe the applied rename or the reason a rename was not performed.
const (
	MsgCAL013Renamed          = "rule.cal013.renamed"
	MsgCAL013Suggest          = "rule.cal013.suggest"
	MsgCAL013TooLong          = "rule.cal013.too-long"
	MsgCAL013Collision        = "rule.cal013.collision"
	MsgCAL013WithBlock        = "rule.cal013.with-block"
	MsgCAL013ImplicitRec      = "rule.cal013.implicit-rec"
	MsgCAL013PartialDiff      = "rule.cal013.partial-diff"
	MsgCAL013ParamNotRenamed  = "rule.cal013.param-not-renamed"
	MsgCAL013GlobalNotRenamed = "rule.cal013.global-not-renamed"
	MsgCAL013NonTempPrefix    = "rule.cal013.non-temp-prefix"
	MsgCAL013AddTemporaryFix  = "rule.cal013.fix-add-temporary"
)

func init() {
	registerCatalog(map[string]Entry{
		MsgCAL013Renamed: {
			ENU:        "renamed temporary record '%s' to '%s' (Temp prefix)",
			RUS:        "временная запись '%s' переименована в '%s' (префикс Temp)",
			ProblemENU: "temporary record '%s' should be renamed to '%s' (Temp prefix)",
			ProblemRUS: "временная запись '%s' должна быть переименована в '%s' (префикс Temp)",
		},
		MsgCAL013Suggest: {
			ENU: "temporary record '%s' should be renamed to '%s' (Temp prefix)",
			RUS: "временная запись '%s' должна быть переименована в '%s' (префикс Temp)",
		},
		MsgCAL013TooLong: {
			ENU: "temporary record '%s' not renamed: '%s' exceeds NAV 30-char limit",
			RUS: "временная запись '%s' не переименована: '%s' превышает лимит NAV в 30 символов",
		},
		MsgCAL013Collision: {
			ENU: "temporary record '%s' not renamed: '%s' collides with an existing name or system function",
			RUS: "временная запись '%s' не переименована: '%s' конфликтует с существующим именем или системной функцией",
		},
		MsgCAL013WithBlock: {
			ENU: "temporary record '%s' not renamed: cannot verify that references inside WITH would keep their meaning",
			RUS: "временная запись '%s' не переименована: не удалось подтвердить, что ссылки внутри WITH сохранят свой смысл",
		},
		MsgCAL013ImplicitRec: {
			ENU: "temporary record '%s' not renamed: renaming to '%s' may conflict with the implicit Rec",
			RUS: "временная запись '%s' не переименована: при переименовании в '%s' возможен конфликт с неявным Rec",
		},
		MsgCAL013PartialDiff: {
			ENU: "temporary record '%s' should be renamed to '%s' but is not renamed in partial diff mode",
			RUS: "временная запись '%s' должна быть переименована в '%s', но в режиме частичного diff не переименовывается",
		},
		MsgCAL013ParamNotRenamed: {
			ENU: "temporary parameter '%s' should be named '%s'; parameters are never renamed automatically",
			RUS: "временный параметр '%s' должен называться '%s'; параметры никогда не переименовываются автоматически",
		},
		MsgCAL013GlobalNotRenamed: {
			ENU: "temporary global record '%s' should be named '%s'; globals are never renamed automatically",
			RUS: "временная глобальная запись '%s' должна называться '%s'; глобальные переменные никогда не переименовываются автоматически",
		},
		MsgCAL013NonTempPrefix: {
			ENU: "record '%s' has the Temp prefix but is not TEMPORARY",
			RUS: "запись '%s' имеет префикс Temp, но не объявлена как TEMPORARY",
		},
		MsgCAL013AddTemporaryFix: {
			ENU: "Add TEMPORARY modifier",
			RUS: "Добавить модификатор TEMPORARY",
		},
	})
}
