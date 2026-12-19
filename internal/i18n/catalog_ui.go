package i18n

// Catalog keys for user-interface strings: GitLab MR review comments, CLI
// status lines and severity labels. Wave 2 consumers reference these
// constants (never the raw key strings).
const (
	UIGitLabInlineFixHint           = "ui.gitlab.inline-fix-hint"
	UIGitLabSummaryClean            = "ui.gitlab.summary.clean"
	UIGitLabSummaryErrors           = "ui.gitlab.summary.errors"
	UIGitLabSummaryWarnings         = "ui.gitlab.summary.warnings"
	UIGitLabSummaryAllSuppressed    = "ui.gitlab.summary.all-suppressed"
	UIGitLabMetaCommit              = "ui.gitlab.meta.commit"
	UIGitLabMetaFiles               = "ui.gitlab.meta.files"
	UIGitLabMetaResolved            = "ui.gitlab.meta.resolved"
	UIGitLabMetaTriage              = "ui.gitlab.meta.triage"
	UIGitLabFindingsHeader          = "ui.gitlab.findings.header"
	UIGitLabUnifiedTableHeader      = "ui.gitlab.findings.table-header"
	UIGitLabDemotedReason           = "ui.gitlab.findings.demoted-reason"
	UIGitLabFixCallout              = "ui.gitlab.fix-callout"
	UIGitLabFixSelectiveHint        = "ui.gitlab.fix-selective-hint"
	UIGitLabReasonOutsideDiff       = "ui.gitlab.reason.outside-diff"
	UIGitLabReasonInlineLimit       = "ui.gitlab.reason.inline-limit"
	UIGitLabReasonDiffPosition      = "ui.gitlab.reason.diff-position"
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
			ENU: "### ❌ PreReviewCAL — critical issues found · total findings: %d",
			RUS: "### ❌ PreReviewCAL — найдены критические замечания · всего замечаний: %d",
		},
		UIGitLabSummaryWarnings: {
			ENU: "### ⚠️ PreReviewCAL — issues found: %d",
			RUS: "### ⚠️ PreReviewCAL — найдено замечаний: %d",
		},
		UIGitLabSummaryAllSuppressed: {
			ENU: "### ✅ PreReviewCAL — all warnings suppressed (%d)",
			RUS: "### ✅ PreReviewCAL — все предупреждения подавлены (%d)",
		},
		UIGitLabMetaCommit: {
			ENU: "commit `%s`",
			RUS: "коммит `%s`",
		},
		UIGitLabMetaFiles: {
			ENU: "files checked: **%d**",
			RUS: "проверено файлов: **%d**",
		},
		UIGitLabMetaResolved: {
			ENU: "auto-resolved: **%d**",
			RUS: "закрыто как исправленные: **%d**",
		},
		UIGitLabMetaTriage: {
			ENU: "Active: **%d** · suppressed: **%d** · attached to code: **%d** (open: **%d**)",
			RUS: "Активных: **%d** · подавлено: **%d** · прикреплено к коду: **%d** (открыто: **%d**)",
		},
		UIGitLabFindingsHeader: {
			ENU: "Findings by file:",
			RUS: "Замечания по файлам:",
		},
		UIGitLabUnifiedTableHeader: {
			ENU: "| Line | Rule | Description |",
			RUS: "| Строка | Правило | Описание |",
		},
		UIGitLabDemotedReason: {
			ENU: "not attached: %s",
			RUS: "не прикреплено: %s",
		},
		UIGitLabFixCallout: {
			ENU: "> 💡 **%d** issue(s) can be fixed automatically locally:",
			RUS: "> 💡 **%d** из замечаний можно исправить автоматически локально:",
		},
		UIGitLabFixSelectiveHint: {
			ENU: "> _Selective fix: pass `--only CAL001,CAL032` or `--skip CAL005,CAL010`. **Resolve thread** on this summary suppresses warnings and info without an inline discussion._",
			RUS: "> _Выборочный автофикс: укажите `--only CAL001,CAL032` или `--skip CAL005,CAL010`. Кнопка **Resolve thread** у сводки подавляет предупреждения и инфо без отдельного обсуждения._",
		},
		UIGitLabSummarySuppressedBanner: {
			ENU: "> 🔕 All **%d** remaining warning(s) in this summary were acknowledged and suppressed (thread resolved).",
			RUS: "> 🔕 Все оставшиеся предупреждения в сводке (**%d**) подтверждены и подавлены (тред закрыт).",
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
			ENU: "no .txt or .cal files found",
			RUS: "файлы .txt или .cal не найдены",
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
