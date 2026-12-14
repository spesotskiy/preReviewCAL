package gitlab

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"prereviewcal/internal/config"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/report"
)

const pipelineSummaryMarkerPrefix = "<!-- prereviewcal:pipeline id="

var gitLabLoginRE = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,254}$`)

func validatePipelineNotification(user, pipelineID string) (string, error) {
	if user == "" {
		return "", nil
	}
	if !gitLabLoginRE.MatchString(user) || strings.EqualFold(user, "all") || strings.EqualFold(user, "here") {
		return "", fmt.Errorf("--notify-user must be a single GitLab username")
	}
	if pipelineID == "" {
		return "", fmt.Errorf("CI_PIPELINE_ID is required when GitLab notification is enabled")
	}
	id, err := strconv.ParseUint(pipelineID, 10, 64)
	if err != nil || id == 0 {
		return "", fmt.Errorf("CI_PIPELINE_ID must be a positive decimal integer")
	}
	return strconv.FormatUint(id, 10), nil
}

func pipelineSummaryMarker(id string) string {
	return pipelineSummaryMarkerPrefix + id + " -->"
}

func hasPipelineSummary(notes []Note, id string) bool {
	marker := pipelineSummaryMarker(id)
	for _, note := range notes {
		if !note.System && strings.Contains(note.Body, marker) {
			return true
		}
	}
	return false
}

// ReviewExitCode keeps the GitLab notification and the CI job status in sync.
func (res *SyncResult) ReviewExitCode(rep *report.Report, review config.ReviewConfig) int {
	if report.ShouldFail(rep, review.FailOn) {
		return 1
	}
	if review.WarnExitCode > 0 && (res.ActiveWarnings > 0 || res.ActiveErrors > 0) {
		return review.WarnExitCode
	}
	return 0
}

func renderPipelineSummary(user, id, lang string, rep *report.Report, review config.ReviewConfig, res *SyncResult) string {
	statusKey := i18n.UIGitLabPipelineSummaryStatusWarning
	switch res.ReviewExitCode(rep, review) {
	case 0:
		statusKey = i18n.UIGitLabPipelineSummaryStatusPassed
	case 1:
		statusKey = i18n.UIGitLabPipelineSummaryStatusFailed
	}
	details := i18n.Format(lang, i18n.UIGitLabPipelineSummaryDetails,
		rep.Summary.FilesChecked, res.ActiveErrors, res.ActiveWarnings,
		res.InlineSuppressed+res.SummarySuppressed)
	// Bare #123 in GitLab Markdown links to an issue, not a pipeline.
	return fmt.Sprintf("@%s PreReviewCAL — **%s** · `pipeline #%s`\n\n%s\n\n%s",
		user, i18n.Format(lang, statusKey), id, details, pipelineSummaryMarker(id))
}
