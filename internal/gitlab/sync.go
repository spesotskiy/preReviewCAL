package gitlab

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"prereviewcal/internal/config"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/report"
	"prereviewcal/internal/rules"
)

const (
	// SummaryMarker identifies the single sticky summary note maintained by PreReviewCAL.
	SummaryMarker = "<!-- prereviewcal:summary -->"
)

var inlineMarkerRE = regexp.MustCompile(`<!--\s*prereviewcal:inline\s+fp=([0-9a-fA-F]+)(?:\s+sev=(error|warning|info))?\s*-->`)

// SyncOptions controls how a report is synchronized to a GitLab Merge Request.
type SyncOptions struct {
	ProjectID string
	MRIID     int
	Review    config.ReviewConfig
	DryRun    bool
	// Language is the output language for MR comment bodies ("rus"/"enu");
	// empty or unknown values fall back to the default language (rus).
	Language string
}

// SyncResult summarizes every action performed (or planned in DryRun) on the MR.
type SyncResult struct {
	MRWebURL         string
	TargetBranch     string
	HeadSHA          string
	InlineCreated    int
	InlineKept       int
	InlineRelocated  int // stale/drifted open thread recreated at the current (file, line) on head SHA
	InlineSuppressed int // still present in code, but manually resolved by a human
	InlineResolved   int // fixed in code -> auto-resolved
	InlineDeleted    int // fixed in code -> deleted (under delete-empty policy)
	DemotedOutside   int // inline finding whose line is not in MR diff
	DemotedOverflow  int // inline finding exceeding maxInlineComments cap
	DemotedFallback  int // inline finding rejected by GitLab with HTTP 400
	SummaryFindings  int
	SummaryAction    string // "created" | "updated" | "skipped" | "dry-run"
	SummaryBody      string
}

type botThread struct {
	discussionID    string
	rootNoteID      int
	fingerprint     string
	severity        string // "error", "warning", "info", or "" if unknown (legacy test notes)
	resolved        bool
	hasHumanReplies bool

	// Diff position metadata of the thread root note (when GitLab reports one).
	// A thread whose position drifted from the finding's current (file, line)
	// or head SHA shows an outdated diff snapshot and must be relocated.
	hasPosition bool
	newPath     string
	newLine     int
	headSHA     string
}

type demotedFinding struct {
	finding report.Finding
	reason  string
}

// SyncMR synchronizes rep to the target GitLab Merge Request idempotently:
// important findings are synced as diff-anchored inline discussions keyed by
// hidden fingerprints, while minor/overflow/outside-diff findings are grouped
// into a single sticky summary note updated in place.
func SyncMR(ctx context.Context, client *Client, rep *report.Report, opts SyncOptions) (*SyncResult, error) {
	if client == nil {
		return nil, fmt.Errorf("gitlab client is nil")
	}
	if rep == nil {
		return nil, fmt.Errorf("report is nil")
	}
	if strings.TrimSpace(opts.ProjectID) == "" {
		return nil, fmt.Errorf("gitlab project ID is required")
	}
	if opts.MRIID <= 0 {
		return nil, fmt.Errorf("gitlab merge request IID must be > 0, got %d", opts.MRIID)
	}

	// Output language for MR comment bodies (empty / unknown -> default rus).
	lang := i18n.Normalize(opts.Language)

	mr, err := client.GetMergeRequest(ctx, opts.ProjectID, opts.MRIID)
	if err != nil {
		return nil, fmt.Errorf("fetch merge request !%d: %w", opts.MRIID, err)
	}

	diffs, err := client.ListMergeRequestDiffs(ctx, opts.ProjectID, opts.MRIID)
	if err != nil {
		return nil, fmt.Errorf("fetch merge request !%d diffs: %w", opts.MRIID, err)
	}
	diffMap := BuildDiffMap(diffs)

	discussions, err := client.ListDiscussions(ctx, opts.ProjectID, opts.MRIID)
	if err != nil {
		return nil, fmt.Errorf("fetch merge request !%d discussions: %w", opts.MRIID, err)
	}

	notes, err := client.ListNotes(ctx, opts.ProjectID, opts.MRIID)
	if err != nil {
		return nil, fmt.Errorf("fetch merge request !%d notes: %w", opts.MRIID, err)
	}

	headSHA := mr.DiffRefs.HeadSHA
	if headSHA == "" {
		headSHA = mr.SHA
	}
	res := &SyncResult{
		MRWebURL:     mr.WebURL,
		TargetBranch: mr.TargetBranch,
		HeadSHA:      headSHA,
	}

	// 1. Index existing bot inline threads by fingerprint.
	existingByFP := make(map[string][]botThread)
	for _, d := range discussions {
		bt, ok := parseBotThread(d)
		if !ok {
			continue
		}
		existingByFP[bt.fingerprint] = append(existingByFP[bt.fingerprint], bt)
	}

	// 2. Partition current non-ignored findings into inline candidates vs summary.
	var inlineCandidates []report.Finding
	var summaryFindings []report.Finding
	currentInlineFPs := make(map[string]bool)

	for _, f := range rep.Findings {
		switch f.Placement {
		case config.PlacementIgnore:
			continue
		case config.PlacementInline:
			inlineCandidates = append(inlineCandidates, f)
			currentInlineFPs[f.Fingerprint] = true
		default:
			summaryFindings = append(summaryFindings, f)
		}
	}

	// Sort inline candidates by severity priority so the cap always preserves
	// the most important issues first.
	sort.SliceStable(inlineCandidates, func(i, j int) bool {
		a, b := inlineCandidates[i], inlineCandidates[j]
		pa, pb := report.SeverityRank(a.Severity), report.SeverityRank(b.Severity)
		if pa != pb {
			return pa < pb
		}
		if a.File != b.File {
			return a.File < b.File
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		return a.Rule < b.Rule
	})

	// 3. Reconcile existing bot threads that are no longer present in the new report.
	resolvedPolicy := opts.Review.ResolvedPolicy
	if resolvedPolicy == "" {
		resolvedPolicy = config.ResolvedPolicyAutoResolve
	}
	for fp, threads := range existingByFP {
		if currentInlineFPs[fp] {
			continue
		}
		for _, bt := range threads {
			if bt.resolved {
				continue
			}
			switch resolvedPolicy {
			case config.ResolvedPolicyKeep:
				// Leave untouched.
			case config.ResolvedPolicyDeleteEmpty:
				if !bt.hasHumanReplies && bt.rootNoteID > 0 {
					if !opts.DryRun {
						if err := client.DeleteDiscussionNote(ctx, opts.ProjectID, opts.MRIID, bt.discussionID, bt.rootNoteID); err != nil {
							return nil, fmt.Errorf("delete empty discussion %s: %w", bt.discussionID, err)
						}
					}
					res.InlineDeleted++
				} else {
					if !opts.DryRun {
						if err := client.ResolveDiscussion(ctx, opts.ProjectID, opts.MRIID, bt.discussionID, true); err != nil {
							return nil, fmt.Errorf("resolve discussion %s: %w", bt.discussionID, err)
						}
					}
					res.InlineResolved++
				}
			default: // ResolvedPolicyAutoResolve
				if !opts.DryRun {
					if err := client.ResolveDiscussion(ctx, opts.ProjectID, opts.MRIID, bt.discussionID, true); err != nil {
						return nil, fmt.Errorf("resolve discussion %s: %w", bt.discussionID, err)
					}
				}
				res.InlineResolved++
			}
		}
	}

	// 4. Reconcile existing bot threads matched to current inline findings:
	//    - a fresh open thread is kept untouched,
	//    - a stale/drifted open thread (moved line or outdated diff snapshot)
	//      is relocated to the current (file, line) on head SHA and the old
	//      ghost thread is retired,
	//    - a finding whose bot threads are ALL human-resolved stays suppressed
	//      and is never reopened or recreated.
	//    This runs before new-thread creation so the MaxInlineComments cap
	//    accounts for already-open inline threads (stale ones excluded).
	hasDiffRefs := mr.DiffRefs.BaseSHA != "" && mr.DiffRefs.StartSHA != "" && mr.DiffRefs.HeadSHA != ""
	maxInline := opts.Review.MaxInlineComments
	var demoted []demotedFinding

	handledFP := make(map[string]bool)
	activeOpenCount := 0
	for _, f := range inlineCandidates {
		threads, exists := existingByFP[f.Fingerprint]
		if !exists || len(threads) == 0 {
			continue
		}
		handledFP[f.Fingerprint] = true

		active, open := pickActiveBotThread(threads, headSHA)
		retireOld := true
		if !open {
			latestResolved := pickLatestResolvedBotThread(threads, headSHA)
			if !isSeverityChanged(latestResolved.severity, f.Severity) {
				res.InlineSuppressed++
				continue
			}
			// Severity changed on a previously resolved thread:
			// - Downgrade (e.g. error -> warning): refresh the comment text/marker
			//   in place while keeping it resolved (suppressed).
			// - Escalation (e.g. warning -> error): re-evaluate as active! If the
			//   position is still fresh, update the body and reopen the thread;
			//   if the position is stale, fall through to create a fresh open
			//   thread at the current line (leaving the old resolved thread as history).
			if !isSeverityEscalated(latestResolved.severity, f.Severity) {
				if !opts.DryRun && latestResolved.rootNoteID > 0 {
					body := renderInlineBody(f, lang)
					if _, err := client.UpdateDiscussionNote(ctx, opts.ProjectID, opts.MRIID, latestResolved.discussionID, latestResolved.rootNoteID, body); err != nil {
						return nil, fmt.Errorf("update resolved discussion %s severity: %w", latestResolved.discussionID, err)
					}
				}
				res.InlineSuppressed++
				continue
			}
			if !isThreadPositionStale(latestResolved, f, headSHA) {
				if !opts.DryRun {
					if latestResolved.rootNoteID > 0 {
						body := renderInlineBody(f, lang)
						if _, err := client.UpdateDiscussionNote(ctx, opts.ProjectID, opts.MRIID, latestResolved.discussionID, latestResolved.rootNoteID, body); err != nil {
							return nil, fmt.Errorf("update escalated discussion %s: %w", latestResolved.discussionID, err)
						}
					}
					if err := client.ResolveDiscussion(ctx, opts.ProjectID, opts.MRIID, latestResolved.discussionID, false); err != nil {
						return nil, fmt.Errorf("reopen escalated discussion %s: %w", latestResolved.discussionID, err)
					}
				}
				res.InlineRelocated++
				activeOpenCount++
				continue
			}
			// Escalated AND stale position: create a fresh open thread at the
			// current line; leave the already-resolved historical thread alone.
			active = latestResolved
			retireOld = false
		} else if !isThreadPositionStale(active, f, headSHA) {
			if isSeverityChanged(active.severity, f.Severity) && !opts.DryRun && active.rootNoteID > 0 {
				body := renderInlineBody(f, lang)
				if _, err := client.UpdateDiscussionNote(ctx, opts.ProjectID, opts.MRIID, active.discussionID, active.rootNoteID, body); err != nil {
					return nil, fmt.Errorf("update discussion %s severity: %w", active.discussionID, err)
				}
			}
			res.InlineKept++
			activeOpenCount++
			continue
		}

		// The open thread is anchored to an outdated diff position (or a resolved
		// thread with stale position escalated in severity). Relocate it by
		// creating a fresh thread at the current position FIRST (so no gap
		// appears on API errors), then retiring the stale one when open.
		kind, reason := 0, "" // 1 = outside-diff, 2 = overflow, 3 = GitLab 400
		switch {
		case !hasDiffRefs:
			kind, reason = 1, i18n.Format(lang, i18n.UIGitLabReasonOutsideDiff)
		default:
			diffPos, inDiff := diffMap.Lookup(f.File, f.Line)
			switch {
			case !inDiff:
				kind, reason = 1, i18n.Format(lang, i18n.UIGitLabReasonOutsideDiff)
			case maxInline > 0 && activeOpenCount >= maxInline:
				kind, reason = 2, i18n.Format(lang, i18n.UIGitLabReasonInlineLimit)
			default:
				pos := buildInlinePosition(mr, diffPos)
				body := renderInlineBody(f, lang)
				if !opts.DryRun {
					if _, err := client.CreateInlineDiscussion(ctx, opts.ProjectID, opts.MRIID, body, pos); err != nil {
						var apiErr *APIError
						if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusBadRequest {
							// GitLab rejected the fresh position too: demote to summary.
							kind, reason = 3, i18n.Format(lang, i18n.UIGitLabReasonDiffPosition)
						} else {
							return nil, fmt.Errorf("relocate inline discussion to %s:%d: %w", f.File, f.Line, err)
						}
					}
				}
			}
		}

		if kind == 0 {
			res.InlineRelocated++
			activeOpenCount++
		} else {
			demoted = append(demoted, demotedFinding{finding: f, reason: reason})
			switch kind {
			case 1:
				res.DemotedOutside++
			case 2:
				res.DemotedOverflow++
			case 3:
				res.DemotedFallback++
			}
		}

		// Retire the outdated open ghost thread (bot-only threads are deleted,
		// threads with human conversation are only resolved; "keep" leaves it).
		if retireOld && !opts.DryRun {
			if err := retireStaleBotThread(ctx, client, opts, resolvedPolicy, active); err != nil {
				return nil, err
			}
		}
	}

	// 5. Create new inline discussions up to MaxInlineComments, demoting
	// outside-diff / overflow / HTTP-400 findings cleanly to the summary note.
	for _, f := range inlineCandidates {
		if handledFP[f.Fingerprint] {
			continue
		}
		handledFP[f.Fingerprint] = true

		if !hasDiffRefs {
			demoted = append(demoted, demotedFinding{finding: f, reason: i18n.Format(lang, i18n.UIGitLabReasonOutsideDiff)})
			res.DemotedOutside++
			continue
		}

		diffPos, inDiff := diffMap.Lookup(f.File, f.Line)
		if !inDiff {
			demoted = append(demoted, demotedFinding{finding: f, reason: i18n.Format(lang, i18n.UIGitLabReasonOutsideDiff)})
			res.DemotedOutside++
			continue
		}

		if maxInline > 0 && activeOpenCount >= maxInline {
			demoted = append(demoted, demotedFinding{finding: f, reason: i18n.Format(lang, i18n.UIGitLabReasonInlineLimit)})
			res.DemotedOverflow++
			continue
		}

		pos := buildInlinePosition(mr, diffPos)

		body := renderInlineBody(f, lang)
		if !opts.DryRun {
			if _, err := client.CreateInlineDiscussion(ctx, opts.ProjectID, opts.MRIID, body, pos); err != nil {
				var apiErr *APIError
				if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusBadRequest {
					// GitLab rejected the diff position (e.g. truncated diff / moved context).
					// Fall back gracefully to the summary note rather than aborting review.
					demoted = append(demoted, demotedFinding{finding: f, reason: i18n.Format(lang, i18n.UIGitLabReasonDiffPosition)})
					res.DemotedFallback++
					continue
				}
				return nil, fmt.Errorf("create inline discussion at %s:%d: %w", f.File, f.Line, err)
			}
		}
		res.InlineCreated++
		activeOpenCount++
	}

	res.SummaryFindings = len(summaryFindings)

	// 6. Find and upsert the single sticky summary note.
	var existingSummary *Note
	for i := range notes {
		if !notes[i].System && strings.Contains(notes[i].Body, SummaryMarker) {
			existingSummary = &notes[i]
			break
		}
	}

	summaryBody := renderSummaryBody(rep, mr, res, demoted, summaryFindings, lang)
	res.SummaryBody = summaryBody

	nonIgnoredCount := len(inlineCandidates) + len(summaryFindings)
	if nonIgnoredCount == 0 && existingSummary == nil && !opts.Review.ShouldPostSummaryWhenClean() {
		res.SummaryAction = "skipped"
		return res, nil
	}

	if opts.DryRun {
		res.SummaryAction = "dry-run"
		return res, nil
	}

	if existingSummary != nil {
		if _, err := client.UpdateNote(ctx, opts.ProjectID, opts.MRIID, existingSummary.ID, summaryBody); err != nil {
			return nil, fmt.Errorf("update sticky summary note %d: %w", existingSummary.ID, err)
		}
		res.SummaryAction = "updated"
	} else {
		if _, err := client.CreateNote(ctx, opts.ProjectID, opts.MRIID, summaryBody); err != nil {
			return nil, fmt.Errorf("create sticky summary note: %w", err)
		}
		res.SummaryAction = "created"
	}

	return res, nil
}

func parseBotThread(d Discussion) (botThread, bool) {
	if len(d.Notes) == 0 {
		return botThread{}, false
	}
	root := d.Notes[0]
	m := inlineMarkerRE.FindStringSubmatch(root.Body)
	if m == nil {
		return botThread{}, false
	}
	nonSystem := 0
	for _, n := range d.Notes {
		if !n.System {
			nonSystem++
		}
	}
	sev := strings.ToLower(m[2])
	if sev == "" {
		sev = inferSeverityFromBody(root.Body)
	}
	bt := botThread{
		discussionID:    d.ID,
		rootNoteID:      root.ID,
		fingerprint:     strings.ToLower(m[1]),
		severity:        sev,
		resolved:        root.Resolved,
		hasHumanReplies: nonSystem > 1,
	}
	if root.Position != nil {
		bt.hasPosition = true
		bt.newPath = filepath.ToSlash(root.Position.NewPath)
		bt.newLine = root.Position.NewLine
		bt.headSHA = root.Position.HeadSHA
	}
	return bt, true
}

func inferSeverityFromBody(body string) string {
	firstLine := body
	if idx := strings.IndexByte(firstLine, '\n'); idx >= 0 {
		firstLine = firstLine[:idx]
	}
	switch {
	case strings.Contains(firstLine, "🔴"),
		strings.Contains(firstLine, "`error`"),
		strings.Contains(firstLine, "`ошибка`"):
		return string(rules.SeverityError)
	case strings.Contains(firstLine, "🟡"),
		strings.Contains(firstLine, "`warning`"),
		strings.Contains(firstLine, "`предупреждение`"):
		return string(rules.SeverityWarning)
	case strings.Contains(firstLine, "🔵"),
		strings.Contains(firstLine, "`info`"),
		strings.Contains(firstLine, "`инфо`"):
		return string(rules.SeverityInfo)
	default:
		return ""
	}
}

func normalizeFindingSeverity(sev string) string {
	switch strings.ToLower(strings.TrimSpace(sev)) {
	case string(rules.SeverityError):
		return string(rules.SeverityError)
	case string(rules.SeverityInfo):
		return string(rules.SeverityInfo)
	default:
		return string(rules.SeverityWarning)
	}
}

func isSeverityChanged(prevSev, currSev string) bool {
	if prevSev == "" {
		return false
	}
	return strings.ToLower(prevSev) != normalizeFindingSeverity(currSev)
}

func isSeverityEscalated(prevSev, currSev string) bool {
	if !isSeverityChanged(prevSev, currSev) {
		return false
	}
	return report.SeverityRank(normalizeFindingSeverity(currSev)) < report.SeverityRank(prevSev)
}

func pickLatestResolvedBotThread(threads []botThread, headSHA string) botThread {
	best := threads[0]
	for _, t := range threads[1:] {
		bestFresh := headSHA != "" && best.headSHA == headSHA
		candFresh := headSHA != "" && t.headSHA == headSHA
		switch {
		case candFresh && !bestFresh:
			best = t
		case bestFresh && !candFresh:
			// keep current head SHA thread
		case t.rootNoteID > best.rootNoteID:
			best = t
		}
	}
	return best
}

// pickActiveBotThread selects the thread that represents the fingerprint today:
// the most recent OPEN bot thread for it, preferring one already anchored to
// the current head SHA. ok is false only when every thread was resolved by a
// human, in which case the finding must stay suppressed.
func pickActiveBotThread(threads []botThread, headSHA string) (best botThread, ok bool) {
	for _, t := range threads {
		if t.resolved {
			continue
		}
		if !ok {
			best, ok = t, true
			continue
		}
		bestFresh := headSHA != "" && best.headSHA == headSHA
		candFresh := headSHA != "" && t.headSHA == headSHA
		switch {
		case candFresh && !bestFresh:
			best = t
		case bestFresh && !candFresh:
			// Keep the thread already sitting on the current head SHA.
		case t.rootNoteID > best.rootNoteID:
			best = t
		}
	}
	return best, ok
}

// isThreadPositionStale reports whether an open bot thread drifted away from
// the finding's current diff position: when a developer moves a line or edits
// surrounding context, GitLab cannot rebase the discussion and leaves it
// anchored to the old position.head_sha / position.new_line, showing an
// outdated code snapshot in the MR UI. Threads without position metadata are
// trusted (backwards compatibility with notes lacking position).
func isThreadPositionStale(bt botThread, f report.Finding, headSHA string) bool {
	if !bt.hasPosition {
		return false
	}
	if !strings.EqualFold(bt.newPath, filepath.ToSlash(f.File)) {
		return true
	}
	if bt.newLine != f.Line {
		return true
	}
	return headSHA != "" && bt.headSHA != "" && bt.headSHA != headSHA
}

// retireStaleBotThread removes the outdated diff snapshot of a relocated
// thread from the MR UI: empty bot-only threads are deleted outright under
// every policy except "keep"; threads that carry a human conversation are
// only resolved so the discussion stays visible in collapsed history.
func retireStaleBotThread(ctx context.Context, client *Client, opts SyncOptions, resolvedPolicy string, bt botThread) error {
	if resolvedPolicy == config.ResolvedPolicyKeep {
		return nil // Leave the old thread untouched.
	}
	if bt.hasHumanReplies {
		if err := client.ResolveDiscussion(ctx, opts.ProjectID, opts.MRIID, bt.discussionID, true); err != nil {
			return fmt.Errorf("resolve stale discussion %s: %w", bt.discussionID, err)
		}
		return nil
	}
	if bt.rootNoteID > 0 {
		if err := client.DeleteDiscussionNote(ctx, opts.ProjectID, opts.MRIID, bt.discussionID, bt.rootNoteID); err != nil {
			return fmt.Errorf("delete stale discussion %s: %w", bt.discussionID, err)
		}
	}
	return nil
}

// buildInlinePosition maps a diff-map hit onto the GitLab note position for the
// current MR diff refs (added lines omit old_line, context lines keep it).
func buildInlinePosition(mr *MergeRequest, diffPos DiffLinePos) NotePosition {
	pos := NotePosition{
		BaseSHA:      mr.DiffRefs.BaseSHA,
		StartSHA:     mr.DiffRefs.StartSHA,
		HeadSHA:      mr.DiffRefs.HeadSHA,
		PositionType: "text",
		OldPath:      diffPos.OldPath,
		NewPath:      diffPos.NewPath,
		NewLine:      diffPos.NewLine,
	}
	if !diffPos.Added && diffPos.OldLine > 0 {
		pos.OldLine = diffPos.OldLine
	}
	return pos
}

// severityLabel renders a finding severity ("error"/"warning"/"info") as a
// localized display label in the given language.
func severityLabel(sev, lang string) string {
	switch strings.ToLower(sev) {
	case string(rules.SeverityError):
		return i18n.Format(lang, i18n.UISevError)
	case string(rules.SeverityWarning):
		return i18n.Format(lang, i18n.UISevWarning)
	default:
		return i18n.Format(lang, i18n.UISevInfo)
	}
}

func renderInlineBody(f report.Finding, lang string) string {
	icon := severityIcon(f.Severity)
	var b strings.Builder
	fmt.Fprintf(&b, "%s **[%s]** `%s` — %s\n", icon, f.Rule, severityLabel(f.Severity, lang), f.MessageFor(lang))
	if f.Fixable {
		fmt.Fprintf(&b, "\n%s\n", i18n.Format(lang, i18n.UIGitLabInlineFixHint))
	}
	fmt.Fprintf(&b, "\n<!-- prereviewcal:inline fp=%s sev=%s -->", f.Fingerprint, normalizeFindingSeverity(f.Severity))
	return b.String()
}

func renderSummaryBody(rep *report.Report, mr *MergeRequest, res *SyncResult, demoted []demotedFinding, summaryFindings []report.Finding, lang string) string {
	var b strings.Builder

	totalActive := 0
	errCount := 0
	warnCount := 0
	infoCount := 0
	fixableCount := 0
	for _, f := range rep.Findings {
		if f.Placement == config.PlacementIgnore {
			continue
		}
		totalActive++
		switch strings.ToLower(f.Severity) {
		case string(rules.SeverityError):
			errCount++
		case string(rules.SeverityInfo):
			infoCount++
		default:
			warnCount++
		}
		if f.Fixable {
			fixableCount++
		}
	}

	switch {
	case totalActive == 0:
		b.WriteString(i18n.Format(lang, i18n.UIGitLabSummaryClean) + "\n\n")
	case errCount > 0:
		fmt.Fprintf(&b, "%s\n\n", i18n.Format(lang, i18n.UIGitLabSummaryErrors, totalActive))
	default:
		fmt.Fprintf(&b, "%s\n\n", i18n.Format(lang, i18n.UIGitLabSummaryWarnings, totalActive))
	}

	if totalActive > 0 {
		sevLine := []string{
			i18n.Format(lang, i18n.UIGitLabMetaErrors, errCount),
			i18n.Format(lang, i18n.UIGitLabMetaWarnings, warnCount),
			i18n.Format(lang, i18n.UIGitLabMetaInfo, infoCount),
		}
		b.WriteString(strings.Join(sevLine, " · ") + "\n\n")
	}

	// Metadata line.
	shortSHA := res.HeadSHA
	if len(shortSHA) > 8 {
		shortSHA = shortSHA[:8]
	}
	var meta []string
	if shortSHA != "" {
		meta = append(meta, i18n.Format(lang, i18n.UIGitLabMetaCommit, shortSHA))
	}
	meta = append(meta, i18n.Format(lang, i18n.UIGitLabMetaFiles, rep.Summary.FilesChecked))
	openInline := res.InlineCreated + res.InlineKept + res.InlineRelocated
	meta = append(meta, i18n.Format(lang, i18n.UIGitLabMetaInline, openInline))
	if res.InlineResolved+res.InlineDeleted > 0 {
		meta = append(meta, i18n.Format(lang, i18n.UIGitLabMetaResolved, res.InlineResolved+res.InlineDeleted))
	}
	if res.InlineSuppressed > 0 {
		meta = append(meta, i18n.Format(lang, i18n.UIGitLabMetaSuppressed, res.InlineSuppressed))
	}
	meta = append(meta, i18n.Format(lang, i18n.UIGitLabMetaInSummary, len(summaryFindings)+len(demoted)))
	b.WriteString(strings.Join(meta, " · ") + "\n\n")

	if fixableCount > 0 {
		target := "main"
		if mr != nil && mr.TargetBranch != "" {
			target = mr.TargetBranch
		}
		fmt.Fprintf(&b, "%s\n> ```bash\n> prereviewcal fix --git-base origin/%s\n> ```\n\n",
			i18n.Format(lang, i18n.UIGitLabFixCallout, fixableCount), target)
	}

	// Demoted high-priority findings stay visible (not collapsed).
	if len(demoted) > 0 {
		fmt.Fprintf(&b, "%s\n\n", i18n.Format(lang, i18n.UIGitLabDemotedHeader, len(demoted)))
		b.WriteString(i18n.Format(lang, i18n.UIGitLabDemotedTableHeader) + "\n")
		b.WriteString("| --- | ---: | --- | --- | --- | --- |\n")
		for _, df := range demoted {
			f := df.finding
			fmt.Fprintf(&b, "| `%s` | %d | `%s` | %s %s | %s | %s |\n",
				escapeMDCell(f.File), f.Line, f.Rule, severityIcon(f.Severity), severityLabel(f.Severity, lang),
				escapeMDCell(df.reason), escapeMDCell(f.MessageFor(lang)))
		}
		b.WriteString("\n")
	}

	// Summary-tier findings grouped by file in collapsible <details> blocks.
	if len(summaryFindings) > 0 {
		fmt.Fprintf(&b, "%s\n\n", i18n.Format(lang, i18n.UIGitLabStyleHeader, len(summaryFindings)))

		byFile := make(map[string][]report.Finding)
		var fileOrder []string
		for _, f := range summaryFindings {
			if _, exists := byFile[f.File]; !exists {
				fileOrder = append(fileOrder, f.File)
			}
			byFile[f.File] = append(byFile[f.File], f)
		}
		sort.Strings(fileOrder)

		for _, file := range fileOrder {
			items := byFile[file]
			fmt.Fprintf(&b, "<details>\n<summary><code>%s</code> (%d)</summary>\n\n", escapeHTML(file), len(items))
			b.WriteString(i18n.Format(lang, i18n.UIGitLabStyleTableHeader) + "\n")
			b.WriteString("| ---: | --- | --- | :---: | --- |\n")
			for _, f := range items {
				fixMark := ""
				if f.Fixable {
					fixMark = i18n.Format(lang, i18n.UIGitLabFixYes)
				}
				fmt.Fprintf(&b, "| %d | `%s` | %s %s | %s | %s |\n",
					f.Line, f.Rule, severityIcon(f.Severity), severityLabel(f.Severity, lang), fixMark, escapeMDCell(f.MessageFor(lang)))
			}
			b.WriteString("\n</details>\n\n")
		}
	}

	b.WriteString(SummaryMarker)
	return b.String()
}

func severityIcon(sev string) string {
	switch strings.ToLower(sev) {
	case string(rules.SeverityError):
		return "🔴"
	case string(rules.SeverityWarning):
		return "🟡"
	default:
		return "🔵"
	}
}

func escapeMDCell(s string) string {
	s = strings.ReplaceAll(s, "\r\n", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "|", `\|`)
	return s
}

func escapeHTML(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
	return r.Replace(s)
}
