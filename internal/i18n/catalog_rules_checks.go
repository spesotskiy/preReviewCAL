package i18n

// Catalog keys for the CAL050..CAL063 check-only rule diagnostics. The ENU
// templates must stay byte-identical to the English diagnostic texts these
// rules produced before localization (existing rule tests compare them
// verbatim); the AL rule tags ((AA0131), (LC0008), ...) are part of each
// template. Wave 2 consumers reference the constants, never the raw keys.
const (
	// CAL050 (AL AA0131): STRSUBSTNO / ERROR / MESSAGE / CONFIRM placeholder
	// count mismatches. "subject" renders the builtin name, optionally with a
	// TextConst qualifier such as "STRSUBSTNO TextConst Foo (ENU)" — universal
	// C/AL tokens, so it stays a %s argument.
	MsgCAL050TooFewArgs     = "rule.cal050.too-few-args"
	MsgCAL050NoPlaceholders = "rule.cal050.no-placeholders"
	MsgCAL050TooManyArgs    = "rule.cal050.too-many-args"

	// CAL051 (AL AA0462): CALCDATE date formulas must use <...> tokens.
	MsgCAL051FormulaFixed      = "rule.cal051.formula-fixed"
	MsgCAL051FormulaLiteral    = "rule.cal051.formula-literal"
	MsgCAL051FormulaStrSubstNo = "rule.cal051.formula-strsubstno"
	MsgCAL051FormulaTextConst  = "rule.cal051.formula-textconst"

	// CAL052 (AL AA0181 / AA0233 / LC0081): Record data-access patterns.
	MsgCAL052PositioningWithNext = "rule.cal052.positioning-with-next"
	MsgCAL052CountIsEmpty        = "rule.cal052.count-isempty"
	MsgCAL052CountFixed          = "rule.cal052.count-fixed"
	MsgCAL052FieldsIsEmpty       = "rule.cal052.fields-isempty"
	MsgCAL052FindWithoutNext     = "rule.cal052.find-without-next"

	// CAL053 (AL LC0008): filter operators passed to SETRANGE.
	MsgCAL053FilterOperator = "rule.cal053.filter-operator"

	// CAL054 (AL AA0224): OptionCaptionML vs OptionString option counts.
	MsgCAL054OptionCountMismatch = "rule.cal054.option-count-mismatch"

	// CAL055 (AL AA0207 / LC0073): event subscriber LOCAL / handled-by-VAR.
	MsgCAL055SubscriberNotLocal = "rule.cal055.subscriber-not-local"
	MsgCAL055HandledNotByVar    = "rule.cal055.handled-not-by-var"

	// CAL056 (AL LC0002): COMMIT without explanatory comment.
	MsgCAL056CommitNoComment = "rule.cal056.commit-no-comment"

	// CAL057 (AL AA0228): unused LOCAL PROCEDURE.
	MsgCAL057UnusedLocalProc = "rule.cal057.unused-local-proc"

	// CAL058 (AL AA0136): unreachable code after EXIT / ERROR.
	MsgCAL058UnreachableAfter = "rule.cal058.unreachable-after"

	// CAL059 (AL AA0139): possible string truncation on writes.
	MsgCAL059UnlimitedText = "rule.cal059.unlimited-text"
	MsgCAL059LengthExceeds = "rule.cal059.length-exceeds"

	// CAL060 (AL AA0211): CALCFIELDS / SETAUTOCALCFIELDS non-FlowField args.
	MsgCAL060NonFlowField = "rule.cal060.non-flowfield"

	// CAL061 (AL LC0044): TRANSFERFIELDS same-ID field incompatibilities.
	MsgCAL061TypeMismatch   = "rule.cal061.type-mismatch"
	MsgCAL061LengthMismatch = "rule.cal061.length-mismatch"

	// CAL062 (AL LC0074): direct writes to FlowFilter fields.
	MsgCAL062DirectAssign = "rule.cal062.direct-assign"

	// CAL063 (AL LC0075): Record.GET primary key argument mismatches.
	MsgCAL063GetNoArgs    = "rule.cal063.get-no-args"
	MsgCAL063GetArgCount  = "rule.cal063.get-arg-count"
	MsgCAL063GetArgType   = "rule.cal063.get-arg-type"
	MsgCAL063GetArgLength = "rule.cal063.get-arg-length"
)

func init() {
	registerCatalog(map[string]Entry{
		MsgCAL050TooFewArgs: {
			ENU: "%s: format text uses up to %%%d but only %d value argument(s) supplied",
			RUS: "%s: формат использует плейсхолдеры вплоть до %%%d, но передано только %d аргумент(ов) значения",
		},
		MsgCAL050NoPlaceholders: {
			ENU: "%s: %d value argument(s) supplied but the format text has no placeholders",
			RUS: "%s: передано %d аргумент(ов) значения, но в формате нет плейсхолдеров",
		},
		MsgCAL050TooManyArgs: {
			ENU: "%s: %d value argument(s) supplied but the format text uses up to %%%d",
			RUS: "%s: передано %d аргумент(ов) значения, но формат использует плейсхолдеры вплоть до %%%d",
		},
		MsgCAL051FormulaFixed: {
			ENU: "Enclosed CALCDATE formula %s in angle brackets",
			RUS: "Формула даты CALCDATE %s заключена в угловые скобки",
		},
		MsgCAL051FormulaLiteral: {
			ENU: "CALCDATE date formula %s must be enclosed in angle brackets: CALCDATE('<%s>', ...) (AA0462)",
			RUS: "формулу даты CALCDATE %s необходимо заключить в угловые скобки: CALCDATE('<%s>', ...) (AA0462)",
		},
		MsgCAL051FormulaStrSubstNo: {
			ENU: "CALCDATE(STRSUBSTNO(%s, ...)) date formula format must be enclosed in angle brackets: STRSUBSTNO('<...>', ...) (AA0462)",
			RUS: "формат формулы даты в CALCDATE(STRSUBSTNO(%s, ...)) необходимо заключить в угловые скобки: STRSUBSTNO('<...>', ...) (AA0462)",
		},
		MsgCAL051FormulaTextConst: {
			ENU: "CALCDATE date formula TextConst '%s' language value %q must be enclosed in angle brackets: CALCDATE('<...>', ...) (AA0462)",
			RUS: "значение на языке '%s' из TextConst-формулы даты CALCDATE (%q) необходимо заключить в угловые скобки: CALCDATE('<...>', ...) (AA0462)",
		},
		MsgCAL052PositioningWithNext: {
			ENU: "%s() on '%s' should not be used with NEXT(); use FINDSET() or FIND('-')/FIND('+') instead (AA0233)",
			RUS: "%s() у '%s' не следует использовать с NEXT(); вместо него используйте FINDSET() или FIND('-')/FIND('+') (AA0233)",
		},
		MsgCAL052CountFixed: {
			ENU: "replaced the COUNT() comparison on '%s' with an ISEMPTY() check (LC0081)",
			RUS: "сравнение COUNT() с нулём для «%s» заменено проверкой ISEMPTY() (LC0081)",
		},
		MsgCAL052CountIsEmpty: {
			ENU: "use ISEMPTY() instead of COUNT() to check record existence on '%s' (LC0081)",
			RUS: "для проверки существования записи у '%s' используйте ISEMPTY() вместо COUNT() (LC0081)",
		},
		MsgCAL052FieldsIsEmpty: {
			ENU: "use %s.ISEMPTY() instead of %s.%s() when record fields are not used (LC0081)",
			RUS: "используйте %s.ISEMPTY() вместо %s.%s(), если поля записи не используются (LC0081)",
		},
		MsgCAL052FindWithoutNext: {
			ENU: "%s on '%s' is called without NEXT(); consider FINDFIRST()/FINDLAST() or ISEMPTY() (AA0181)",
			RUS: "%s у '%s' вызывается без NEXT(); рассмотрите FINDFIRST()/FINDLAST() или ISEMPTY() (AA0181)",
		},
		MsgCAL053FilterOperator: {
			ENU: "filter operator '%s' in SETRANGE argument; use SETFILTER instead (LC0008)",
			RUS: "оператор фильтра '%s' в аргументе SETRANGE; вместо него используйте SETFILTER (LC0008)",
		},
		MsgCAL054OptionCountMismatch: {
			ENU: "OptionCaptionML language '%s' has %d option(s), expected %d to match OptionString (AA0224)",
			RUS: "язык '%s' в OptionCaptionML содержит %d вариант(ов), ожидалось %d — столько же, сколько в OptionString (AA0224)",
		},
		MsgCAL055SubscriberNotLocal: {
			ENU:        "declared event subscriber procedure '%s' as LOCAL (AA0207)",
			RUS:        "процедура — подписчик событий '%s' объявлена как LOCAL (AA0207)",
			ProblemENU: "event subscriber procedure '%s' must be declared LOCAL (AA0207)",
			ProblemRUS: "процедуру — подписчик событий '%s' необходимо объявить как LOCAL (AA0207)",
		},
		MsgCAL055HandledNotByVar: {
			ENU: "handled parameter '%s' in event publisher '%s' must be passed by VAR (LC0073)",
			RUS: "параметр-флаг '%s' в издателе событий '%s' должен передаваться через VAR (LC0073)",
		},
		MsgCAL056CommitNoComment: {
			ENU: "COMMIT() must have a leading or trailing explanatory comment (LC0002)",
			RUS: "COMMIT() должен сопровождаться пояснительным комментарием выше или на той же строке (LC0002)",
		},
		MsgCAL057UnusedLocalProc: {
			ENU: "local procedure '%s' is declared but never used (AA0228)",
			RUS: "локальная процедура '%s' объявлена, но нигде не вызывается (AA0228)",
		},
		MsgCAL058UnreachableAfter: {
			ENU: "unreachable code detected after %s (AA0136)",
			RUS: "обнаружен недостижимый код после %s (AA0136)",
		},
		MsgCAL059UnlimitedText: {
			ENU: "possible string truncation assigning unlimited Text to '%s' (max length %d); consider COPYSTR (AA0139)",
			RUS: "возможна обрезка строки: присваивание неограниченного Text цели '%s' (максимальная длина %d); рассмотрите COPYSTR (AA0139)",
		},
		MsgCAL059LengthExceeds: {
			ENU: "possible string truncation assigning length %d to '%s' (max length %d); consider COPYSTR (AA0139)",
			RUS: "возможна обрезка строки: присваивание значения длиной %d цели '%s' (максимальная длина %d); рассмотрите COPYSTR (AA0139)",
		},
		MsgCAL060NonFlowField: {
			ENU: "%s argument '%s' on table '%s' is neither a FlowField nor a BLOB (FieldClass=%s, Type=%s) (AA0211)",
			RUS: "аргумент '%s' вызова %s в таблице '%s' не является ни FlowField, ни BLOB (FieldClass=%s, Type=%s) (AA0211)",
		},
		MsgCAL061TypeMismatch: {
			ENU: "TRANSFERFIELDS field ID %d type mismatch: source '%s.%s' (%s) -> destination '%s.%s' (%s) (LC0044)",
			RUS: "TRANSFERFIELDS: несовпадение типов у поля ID %d: источник '%s.%s' (%s) -> приёмник '%s.%s' (%s) (LC0044)",
		},
		MsgCAL061LengthMismatch: {
			ENU: "TRANSFERFIELDS field ID %d length mismatch: source '%s.%s' (%s) is larger than destination '%s.%s' (%s) (LC0044)",
			RUS: "TRANSFERFIELDS: несовпадение длин у поля ID %d: источник '%s.%s' (%s) длиннее приёмника '%s.%s' (%s) (LC0044)",
		},
		MsgCAL062DirectAssign: {
			ENU: "do not assign directly to FlowFilter field '%s' on table '%s'; use SETRANGE or SETFILTER instead (LC0074)",
			RUS: "не присваивайте напрямую значение полю FlowFilter '%s' таблицы '%s'; вместо этого используйте SETRANGE или SETFILTER (LC0074)",
		},
		MsgCAL063GetNoArgs: {
			ENU: "GET() on table '%s' expects %d primary key argument(s) (%s), got 0 (LC0075)",
			RUS: "GET() для таблицы '%s' ожидает %d аргумент(ов) первичного ключа (%s), получено 0 (LC0075)",
		},
		MsgCAL063GetArgCount: {
			ENU: "GET() on table '%s' expects %d primary key argument(s) (%s), got %d (LC0075)",
			RUS: "GET() для таблицы '%s' ожидает %d аргумент(ов) первичного ключа (%s), получено %d (LC0075)",
		},
		MsgCAL063GetArgType: {
			ENU: "GET() argument %d for primary key field '%s' on table '%s' has incompatible type %s (expected %s) (LC0075)",
			RUS: "аргумент %d для GET(): поле первичного ключа '%s' таблицы '%s' имеет несовместимый тип %s (ожидался %s) (LC0075)",
		},
		MsgCAL063GetArgLength: {
			ENU: "GET() argument %d for primary key field '%s' on table '%s' exceeds the declared length: %d characters > %d (LC0075)",
			RUS: "аргумент %d для GET(): поле первичного ключа '%s' таблицы '%s' превышает объявленную длину: %d символов > %d (LC0075)",
		},
	})
}
