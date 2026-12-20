package i18n

// Catalog keys for the CAL001-CAL021 core rule diagnostics produced by
// internal/rules (vars_rules.go, with_rule.go, textconst_rule.go,
// naming_rules.go, parens_rules.go). The ENU templates MUST stay
// byte-identical to the canonical English strings kept in Diagnostic.Message
// (existing tests compare them verbatim); RUS templates must accept the exact
// same format verbs in the same order (verified by i18n_test.go).
//
// Note: the global-variable-vs-system-function collision family in
// naming_rules.go reports under CAL010 but uses dedicated MsgCAL012* keys so
// each full sentence renders naturally in Russian (no English sub-sentence is
// injected via %s).
const (
	// CAL001 (unused-local-var cleanup family, also used by CAL002
	// unused-global-var and by the empty-trigger / empty-procedure checks).
	MsgCAL001UnusedVarRemoved         = "rule.cal001.unused-var-removed"
	MsgCAL001TriggerCommentOnly       = "rule.cal001.trigger-comment-only"
	MsgCAL001TriggerRemoved           = "rule.cal001.trigger-removed"
	MsgCAL001LocalProcRemoved         = "rule.cal001.local-proc-removed"
	MsgCAL001LocalProcCommentOnlyRmvd = "rule.cal001.local-proc-comment-only-removed"
	MsgCAL001GlobalProcEmpty          = "rule.cal001.global-proc-empty"
	MsgCAL001GlobalProcCommentOnly    = "rule.cal001.global-proc-comment-only"
	MsgCAL001LocalProcReferenced      = "rule.cal001.local-proc-referenced"

	// CAL003 (unused-param).
	MsgCAL003UnusedParam = "rule.cal003.unused-param"

	// CAL004 (local-textconst promotion).
	MsgCAL004TextConstReused = "rule.cal004.textconst-reused"
	MsgCAL004SuffixConflict  = "rule.cal004.suffix-conflict"
	MsgCAL004SymbolConflict  = "rule.cal004.symbol-conflict"
	MsgCAL004GlobalConflict  = "rule.cal004.global-conflict"
	MsgCAL004Moved           = "rule.cal004.moved"
	MsgCAL004MovedRenamed    = "rule.cal004.moved-renamed"

	// CAL005 (no-with elimination).
	MsgCAL005InnerWith    = "rule.cal005.inner-with"
	MsgCAL005NoSchema     = "rule.cal005.no-schema"
	MsgCAL005UnknownIdent = "rule.cal005.unknown-idents"
	MsgCAL005Replaced     = "rule.cal005.replaced"

	// CAL006 (hardcoded-textconst lifting).
	MsgCAL006LiteralsLifted = "rule.cal006.literals-lifted"

	// CAL010 (local-var-suffix) and task 1.5 local / Return Value renames.
	MsgCAL010TooLong       = "rule.cal010.too-long"
	MsgCAL010Collision     = "rule.cal010.collision"
	MsgCAL010BuiltinRename = "rule.cal010.builtin-renamed"
	MsgCAL010Renamed       = "rule.cal010.renamed"
	MsgCAL010MissingSuffix = "rule.cal010.missing-suffix"
	MsgCAL010RetTooLong    = "rule.cal010.return-value-too-long"
	MsgCAL010RetCollision  = "rule.cal010.return-value-collision"
	MsgCAL010RetRenamed    = "rule.cal010.return-value-renamed"

	// CAL011 (param-suffix).
	MsgCAL011EventSubSuffix = "rule.cal011.event-subscriber-suffix"
	MsgCAL011TooLong        = "rule.cal011.too-long"
	MsgCAL011Collision      = "rule.cal011.collision"
	MsgCAL011BuiltinRename  = "rule.cal011.builtin-renamed"
	MsgCAL011Renamed        = "rule.cal011.renamed"
	MsgCAL011MissingSuffix  = "rule.cal011.missing-suffix"

	// CAL012 (identifier-casing) and the task 1.5 global-variable collision
	// family (reported under CAL010, see note above).
	MsgCAL012CasingAdjusted         = "rule.cal012.casing-adjusted"
	MsgCAL012GlobalBuiltinShadowed  = "rule.cal012.global-builtin-shadowed"
	MsgCAL012GlobalBuiltinNonCode   = "rule.cal012.global-builtin-non-code-ref"
	MsgCAL012GlobalBuiltinTooLong   = "rule.cal012.global-builtin-too-long"
	MsgCAL012GlobalBuiltinCollision = "rule.cal012.global-builtin-collision"
	MsgCAL012GlobalBuiltinRenamed   = "rule.cal012.global-builtin-renamed"
	MsgCAL012ProcBuiltinCollision   = "rule.cal012.proc-builtin-collision"

	// CAL020 (call-parens).
	MsgCAL020ExitParens  = "rule.cal020.exit-parens"
	MsgCAL020AddedParens = "rule.cal020.added-parens"

	// CAL021 (redundant-parens removal reasons).
	MsgCAL021DuplicateParens       = "rule.cal021.duplicate-parens"
	MsgCAL021RedundantIfParens     = "rule.cal021.redundant-if-parens"
	MsgCAL021RedundantWhileParens  = "rule.cal021.redundant-while-parens"
	MsgCAL021RedundantUntilParens  = "rule.cal021.redundant-until-parens"
	MsgCAL021RedundantAtomicParens = "rule.cal021.redundant-atomic-parens"
)

func init() {
	registerCatalog(map[string]Entry{
		MsgCAL001UnusedVarRemoved: {
			ENU:        "removed unused variable '%s'",
			RUS:        "удалена неиспользуемая переменная '%s'",
			ProblemENU: "unused variable '%s'",
			ProblemRUS: "обнаружена неиспользуемая переменная '%s'",
		},
		MsgCAL001TriggerCommentOnly: {
			ENU: "trigger '%s' in %s section contains only comments and no executable code",
			RUS: "обработчик '%s' в секции %s содержит только комментарии без исполняемого кода",
		},
		MsgCAL001TriggerRemoved: {
			ENU:        "removed empty trigger '%s' from %s section",
			RUS:        "пустой обработчик '%s' удалён из секции %s",
			ProblemENU: "empty trigger '%s' in %s section",
			ProblemRUS: "обнаружен пустой обработчик '%s' в секции %s",
		},
		MsgCAL001LocalProcRemoved: {
			ENU:        "removed unreferenced empty local procedure '%s'",
			RUS:        "удалена неиспользуемая пустая локальная процедура '%s'",
			ProblemENU: "unreferenced empty local procedure '%s'",
			ProblemRUS: "обнаружена неиспользуемая пустая локальная процедура '%s'",
		},
		MsgCAL001LocalProcCommentOnlyRmvd: {
			ENU:        "removed unreferenced comment-only local procedure '%s'",
			RUS:        "удалена неиспользуемая локальная процедура '%s', содержащая только комментарии",
			ProblemENU: "unreferenced comment-only local procedure '%s'",
			ProblemRUS: "обнаружена неиспользуемая локальная процедура '%s', содержащая только комментарии",
		},
		MsgCAL001GlobalProcEmpty: {
			ENU: "global procedure '%s' contains no executable code",
			RUS: "глобальная процедура '%s' не содержит исполняемого кода",
		},
		MsgCAL001GlobalProcCommentOnly: {
			ENU: "global procedure '%s' contains only comments and no executable code",
			RUS: "глобальная процедура '%s' содержит только комментарии без исполняемого кода",
		},
		MsgCAL001LocalProcReferenced: {
			ENU: "local procedure '%s' contains no executable code but is still referenced",
			RUS: "локальная процедура '%s' не содержит исполняемого кода, но на неё остались ссылки",
		},

		MsgCAL003UnusedParam: {
			ENU: "unused parameter '%s' in procedure '%s'",
			RUS: "неиспользуемый параметр '%s' в процедуре '%s'",
		},

		MsgCAL004TextConstReused: {
			ENU:        "removed local TextConst '%s'; references point to global '%s'",
			RUS:        "локальный TextConst '%s' удалён; ссылки указывают на глобальный '%s'",
			ProblemENU: "local TextConst '%s' duplicates global '%s' and should reuse it",
			ProblemRUS: "локальная TextConst '%s' дублирует глобальную '%s' и должна использовать её",
		},
		MsgCAL004SuffixConflict: {
			ENU: "local TextConst '%s' conflicts with global '%s' after stripping suffix '%s'; not moved automatically",
			RUS: "локальный TextConst '%s' конфликтует с глобальным '%s' после снятия суффикса '%s'; не перемещён автоматически",
		},
		MsgCAL004SymbolConflict: {
			ENU: "local TextConst '%s' name '%s' (suffix '%s' stripped) conflicts with an existing symbol; not moved automatically",
			RUS: "локальный TextConst '%s': имя '%s' (суффикс '%s' снят) конфликтует с существующим символом; не перемещён автоматически",
		},
		MsgCAL004GlobalConflict: {
			ENU: "local TextConst '%s' conflicts with existing global variable; not moved automatically",
			RUS: "локальный TextConst '%s' конфликтует с существующей глобальной переменной; не перемещён автоматически",
		},
		MsgCAL004Moved: {
			ENU:        "moved local TextConst '%s' to global VAR",
			RUS:        "локальный TextConst '%s' перемещён в глобальный VAR",
			ProblemENU: "local TextConst '%s' must be declared in global VAR",
			ProblemRUS: "локальная TextConst '%s' должна быть в глобальном VAR",
		},
		MsgCAL004MovedRenamed: {
			ENU:        "moved local TextConst '%s' to global VAR as '%s'",
			RUS:        "локальный TextConst '%s' перемещён в глобальный VAR под именем '%s'",
			ProblemENU: "local TextConst '%s' must be declared in global VAR (rename to '%s')",
			ProblemRUS: "локальная TextConst '%s' должна быть в глобальном VAR (переименовать в '%s')",
		},

		MsgCAL005InnerWith: {
			ENU: "WITH %s DO not expanded: it contains an inner WITH block that could not be eliminated",
			RUS: "конструкция WITH %s DO не раскрыта: внутри есть вложенный блок WITH, который не удалось устранить",
		},
		MsgCAL005NoSchema: {
			ENU: "WITH %s DO not expanded: schema of the target object was not found in --symbols-dir",
			RUS: "конструкция WITH %s DO не раскрыта: схема целевого объекта не найдена в --symbols-dir",
		},
		MsgCAL005UnknownIdent: {
			ENU: "WITH %s DO not expanded: %s not found in schema of %s %d (--symbols-dir)",
			RUS: "конструкция WITH %s DO не раскрыта: %s не найдены в схеме %s %d (--symbols-dir)",
		},
		MsgCAL005Replaced: {
			ENU:        "replaced WITH %s DO with explicit %s. qualifiers",
			RUS:        "конструкция WITH %s DO заменена явными квалификаторами %s.",
			ProblemENU: "avoid WITH %s DO; use explicit %s. qualifiers",
			ProblemRUS: "конструкция WITH %s DO должна быть заменена явными квалификаторами %s.",
		},

		MsgCAL006LiteralsLifted: {
			ENU:        "moved %d hardcoded string literal(s) to global TextConst (%d new declaration(s))",
			RUS:        "перенесено %d строковых литерал(ов) с жёстко заданным текстом в глобальные TextConst (новых объявлений: %d)",
			ProblemENU: "found %d hardcoded string literal(s) to extract to global TextConst (%d new declaration(s))",
			ProblemRUS: "обнаружено %d строковых литерал(ов) с жёстко заданным текстом для переноса в глобальные TextConst (новых объявлений: %d)",
		},

		MsgCAL010TooLong: {
			ENU: "local variable '%s' missing '%s' suffix, but '%s' exceeds NAV 30-char limit",
			RUS: "у локальной переменной '%s' нет суффикса '%s', но имя '%s' превышает лимит NAV в 30 символов",
		},
		MsgCAL010Collision: {
			ENU: "local variable '%s' cannot be renamed to '%s' due to name collision",
			RUS: "локальную переменную '%s' нельзя переименовать в '%s' из-за конфликта имён",
		},
		MsgCAL010BuiltinRename: {
			ENU:        "renamed local variable '%s' to '%s': name collided with system function '%s'",
			RUS:        "локальная переменная '%s' переименована в '%s': имя конфликтовало с системной функцией '%s'",
			ProblemENU: "local variable '%[1]s' collides with system function '%[3]s' (rename to '%[2]s')",
			ProblemRUS: "локальная переменная '%[1]s' конфликтует с системной функцией '%[3]s' (переименовать в '%[2]s')",
		},
		MsgCAL010Renamed: {
			ENU:        "renamed local variable '%s' to '%s'",
			RUS:        "локальная переменная '%s' переименована в '%s'",
			ProblemENU: "local variable '%s' should be renamed to '%s'",
			ProblemRUS: "локальную переменную '%s' следует переименовать в '%s'",
		},
		MsgCAL010MissingSuffix: {
			ENU: "local variable '%s' is missing suffix '%s' (rename to '%s')",
			RUS: "локальная переменная '%s' не имеет суффикса '%s' (переименовать в '%s')",
		},
		MsgCAL010RetTooLong: {
			ENU: "Return Value '%s' collides with system function '%s', but '%s' exceeds NAV 30-char limit; not renamed",
			RUS: "Return Value '%s' конфликтует с системной функцией '%s', но имя '%s' превышает лимит NAV в 30 символов; не переименовано",
		},
		MsgCAL010RetCollision: {
			ENU: "Return Value '%s' collides with system function '%s', but '%s' is already in use; not renamed",
			RUS: "Return Value '%s' конфликтует с системной функцией '%s', но имя '%s' уже занято; не переименовано",
		},
		MsgCAL010RetRenamed: {
			ENU:        "renamed Return Value '%s' to '%s': name collided with system function '%s'",
			RUS:        "Return Value '%s' переименован в '%s': имя конфликтовало с системной функцией '%s'",
			ProblemENU: "Return Value '%[1]s' collides with system function '%[3]s' (rename to '%[2]s')",
			ProblemRUS: "Return Value '%[1]s' конфликтует с системной функцией '%[3]s' (переименовать в '%[2]s')",
		},

		MsgCAL011EventSubSuffix: {
			ENU: "EventSubscriber '%s' parameter '%s' does not end with '%s' (not auto-fixed to preserve event binding)",
			RUS: "параметр '%s' EventSubscriber '%s' не оканчивается на '%s' (не исправлено автоматически, чтобы сохранить привязку события)",
		},
		MsgCAL011TooLong: {
			ENU: "parameter '%s' missing '%s' suffix, but '%s' exceeds NAV 30-char limit",
			RUS: "у параметра '%s' нет суффикса '%s', но имя '%s' превышает лимит NAV в 30 символов",
		},
		MsgCAL011Collision: {
			ENU: "parameter '%s' cannot be renamed to '%s' due to name collision",
			RUS: "параметр '%s' нельзя переименовать в '%s' из-за конфликта имён",
		},
		MsgCAL011BuiltinRename: {
			ENU:        "renamed parameter '%s' to '%s': name collided with system function '%s'",
			RUS:        "параметр '%s' переименован в '%s': имя конфликтовало с системной функцией '%s'",
			ProblemENU: "parameter '%[1]s' collides with system function '%[3]s' (rename to '%[2]s')",
			ProblemRUS: "параметр '%[1]s' конфликтует с системной функцией '%[3]s' (переименовать в '%[2]s')",
		},
		MsgCAL011Renamed: {
			ENU:        "renamed parameter '%s' to '%s'",
			RUS:        "параметр '%s' переименован в '%s'",
			ProblemENU: "parameter '%s' should be renamed to '%s'",
			ProblemRUS: "параметр '%s' следует переименовать в '%s'",
		},
		MsgCAL011MissingSuffix: {
			ENU: "parameter '%s' is missing suffix '%s' (rename to '%s')",
			RUS: "параметр '%s' не имеет суффикса '%s' (переименовать в '%s')",
		},

		MsgCAL012CasingAdjusted: {
			ENU:        "adjusted identifier casing '%s' -> '%s'",
			RUS:        "регистр идентификатора '%s' исправлен на '%s'",
			ProblemENU: "identifier '%s' has incorrect casing (expected '%s')",
			ProblemRUS: "неверный регистр идентификатора '%s' (ожидается '%s')",
		},
		MsgCAL012GlobalBuiltinShadowed: {
			ENU: "global variable '%s' collides with system function '%s', but the name is shadowed by a procedure or a local/parameter declaration; not renamed automatically",
			RUS: "глобальная переменная '%s' конфликтует с системной функцией '%s', но это имя перекрывается процедурой или объявлением локальной переменной/параметра; не переименовано автоматически",
		},
		MsgCAL012GlobalBuiltinNonCode: {
			ENU: "global variable '%s' collides with system function '%s', but the name is referenced from non-code sections (SourceExpr, controls, elements); not renamed automatically",
			RUS: "глобальная переменная '%s' конфликтует с системной функцией '%s', но имя используется в не-кодовых секциях (SourceExpr, controls, elements); не переименовано автоматически",
		},
		MsgCAL012GlobalBuiltinTooLong: {
			ENU: "global variable '%s' collides with system function '%s', but '%s' exceeds NAV 30-char limit; not renamed automatically",
			RUS: "глобальная переменная '%s' конфликтует с системной функцией '%s', но имя '%s' превышает лимит NAV в 30 символов; не переименовано автоматически",
		},
		MsgCAL012GlobalBuiltinCollision: {
			ENU: "global variable '%s' collides with system function '%s', but '%s' collides with an existing name; not renamed automatically",
			RUS: "глобальная переменная '%s' конфликтует с системной функцией '%s', но имя '%s' уже занято существующим символом; не переименовано автоматически",
		},
		MsgCAL012GlobalBuiltinRenamed: {
			ENU:        "renamed global variable '%s' to '%s': name collided with system function '%s'",
			RUS:        "глобальная переменная '%s' переименована в '%s': имя конфликтовало с системной функцией '%s'",
			ProblemENU: "global variable '%[1]s' collides with system function '%[3]s' (rename to '%[2]s')",
			ProblemRUS: "глобальная переменная '%[1]s' конфликтует с системной функцией '%[3]s' (переименовать в '%[2]s')",
		},
		MsgCAL012ProcBuiltinCollision: {
			ENU: "procedure '%s' collides with system function '%s'",
			RUS: "процедура '%s' конфликтует с системной функцией '%s'",
		},

		MsgCAL020ExitParens: {
			ENU:        "removed empty parentheses from EXIT()",
			RUS:        "пустые скобки у EXIT() удалены",
			ProblemENU: "EXIT() has redundant empty parentheses (use EXIT)",
			ProblemRUS: "лишние пустые скобки у EXIT() (используйте EXIT)",
		},
		MsgCAL020AddedParens: {
			ENU:        "added () to zero-argument call '%s'",
			RUS:        "к вызову '%s' без аргументов добавлены ()",
			ProblemENU: "zero-argument call '%s' is missing parentheses ()",
			ProblemRUS: "у вызова '%s' без аргументов отсутствуют скобки ()",
		},

		MsgCAL021DuplicateParens: {
			ENU:        "removed duplicate parentheses",
			RUS:        "дублирующиеся скобки удалены",
			ProblemENU: "duplicate parentheses",
			ProblemRUS: "обнаружены дублирующиеся скобки",
		},
		MsgCAL021RedundantIfParens: {
			ENU:        "removed redundant outer parentheses in IF condition",
			RUS:        "избыточные внешние скобки в условии IF удалены",
			ProblemENU: "redundant outer parentheses in IF condition",
			ProblemRUS: "избыточные внешние скобки в условии IF",
		},
		MsgCAL021RedundantWhileParens: {
			ENU:        "removed redundant outer parentheses in WHILE condition",
			RUS:        "избыточные внешние скобки в условии WHILE удалены",
			ProblemENU: "redundant outer parentheses in WHILE condition",
			ProblemRUS: "избыточные внешние скобки в условии WHILE",
		},
		MsgCAL021RedundantUntilParens: {
			ENU:        "removed redundant outer parentheses in UNTIL condition",
			RUS:        "избыточные внешние скобки в условии UNTIL удалены",
			ProblemENU: "redundant outer parentheses in UNTIL condition",
			ProblemRUS: "избыточные внешние скобки в условии UNTIL",
		},
		MsgCAL021RedundantAtomicParens: {
			ENU:        "removed redundant parentheses around atomic expression",
			RUS:        "избыточные скобки вокруг атомарного выражения удалены",
			ProblemENU: "redundant parentheses around atomic expression",
			ProblemRUS: "избыточные скобки вокруг атомарного выражения",
		},
	})
}
