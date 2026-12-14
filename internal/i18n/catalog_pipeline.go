package i18n

const (
	UIGitLabPipelineSummaryStatusPassed  = "ui.gitlab.pipeline-summary.status.passed"
	UIGitLabPipelineSummaryStatusFailed  = "ui.gitlab.pipeline-summary.status.failed"
	UIGitLabPipelineSummaryStatusWarning = "ui.gitlab.pipeline-summary.status.warning"
	UIGitLabPipelineSummaryDetails       = "ui.gitlab.pipeline-summary.details"
)

func init() {
	registerCatalog(map[string]Entry{
		UIGitLabPipelineSummaryStatusPassed: {
			ENU: "review passed",
			RUS: "проверка пройдена",
		},
		UIGitLabPipelineSummaryStatusFailed: {
			ENU: "review failed",
			RUS: "проверка не пройдена",
		},
		UIGitLabPipelineSummaryStatusWarning: {
			ENU: "review passed with warnings",
			RUS: "проверка пройдена с предупреждениями",
		},
		UIGitLabPipelineSummaryDetails: {
			ENU: "Files checked: %d · Active errors: %d · Active warnings (including info): %d · Suppressed: %d",
			RUS: "Проверено файлов: %d · Активных ошибок: %d · Активных предупреждений (включая info): %d · Подавлено: %d",
		},
	})
}
