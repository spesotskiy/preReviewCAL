package gitlab

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"ripside/internal/config"
	"ripside/internal/i18n"
	"ripside/internal/report"
)

const (
	pipelineSummaryMarkerPrefix       = "<!-- ripside:pipeline id="
	legacyPipelineSummaryMarkerPrefix = "<!-- prereviewcal:pipeline id="
)

var gitLabLoginRE = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,254}$`)
var pipelineMarkerRE = regexp.MustCompile(`<!--\s*(?:ripside|prereviewcal):pipeline id=([0-9]+)\s*-->`)
var pipelineServiceLineRE = regexp.MustCompile("^@([A-Za-z0-9_.-]+) · (?:ripSide|PreReviewCAL) · `pipeline #[0-9]+` · \\*\\*[^\\r\\n@]+\\*\\*")
var legacyPipelineRE = regexp.MustCompile("^@[A-Za-z0-9_.-]+ (?:PreReviewCAL|ripSide) — [^\\r\\n]+ · `pipeline #([0-9]+)`")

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

func legacyPipelineSummaryMarker(id string) string {
	return legacyPipelineSummaryMarkerPrefix + id + " -->"
}

// hasPipelineSummaryMarkerSuffix reports whether body ends with the pipeline
// marker in either the current or legacy format.
func hasPipelineSummaryMarkerSuffix(body, id string) bool {
	trimmed := strings.TrimSpace(body)
	return strings.HasSuffix(trimmed, pipelineSummaryMarker(id)) ||
		strings.HasSuffix(trimmed, legacyPipelineSummaryMarker(id))
}

// prepareSummaryNotification adds a pipeline notification to the sticky summary
// while keeping notification markers from prior edits and legacy standalone notes.
func prepareSummaryNotification(body string, existing *existingSummary, notes []Note, opts SyncOptions, pipelineID string, rep *report.Report, res *SyncResult) (finalBody, resetBody string) {
	oldBody := ""
	if existing != nil {
		oldBody = existing.body
	}

	ids := make(map[string]bool)
	for _, match := range pipelineMarkerRE.FindAllStringSubmatch(oldBody, -1) {
		ids[match[1]] = true
	}
	// Only migrate legacy notifications, not markers quoted in other comments.
	for _, note := range notes {
		if note.System || !strings.HasPrefix(note.Body, "@") {
			continue
		}
		if m := legacyPipelineRE.FindStringSubmatch(note.Body); m != nil && hasPipelineSummaryMarkerSuffix(note.Body, m[1]) {
			ids[m[1]] = true
		}
	}

	oldLine := pipelineServiceLineRE.FindStringSubmatch(oldBody)
	notify := opts.NotifyUser != "" && !ids[pipelineID]
	var result strings.Builder
	if notify {
		// GitLab notifies only newly mentioned users. Keep the old markers in
		// the intermediate edit so an interrupted final PUT can be retried.
		if oldLine != nil && strings.EqualFold(oldLine[1], opts.NotifyUser) {
			resetBody = strings.TrimLeft(oldBody[len(oldLine[0]):], "\r\n")
		}
		result.WriteString(renderNotificationLine(opts.NotifyUser, pipelineID, opts.Language, rep, opts.Review, res) + "\n\n")
		ids[pipelineID] = true
	} else if opts.NotifyUser != "" && oldLine != nil {
		result.WriteString(oldLine[0] + "\n\n")
	}
	result.WriteString(body)
	for _, id := range sortedSetKeys(ids) {
		result.WriteString("\n" + pipelineSummaryMarker(id))
	}
	finalBody = result.String()
	if notify {
		res.PipelineSummary = finalBody
	} else {
		res.PipelineSummary = ""
	}
	return finalBody, resetBody
}

func renderNotificationLine(user, id, lang string, rep *report.Report, review config.ReviewConfig, res *SyncResult) string {
	statusKey := i18n.UIGitLabPipelineSummaryStatusWarning
	switch res.ReviewExitCode(rep, review) {
	case 0:
		statusKey = i18n.UIGitLabPipelineSummaryStatusPassed
	case 1:
		statusKey = i18n.UIGitLabPipelineSummaryStatusFailed
	}
	return fmt.Sprintf("@%s · ripSide · `pipeline #%s` · **%s**",
		user, id, i18n.Format(lang, statusKey))
}

// ReviewExitCode keeps the GitLab notification and the CI job status in sync.
func (res *SyncResult) ReviewExitCode(rep *report.Report, review config.ReviewConfig) int {
	if report.ShouldFailFiltered(rep, review.FailOn, res.SuppressedFingerprints) {
		return 1
	}
	if review.WarnExitCode > 0 && (res.ActiveWarnings > 0 || res.ActiveErrors > 0) {
		return review.WarnExitCode
	}
	return 0
}
