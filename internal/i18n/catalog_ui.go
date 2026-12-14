package i18n

// Catalog keys for user-interface strings: GitLab MR review comments, CLI
// status lines and severity labels. Wave 2 consumers reference these
// constants (never the raw key strings).
const (
	UIGitLabInlineFixHint           = "ui.gitlab.inline-fix-hint"
	UIGitLabSummaryClean            = "ui.gitlab.summary.clean"
	UIGitLabSummaryErrors           = "ui.gitlab.summary.errors"
	UIGitLabSummaryWarnings         = "ui.gitlab.summary.warnings"
	UIGitLabMetaCommit              = "ui.gitlab.meta.commit"
	UIGitLabMetaFiles               = "ui.gitlab.meta.files"
	UIGitLabMetaErrors              = "ui.gitlab.meta.errors"
	UIGitLabMetaWarnings            = "ui.gitlab.meta.warnings"
	UIGitLabMetaInfo                = "ui.gitlab.meta.info"
	UIGitLabMetaInline              = "ui.gitlab.meta.inline"
	UIGitLabMetaResolved            = "ui.gitlab.meta.resolved"
	UIGitLabMetaSuppressed          = "ui.gitlab.meta.suppressed"
	UIGitLabMetaInSummary           = "ui.gitlab.meta.in-summary"
	UIGitLabMetaSummarySuppressed   = "ui.gitlab.meta.summary-suppressed"
	UIGitLabFixCallout              = "ui.gitlab.fix-callout"
	UIGitLabFixSelectiveHint        = "ui.gitlab.fix-selective-hint"
	UIGitLabDemotedHeader           = "ui.gitlab.demoted.header"
	UIGitLabDemotedTableHeader      = "ui.gitlab.demoted.table-header"
	UIGitLabDemotedCollapsedSummary = "ui.gitlab.demoted.collapsed-summary"
	UIGitLabReasonOutsideDiff       = "ui.gitlab.reason.outside-diff"
	UIGitLabReasonInlineLimit       = "ui.gitlab.reason.inline-limit"
	UIGitLabReasonDiffPosition      = "ui.gitlab.reason.diff-position"
	UIGitLabStyleHeader             = "ui.gitlab.style.header"
	UIGitLabStyleTableHeader        = "ui.gitlab.style.table-header"
	UIGitLabFixYes                  = "ui.gitlab.fix.yes"
	UIGitLabSummarySuppressedBanner = "ui.gitlab.summary.suppressed-banner"
	UISevError                      = "ui.sev.error"
	UISevWarning                    = "ui.sev.warning"
	UISevInfo                       = "ui.sev.info"
	UICLIDiagLine                   = "ui.cli.diag-line"
	UICLIStatusFixedWarn            = "ui.cli.status.fixed-warn"
	UICLIStatusFixed                = "ui.cli.status.fixed"
	UICLIStatusFixableWarn          = "ui.cli.status.fixable-warn"
	UICLIStatusFixable              = "ui.cli.status.fixable"
	UICLIStatusError                = "ui.cli.status.error"
	UICLIStatusWarn                 = "ui.cli.status.warn"
	UICLIRenamed                    = "ui.cli.renamed"
	UICLIFixed                      = "ui.cli.fixed"
	UICLINeedsFix                   = "ui.cli.needs-fix"
	UICLINeedsFixCAL040             = "ui.cli.needs-fix-cal040"
	UICLINoTxtFiles                 = "ui.cli.no-txt-files"
	UICLIGitLabReviewModeSynced     = "ui.cli.gitlab-review.mode.synced"
	UICLIGitLabReviewModeDryRun     = "ui.cli.gitlab-review.mode.dry-run"
	UICLIGitLabReviewSummary        = "ui.cli.gitlab-review.summary"
	UICLIPipelineAlreadyPosted      = "ui.cli.gitlab-review.pipeline-already-posted"

	UICLIGitLabSummaryActionCreated = "ui.cli.gitlab-review.summary-action.created"
	UICLIGitLabSummaryActionUpdated = "ui.cli.gitlab-review.summary-action.updated"
	UICLIGitLabSummaryActionSkipped = "ui.cli.gitlab-review.summary-action.skipped"
	UICLIGitLabSummaryActionDryRun  = "ui.cli.gitlab-review.summary-action.dry-run"
)

func init() {
	registerCatalog(map[string]Entry{
		UICLIPipelineAlreadyPosted: {
			ENU: "Review summary already posted for this pipeline.",
			RUS: "Итог ревью для этого пайплайна уже опубликован.",
		},
		UIGitLabInlineFixHint: {
			ENU: "_Can be fixed automatically with `prereviewcal fix`._",
			RUS: "_Может быть исправлено автоматически через `prereviewcal fix`._",
		},
		UIGitLabSummaryClean: {
			ENU: "### ✅ PreReviewCAL — no issues found",
			RUS: "### ✅ PreReviewCAL — замечаний не найдено",
		},
		UIGitLabSummaryErrors: {
			ENU: "### ❌ PreReviewCAL — critical issues found (%d)",
			RUS: "### ❌ PreReviewCAL — найдены критические замечания (%d)",
		},
		UIGitLabSummaryWarnings: {
			ENU: "### ⚠️ PreReviewCAL — issues found: %d",
			RUS: "### ⚠️ PreReviewCAL — найдено замечаний: %d",
		},
		UIGitLabMetaCommit: {
			ENU: "commit `%s`",
			RUS: "коммит `%s`",
		},
		UIGitLabMetaFiles: {
			ENU: "files checked: **%d**",
			RUS: "проверено файлов: **%d**",
		},
		UIGitLabMetaErrors: {
			ENU: "🔴 errors: **%d**",
			RUS: "🔴 ошибок: **%d**",
		},
		UIGitLabMetaWarnings: {
			ENU: "🟡 warnings: **%d**",
			RUS: "🟡 предупреждений: **%d**",
		},
		UIGitLabMetaInfo: {
			ENU: "🔵 info: **%d**",
			RUS: "🔵 инфо: **%d**",
		},
		UIGitLabMetaInline: {
			ENU: "inline threads: **%d**",
			RUS: "inline-тредов: **%d**",
		},
		UIGitLabMetaResolved: {
			ENU: "auto-resolved: **%d**",
			RUS: "закрыто как исправленные: **%d**",
		},
		UIGitLabMetaSuppressed: {
			ENU: "manually resolved: **%d**",
			RUS: "подавлено вручную (resolved): **%d**",
		},
		UIGitLabMetaInSummary: {
			ENU: "in summary: **%d**",
			RUS: "в сводке: **%d**",
		},
		UIGitLabMetaSummarySuppressed: {
			ENU: "summary suppressed: **%d**",
			RUS: "подавлено в сводке: **%d**",
		},
		UIGitLabFixCallout: {
			ENU: "> 💡 **%d** issue(s) can be fixed automatically locally:",
			RUS: "> 💡 **%d** из замечаний можно исправить автоматически локально:",
		},
		UIGitLabFixSelectiveHint: {
			ENU: "> _Selective fix: pass `--only CAL001,CAL032` or `--skip CAL005,CAL010`. To suppress remaining warnings in this MR, click **Resolve thread** on this summary._",
			RUS: "> _Выборочный автофикс: укажите `--only CAL001,CAL032` или `--skip CAL005,CAL010`. Чтобы подавить оставшиеся предупреждения в этом MR, нажмите **Resolve thread** у этой сводки._",
		},
		UIGitLabDemotedCollapsedSummary: {
			ENU: "Show all %d demoted findings",
			RUS: "Показать все %d замечаний (вне inline)",
		},
		UIGitLabSummarySuppressedBanner: {
			ENU: "> 🔕 All **%d** remaining warning(s) in this summary were acknowledged and suppressed (thread resolved).",
			RUS: "> 🔕 Все оставшиеся предупреждения в сводке (**%d**) подтверждены и подавлены (тред закрыт).",
		},
		UIGitLabDemotedHeader: {
			ENU: "#### Important findings (not attached to diff lines: %d)",
			RUS: "#### Важные замечания (не привязаны к строкам diff: %d)",
		},
		UIGitLabDemotedTableHeader: {
			ENU: "| File | Line | Rule | Severity | Reason | Description |",
			RUS: "| Файл | Строка | Правило | Уровень | Причина | Описание |",
		},
		UIGitLabReasonOutsideDiff: {
			ENU: "outside diff",
			RUS: "вне diff",
		},
		UIGitLabReasonInlineLimit: {
			ENU: "inline limit",
			RUS: "лимит inline",
		},
		UIGitLabReasonDiffPosition: {
			ENU: "diff position",
			RUS: "позиция diff",
		},
		UIGitLabStyleHeader: {
			ENU: "#### Style and formatting findings (%s)",
			RUS: "#### Замечания по стилю и оформлению (%s)",
		},
		UIGitLabStyleTableHeader: {
			ENU: "| Line | Rule | Severity | Auto-fix | Description |",
			RUS: "| Строка | Правило | Уровень | Автофикс | Описание |",
		},
		UIGitLabFixYes: {
			ENU: "yes",
			RUS: "да",
		},
		UISevError: {
			ENU: "error",
			RUS: "ошибка",
		},
		UISevWarning: {
			ENU: "warning",
			RUS: "предупреждение",
		},
		UISevInfo: {
			ENU: "info",
			RUS: "инфо",
		},
		UICLIDiagLine: {
			ENU: "line %d: [%s] (%s) %s",
			RUS: "строка %d: [%s] (%s) %s",
		},
		UICLIStatusFixedWarn: {
			ENU: "fixed, warn",
			RUS: "исправлено, предупреждение",
		},
		UICLIStatusFixed: {
			ENU: "fixed",
			RUS: "исправлено",
		},
		UICLIStatusFixableWarn: {
			ENU: "fixable, warn",
			RUS: "автоисправление, предупреждение",
		},
		UICLIStatusFixable: {
			ENU: "fixable",
			RUS: "автоисправление",
		},
		UICLIStatusError: {
			ENU: "error",
			RUS: "ошибка",
		},
		UICLIStatusWarn: {
			ENU: "warn",
			RUS: "предупреждение",
		},
		UICLIRenamed: {
			ENU: "renamed %s -> %s",
			RUS: "переименован: %s -> %s",
		},
		UICLIFixed: {
			ENU: "fixed %s",
			RUS: "исправлен: %s",
		},
		UICLINeedsFix: {
			ENU: "needs fix: %s",
			RUS: "требует исправления: %s",
		},
		UICLINeedsFixCAL040: {
			ENU: "needs fix: %s (CAL040: renumber to %d, rename to %s)",
			RUS: "требует исправления: %s (CAL040: перенумеровать в %d, переименовать в %s)",
		},
		UICLINoTxtFiles: {
			ENU: "no .txt files found",
			RUS: "файлы .txt не найдены",
		},
		UICLIGitLabReviewModeSynced: {
			ENU: "synced",
			RUS: "синхронизировано",
		},
		UICLIGitLabReviewModeDryRun: {
			ENU: "dry-run",
			RUS: "dry-run",
		},
		UICLIGitLabReviewSummary: {
			ENU: "gitlab-review (%s): MR !%d — findings=%d (inline created=%d relocated=%d kept=%d resolved=%d deleted=%d suppressed=%d demoted=%d, summary=%s)",
			RUS: "gitlab-review (%s): MR !%d — замечаний: %d (inline: создано=%d, перемещено=%d, оставлено=%d, закрыто=%d, удалено=%d, подавлено=%d, в сводку=%d; сводка=%s)",
		},
		UICLIGitLabSummaryActionCreated: {
			ENU: "created",
			RUS: "создана",
		},
		UICLIGitLabSummaryActionUpdated: {
			ENU: "updated",
			RUS: "обновлена",
		},
		UICLIGitLabSummaryActionSkipped: {
			ENU: "skipped",
			RUS: "пропущена",
		},
		UICLIGitLabSummaryActionDryRun: {
			ENU: "dry-run",
			RUS: "dry-run",
		},
	})
}
