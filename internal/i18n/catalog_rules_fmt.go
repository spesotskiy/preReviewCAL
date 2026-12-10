package i18n

// Catalog keys for the CAL030-CAL041 formatting, cleanup and uniqueness-fix
// diagnostics (internal/rules: format_rules, line_wrap, begin_end_cleanup,
// case_cleanup, comments_rules, cal040, duplicate_name_rule).
//
// The ENU templates MUST stay byte-identical to the canonical English strings
// these rules emitted before localization (existing tests compare them, and
// Diagnostic.Message keeps this rendering). C/AL keywords and element kinds
// (VAR, CODE, BEGIN ... END, CASE, ELSE, IN, Table, Control, Anchor, ...) and
// the em dash U+2014 in CAL040 strings are intentionally preserved.
//
// CAL041 note: pre-localization the rule spliced English fragments ('where'
// scope descriptions, conflict reasons, symbol kinds) into its sentences. Each
// (action, scope, reason, plurality) combination now has its own key so the
// RUS templates are complete, natural Russian sentences.
const (
	// CAL030 - indentation and line length.
	MsgCAL030FormattedGlobalVar = "rule.cal030.formatted-global-var"
	MsgCAL030FixedCodeIndent    = "rule.cal030.fixed-code-indent"
	MsgCAL030WrappedLines       = "rule.cal030.wrapped-lines"
	MsgCAL030LineExceedsLimit   = "rule.cal030.line-exceeds-limit"

	// CAL031 - BEGIN/END placement.
	MsgCAL031AdjustedBeginPlacement = "rule.cal031.adjusted-begin-placement"
	MsgCAL031FormattedInList        = "rule.cal031.formatted-in-list"
	MsgCAL031RemovedBeginEnd        = "rule.cal031.removed-begin-end"

	// CAL032 - spacing.
	MsgCAL032NormalizedSpacing = "rule.cal032.normalized-spacing"

	// CAL033 - keyword casing.
	MsgCAL033UppercasedKeywords      = "rule.cal033.uppercased-keywords"
	MsgCAL033UppercasedHeaderKeyword = "rule.cal033.uppercased-header-keywords"

	// CAL034 - blank lines, semicolons and empty CASE cleanup.
	MsgCAL034CleanedSemicolonsBlanks = "rule.cal034.cleaned-semicolons-blank-lines"
	MsgCAL034RemovedEmptyCase        = "rule.cal034.removed-empty-case"
	MsgCAL034RemovedEmptyCaseElse    = "rule.cal034.removed-empty-case-else"
	MsgCAL034RemovedEmptyCaseBranch  = "rule.cal034.removed-empty-case-branch"
	MsgCAL034EmptyCaseKept           = "rule.cal034.empty-case-kept"

	// CAL035 - commented code and code-marker pairs.
	MsgCAL035RemovedBlockComments = "rule.cal035.removed-block-comments"
	MsgCAL035RemovedCommentedCode = "rule.cal035.removed-commented-code"
	MsgCAL035RemovedMarkerPairs   = "rule.cal035.removed-marker-pairs"

	// CAL040 - numeric ID renumbering (diagnostics inside one object).
	MsgCAL040RenumberedFileRename = "rule.cal040.renumbered-file-rename"
	MsgCAL040Renumbered           = "rule.cal040.renumbered"
	MsgCAL040AmbiguousRef         = "rule.cal040.ambiguous-ref"
	MsgCAL040OutsideChangedRef    = "rule.cal040.outside-changed-ref"

	// CAL041 - pure duplicate removals, per declaration scope.
	MsgCAL041RemovedGlobal    = "rule.cal041.removed.global"
	MsgCAL041RemovedProcVar   = "rule.cal041.removed.proc-var"
	MsgCAL041RemovedProcParam = "rule.cal041.removed.proc-param"
	MsgCAL041RemovedTrigVar   = "rule.cal041.removed.trig-var"
	MsgCAL041RemovedCode      = "rule.cal041.removed.code"

	// CAL041 - conflicting duplicates renamed via renameSuffix.
	MsgCAL041RenamedGlobal    = "rule.cal041.renamed.global"
	MsgCAL041RenamedProcVar   = "rule.cal041.renamed.proc-var"
	MsgCAL041RenamedProcParam = "rule.cal041.renamed.proc-param"
	MsgCAL041RenamedTrigVar   = "rule.cal041.renamed.trig-var"

	// CAL041 - conflicting duplicates not fixed, per scope and reason.
	MsgCAL041ConflictGlobalDiffer    = "rule.cal041.conflict.global.differ"
	MsgCAL041ConflictGlobalSuffix    = "rule.cal041.conflict.global.suffix"
	MsgCAL041ConflictProcVarDiffer   = "rule.cal041.conflict.proc-var.differ"
	MsgCAL041ConflictProcVarSuffix   = "rule.cal041.conflict.proc-var.suffix"
	MsgCAL041ConflictProcParamDiffer = "rule.cal041.conflict.proc-param.differ"
	MsgCAL041ConflictProcParamSuffix = "rule.cal041.conflict.proc-param.suffix"
	MsgCAL041ConflictTrigVarDiffer   = "rule.cal041.conflict.trig-var.differ"
	MsgCAL041ConflictTrigVarSuffix   = "rule.cal041.conflict.trig-var.suffix"
	MsgCAL041ConflictCodeDiffer      = "rule.cal041.conflict.code.differ"
	MsgCAL041ConflictCodeSuffix      = "rule.cal041.conflict.code.suffix"

	// CAL041 - duplicate procedure renamed (CODE section).
	MsgCAL041ProcRenamed = "rule.cal041.proc-renamed"

	// CAL041 - references that were NOT updated. The outside-references warning
	// keys encode the symbol kind and plurality exactly as the previous English
	// composition produced them ("reference"/"references", "line"/"lines"; the
	// "+N more" tail can only occur together with the plural forms).
	MsgCAL041OutPropsRef = "rule.cal041.outside.props-ref"
	MsgCAL041OutDeclOne  = "rule.cal041.outside.decl-one"
	MsgCAL041OutDeclMany = "rule.cal041.outside.decl-many"
	MsgCAL041OutDeclMore = "rule.cal041.outside.decl-many-more"
	MsgCAL041OutProcOne  = "rule.cal041.outside.proc-one"
	MsgCAL041OutProcMany = "rule.cal041.outside.proc-many"
	MsgCAL041OutProcMore = "rule.cal041.outside.proc-many-more"

	// CAL041 - shadowing warnings, per (unit kind, declaration kind).
	MsgCAL041ShadowProcParam = "rule.cal041.shadow.proc-param"
	MsgCAL041ShadowProcVar   = "rule.cal041.shadow.proc-var"
	MsgCAL041ShadowTrigVar   = "rule.cal041.shadow.trig-var"
)

func init() {
	registerCatalog(map[string]Entry{
		// CAL030.
		MsgCAL030FormattedGlobalVar: {
			ENU: "formatted global VAR section",
			RUS: "отформатирован раздел глобальных переменных VAR",
		},
		MsgCAL030FixedCodeIndent: {
			ENU: "fixed code indentation",
			RUS: "исправлены отступы кода",
		},
		MsgCAL030WrappedLines: {
			ENU: "wrapped lines exceeding %d characters",
			RUS: "строки длиннее %d символов перенесены",
		},
		MsgCAL030LineExceedsLimit: {
			ENU: "line exceeds %d-character limit (%d chars) and could not be wrapped automatically",
			RUS: "длина строки превышает лимит %d символов (сейчас %d симв.) и не может быть перенесена автоматически",
		},

		// CAL031.
		MsgCAL031AdjustedBeginPlacement: {
			ENU: "adjusted BEGIN placement",
			RUS: "скорректировано расположение BEGIN",
		},
		MsgCAL031FormattedInList: {
			ENU: "formatted multiline/long IN list",
			RUS: "отформатирован многострочный/длинный список IN",
		},
		MsgCAL031RemovedBeginEnd: {
			ENU: "removed unnecessary BEGIN ... END around a single statement",
			RUS: "удалена избыточная конструкция BEGIN ... END вокруг единственного оператора",
		},

		// CAL032.
		MsgCAL032NormalizedSpacing: {
			ENU: "normalized spacing",
			RUS: "интервалы приведены в порядок",
		},

		// CAL033.
		MsgCAL033UppercasedKeywords: {
			ENU: "uppercased C/AL keywords",
			RUS: "ключевые слова C/AL записаны заглавными буквами",
		},
		MsgCAL033UppercasedHeaderKeyword: {
			ENU: "uppercased C/AL keywords in procedure header",
			RUS: "ключевые слова C/AL в заголовке процедуры записаны заглавными буквами",
		},

		// CAL034.
		MsgCAL034CleanedSemicolonsBlanks: {
			ENU: "cleaned duplicate semicolons / extra blank lines",
			RUS: "устранены дублирующиеся точки с запятой / лишние пустые строки",
		},
		MsgCAL034RemovedEmptyCase: {
			ENU: "removed empty CASE ... END construct",
			RUS: "удалена пустая конструкция CASE ... END",
		},
		MsgCAL034RemovedEmptyCaseElse: {
			ENU: "removed empty ELSE section in CASE",
			RUS: "удалена пустая секция ELSE в CASE",
		},
		MsgCAL034RemovedEmptyCaseBranch: {
			ENU: "removed empty CASE branch '%s'",
			RUS: "удалена пустая ветка CASE '%s'",
		},
		MsgCAL034EmptyCaseKept: {
			ENU: "empty CASE at line %d was NOT removed: its selector '%s' may contain a call with side effects",
			RUS: "пустой CASE в строке %d НЕ удалён: его селектор '%s' может содержать вызов с побочными эффектами",
		},

		// CAL035.
		MsgCAL035RemovedBlockComments: {
			ENU: "removed %d standalone block comment(s) { ... }",
			RUS: "удалены автономные блочные комментарии { ... } (%d)",
		},
		MsgCAL035RemovedCommentedCode: {
			ENU: "removed %d commented-out code line(s)",
			RUS: "удалены закомментированные строки кода (%d)",
		},
		MsgCAL035RemovedMarkerPairs: {
			ENU: "removed %d empty code-marker pair(s) << / >>",
			RUS: "удалены пустые пары маркеров кода << / >> (%d)",
		},

		// CAL040. %s is the object/element kind (Table, Page, Control, Anchor,
		// ...), kept verbatim in both languages like in catalog_uniqueness.go.
		MsgCAL040RenumberedFileRename: {
			ENU: "duplicate %s ID %d — renumbered to %d (file rename: %s)",
			RUS: "дубликат %s ID %d — перенумерован в %d (переименование файла: %s)",
		},
		MsgCAL040Renumbered: {
			ENU: "duplicate %s ID %d — renumbered to %d",
			RUS: "дубликат %s ID %d — перенумерован в %d",
		},
		MsgCAL040AmbiguousRef: {
			ENU: "reference to %s ID %d is ambiguous after renumbering to %d — verify manually",
			RUS: "ссылка на %s ID %d стала неоднозначной после перенумерации в %d — проверьте вручную",
		},
		MsgCAL040OutsideChangedRef: {
			ENU: "reference to %s ID %d — outside changed code, update manually (object renumbered to %d)",
			RUS: "ссылка на %s ID %d — вне изменённого кода, обновите вручную (объект перенумерован в %d)",
		},

		// CAL041 - removals.
		MsgCAL041RemovedGlobal: {
			ENU: "duplicate declaration of '%s' removed (global VAR)",
			RUS: "дубликат объявления '%s' удалён (глобальная VAR)",
		},
		MsgCAL041RemovedProcVar: {
			ENU: "duplicate declaration of '%s' removed (local VAR of procedure '%s')",
			RUS: "дубликат объявления '%s' удалён (локальная VAR процедуры '%s')",
		},
		MsgCAL041RemovedProcParam: {
			ENU: "duplicate declaration of '%s' removed (parameters of procedure '%s')",
			RUS: "дубликат объявления '%s' удалён (параметры процедуры '%s')",
		},
		MsgCAL041RemovedTrigVar: {
			ENU: "duplicate declaration of '%s' removed (local VAR of trigger '%s')",
			RUS: "дубликат объявления '%s' удалён (локальная VAR триггера '%s')",
		},
		MsgCAL041RemovedCode: {
			ENU: "duplicate declaration of '%s' removed (CODE section)",
			RUS: "дубликат объявления '%s' удалён (секция CODE)",
		},

		// CAL041 - renames.
		MsgCAL041RenamedGlobal: {
			ENU: "duplicate declaration of '%s' renamed to '%s' (global VAR)",
			RUS: "дубликат объявления '%s' переименован в '%s' (глобальная VAR)",
		},
		MsgCAL041RenamedProcVar: {
			ENU: "duplicate declaration of '%s' renamed to '%s' (local VAR of procedure '%s')",
			RUS: "дубликат объявления '%s' переименован в '%s' (локальная VAR процедуры '%s')",
		},
		MsgCAL041RenamedProcParam: {
			ENU: "duplicate declaration of '%s' renamed to '%s' (parameters of procedure '%s')",
			RUS: "дубликат объявления '%s' переименован в '%s' (параметры процедуры '%s')",
		},
		MsgCAL041RenamedTrigVar: {
			ENU: "duplicate declaration of '%s' renamed to '%s' (local VAR of trigger '%s')",
			RUS: "дубликат объявления '%s' переименован в '%s' (локальная VAR триггера '%s')",
		},

		// CAL041 - conflicts left unfixed.
		MsgCAL041ConflictGlobalDiffer: {
			ENU: "duplicate declaration of '%s' conflicts with the declaration at line %d (global VAR): definitions differ; not fixed automatically",
			RUS: "дубликат объявления '%s' конфликтует с объявлением в строке %d (глобальная VAR): определения различаются; автоматическое исправление не выполнено",
		},
		MsgCAL041ConflictGlobalSuffix: {
			ENU: "duplicate declaration of '%s' conflicts with the declaration at line %d (global VAR): rename suffix %q would collide with an existing symbol; not fixed automatically",
			RUS: "дубликат объявления '%s' конфликтует с объявлением в строке %d (глобальная VAR): суффикс переименования %q столкнулся бы с существующим символом; автоматическое исправление не выполнено",
		},
		MsgCAL041ConflictProcVarDiffer: {
			ENU: "duplicate declaration of '%s' conflicts with the declaration at line %d (local VAR of procedure '%s'): definitions differ; not fixed automatically",
			RUS: "дубликат объявления '%s' конфликтует с объявлением в строке %d (локальная VAR процедуры '%s'): определения различаются; автоматическое исправление не выполнено",
		},
		MsgCAL041ConflictProcVarSuffix: {
			ENU: "duplicate declaration of '%s' conflicts with the declaration at line %d (local VAR of procedure '%s'): rename suffix %q would collide with an existing symbol; not fixed automatically",
			RUS: "дубликат объявления '%s' конфликтует с объявлением в строке %d (локальная VAR процедуры '%s'): суффикс переименования %q столкнулся бы с существующим символом; автоматическое исправление не выполнено",
		},
		MsgCAL041ConflictProcParamDiffer: {
			ENU: "duplicate declaration of '%s' conflicts with the declaration at line %d (parameters of procedure '%s'): definitions differ; not fixed automatically",
			RUS: "дубликат объявления '%s' конфликтует с объявлением в строке %d (параметры процедуры '%s'): определения различаются; автоматическое исправление не выполнено",
		},
		MsgCAL041ConflictProcParamSuffix: {
			ENU: "duplicate declaration of '%s' conflicts with the declaration at line %d (parameters of procedure '%s'): rename suffix %q would collide with an existing symbol; not fixed automatically",
			RUS: "дубликат объявления '%s' конфликтует с объявлением в строке %d (параметры процедуры '%s'): суффикс переименования %q столкнулся бы с существующим символом; автоматическое исправление не выполнено",
		},
		MsgCAL041ConflictTrigVarDiffer: {
			ENU: "duplicate declaration of '%s' conflicts with the declaration at line %d (local VAR of trigger '%s'): definitions differ; not fixed automatically",
			RUS: "дубликат объявления '%s' конфликтует с объявлением в строке %d (локальная VAR триггера '%s'): определения различаются; автоматическое исправление не выполнено",
		},
		MsgCAL041ConflictTrigVarSuffix: {
			ENU: "duplicate declaration of '%s' conflicts with the declaration at line %d (local VAR of trigger '%s'): rename suffix %q would collide with an existing symbol; not fixed automatically",
			RUS: "дубликат объявления '%s' конфликтует с объявлением в строке %d (локальная VAR триггера '%s'): суффикс переименования %q столкнулся бы с существующим символом; автоматическое исправление не выполнено",
		},
		MsgCAL041ConflictCodeDiffer: {
			ENU: "duplicate declaration of '%s' conflicts with the declaration at line %d (CODE section): definitions differ; not fixed automatically",
			RUS: "дубликат объявления '%s' конфликтует с объявлением в строке %d (секция CODE): определения различаются; автоматическое исправление не выполнено",
		},
		MsgCAL041ConflictCodeSuffix: {
			ENU: "duplicate declaration of '%s' conflicts with the declaration at line %d (CODE section): rename suffix %q would collide with an existing symbol; not fixed automatically",
			RUS: "дубликат объявления '%s' конфликтует с объявлением в строке %d (секция CODE): суффикс переименования %q столкнулся бы с существующим символом; автоматическое исправление не выполнено",
		},

		// CAL041 - procedure rename.
		MsgCAL041ProcRenamed: {
			ENU: "duplicate procedure '%s' conflicts with the declaration at line %d (CODE section): renamed to '%s'",
			RUS: "дубликат процедуры '%s' конфликтует с объявлением в строке %d (секция CODE): переименован в '%s'",
		},

		// CAL041 - unupdated references.
		MsgCAL041OutPropsRef: {
			ENU: "reference to renamed procedure '%s' in object properties/expressions; not updated",
			RUS: "ссылка на переименованную процедуру '%s' в свойствах/выражениях объекта; не обновлена",
		},
		MsgCAL041OutDeclOne: {
			ENU: "reference to renamed declaration '%s' (now '%s') outside diff-changed code at line %s; not updated",
			RUS: "ссылка на переименованное объявление '%s' (теперь '%s') вне изменённого кода diff, строка %s; не обновлена",
		},
		MsgCAL041OutDeclMany: {
			ENU: "references to renamed declaration '%s' (now '%s') outside diff-changed code at lines %s; not updated",
			RUS: "ссылки на переименованное объявление '%s' (теперь '%s') вне изменённого кода diff, строки %s; не обновлены",
		},
		MsgCAL041OutDeclMore: {
			ENU: "references to renamed declaration '%s' (now '%s') outside diff-changed code at lines %s; not updated (+%d more)",
			RUS: "ссылки на переименованное объявление '%s' (теперь '%s') вне изменённого кода diff, строки %s; не обновлены (ещё %d)",
		},
		MsgCAL041OutProcOne: {
			ENU: "reference to renamed procedure '%s' (now '%s') outside diff-changed code at line %s; not updated",
			RUS: "ссылка на переименованную процедуру '%s' (теперь '%s') вне изменённого кода diff, строка %s; не обновлена",
		},
		MsgCAL041OutProcMany: {
			ENU: "references to renamed procedure '%s' (now '%s') outside diff-changed code at lines %s; not updated",
			RUS: "ссылки на переименованную процедуру '%s' (теперь '%s') вне изменённого кода diff, строки %s; не обновлены",
		},
		MsgCAL041OutProcMore: {
			ENU: "references to renamed procedure '%s' (now '%s') outside diff-changed code at lines %s; not updated (+%d more)",
			RUS: "ссылки на переименованную процедуру '%s' (теперь '%s') вне изменённого кода diff, строки %s; не обновлены (ещё %d)",
		},

		// CAL041 - shadowing warnings.
		MsgCAL041ShadowProcParam: {
			ENU: "parameter '%s' in procedure '%s' shadows global variable '%s'",
			RUS: "параметр '%s' в процедуре '%s' затеняет глобальную переменную '%s'",
		},
		MsgCAL041ShadowProcVar: {
			ENU: "local variable '%s' in procedure '%s' shadows global variable '%s'",
			RUS: "локальная переменная '%s' в процедуре '%s' затеняет глобальную переменную '%s'",
		},
		MsgCAL041ShadowTrigVar: {
			ENU: "local variable '%s' in trigger '%s' shadows global variable '%s'",
			RUS: "локальная переменная '%s' в триггере '%s' затеняет глобальную переменную '%s'",
		},
	})
}
