package i18n

// Catalog keys for `prereviewcal nav` CLI messages (errors, progress, text
// summaries). Stable NAV Sync machine codes and their localized texts live
// in catalog_navsync.go and are reused here.
const (
	UINavCLIErrorLine                      = "ui.cli.nav.error-line"
	UINavCLIInvalidArgument                = "ui.cli.nav.invalid-argument"
	UINavCLIDetailEmptySelection           = "ui.cli.nav.detail.empty-selection"
	UINavCLIDetailSelectionConflict        = "ui.cli.nav.detail.selection-conflict"
	UINavCLIDetailInvalidObject            = "ui.cli.nav.detail.invalid-object"
	UINavCLIDetailInvalidMode              = "ui.cli.nav.detail.invalid-mode"
	UINavCLIDetailInvalidBool              = "ui.cli.nav.detail.invalid-bool"
	UINavCLIDetailNoPositional             = "ui.cli.nav.detail.no-positional"
	UINavCLIDetailExactlyOneObject         = "ui.cli.nav.detail.exactly-one-object"
	UINavCLIDetailFlagRequired             = "ui.cli.nav.detail.flag-required"
	UINavCLIDetailInvalidID                = "ui.cli.nav.detail.invalid-id"
	UINavCLIDetailIDConflict               = "ui.cli.nav.detail.id-conflict"
	UINavCLIDetailYesRequired              = "ui.cli.nav.detail.yes-required"
	UINavCLIDetailFlagNotApplicableCommand = "ui.cli.nav.detail.flag-not-applicable-command"
	UINavCLIDetailFlagNotApplicableMode    = "ui.cli.nav.detail.flag-not-applicable-mode"
	UINavCLIDetailResolveNotSelected       = "ui.cli.nav.detail.resolve-not-selected"
	UINavCLIDetailDuplicateObject          = "ui.cli.nav.detail.duplicate-object"
	UINavCLIDetailInvalidLimit             = "ui.cli.nav.detail.invalid-limit"
	UINavCLIDetailInvalidWorkspace         = "ui.cli.nav.detail.invalid-workspace"
	UINavCLIDetailUnknownCommand           = "ui.cli.nav.detail.unknown-command"
	UINavCLIDetailInvalidLanguage          = "ui.cli.nav.detail.invalid-language"
	UINavCLIProgress                       = "ui.cli.nav.progress"
	UINavCLIStatusLine                     = "ui.cli.nav.status-line"
	UINavCLIPlanLine                       = "ui.cli.nav.plan-line"
	UINavCLIActionLine                     = "ui.cli.nav.action-line"
	UINavCLIOperationLine                  = "ui.cli.nav.operation-line"
)

func init() {
	registerCatalog(map[string]Entry{
		UINavCLIErrorLine: {
			ENU: "%s: %s",
			RUS: "%s: %s",
		},
		UINavCLIInvalidArgument: {
			ENU: "invalid argument: %s",
			RUS: "недопустимый аргумент: %s",
		},
		UINavCLIDetailEmptySelection: {
			ENU: "pass --all-eligible or at least one --object Type:ID (empty selection is not allowed)",
			RUS: "укажите --all-eligible или хотя бы один --object Тип:ID (пустой выбор запрещён)",
		},
		UINavCLIDetailSelectionConflict: {
			ENU: "--all-eligible and --object are mutually exclusive",
			RUS: "--all-eligible и --object взаимоисключающи",
		},
		UINavCLIDetailInvalidObject: {
			ENU: "invalid object %q (expected Type:ID, e.g. Codeunit:50010)",
			RUS: "неверный объект %q (ожидается Тип:ID, например Codeunit:50010)",
		},
		UINavCLIDetailInvalidMode: {
			ENU: "invalid mode %q (expected one of: %s)",
			RUS: "неверный режим %q (ожидается один из: %s)",
		},
		UINavCLIDetailInvalidBool: {
			ENU: "invalid value %q for %s (expected yes or no)",
			RUS: "неверное значение %q для %s (ожидается yes или no)",
		},
		UINavCLIDetailNoPositional: {
			ENU: "%s takes no positional arguments",
			RUS: "%s не принимает позиционных аргументов",
		},
		UINavCLIDetailExactlyOneObject: {
			ENU: "%s requires exactly one --object Type:ID",
			RUS: "%s требует ровно один --object Тип:ID",
		},
		UINavCLIDetailFlagRequired: {
			ENU: "flag %s is required",
			RUS: "обязательный флаг: %s",
		},
		UINavCLIDetailInvalidID: {
			ENU: "invalid value %q for %s (expected a 32-character lowercase hex id)",
			RUS: "неверное значение %q для %s (ожидается 32-символьный hex-идентификатор в нижнем регистре)",
		},
		UINavCLIDetailIDConflict: {
			ENU: "--operation-id and --plan-id must match when both are given",
			RUS: "--operation-id и --plan-id должны совпадать, если указаны оба",
		},
		UINavCLIDetailYesRequired: {
			ENU: "applying a plan requires --yes (plan %s)",
			RUS: "применение плана требует --yes (план %s)",
		},
		UINavCLIDetailFlagNotApplicableCommand: {
			ENU: "flag %s is not applicable to command %s",
			RUS: "флаг %s неприменим к команде %s",
		},
		UINavCLIDetailFlagNotApplicableMode: {
			ENU: "flag %s is not applicable to mode %s",
			RUS: "флаг %s неприменим к режиму %s",
		},
		UINavCLIDetailResolveNotSelected: {
			ENU: "--resolve %s is not part of the --object selection",
			RUS: "--resolve %s не входит в выборку --object",
		},
		UINavCLIDetailDuplicateObject: {
			ENU: "duplicate object %s",
			RUS: "дублирующийся объект %s",
		},
		UINavCLIDetailInvalidLimit: {
			ENU: "--limit must be a non-negative integer",
			RUS: "--limit должен быть неотрицательным целым числом",
		},
		UINavCLIDetailInvalidWorkspace: {
			ENU: "workspace %q is not an existing directory",
			RUS: "рабочая папка %q не является существующим каталогом",
		},
		UINavCLIDetailUnknownCommand: {
			ENU: "unknown nav command %q",
			RUS: "неизвестная команда nav %q",
		},
		UINavCLIDetailInvalidLanguage: {
			ENU: "invalid --language %q (expected rus or enu)",
			RUS: "неверный --language %q (ожидается rus или enu)",
		},
		UINavCLIProgress: {
			ENU: "nav progress: %s %d/%d %s %d",
			RUS: "ход nav: %s %d/%d %s %d",
		},
		UINavCLIStatusLine: {
			ENU: "workspace=%s server=%s database=%s branch=%s dbBranch=%s baseRef=%s baseTipSHA=%s headSHA=%s revision=%d",
			RUS: "рабочая папка=%s сервер=%s база=%s ветка=%s веткаБД=%s baseRef=%s baseTipSHA=%s headSHA=%s ревизия=%d",
		},
		UINavCLIPlanLine: {
			ENU: "plan=%s mode=%s canApply=%v actions=%d",
			RUS: "план=%s режим=%s canApply=%v действий=%d",
		},
		UINavCLIActionLine: {
			ENU: "  %s %d %s action=%s code=%s selected=%v path=%s",
			RUS: "  %s %d %s действие=%s code=%s selected=%v path=%s",
		},
		UINavCLIOperationLine: {
			ENU: "operation=%s plan=%s status=%s succeeded=%d failed=%d",
			RUS: "операция=%s план=%s статус=%s успешно=%d ошибок=%d",
		},
	})
}
