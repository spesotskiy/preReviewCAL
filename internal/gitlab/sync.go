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
	"time"

	"ripside/internal/config"
	"ripside/internal/i18n"
	"ripside/internal/report"
	"ripside/internal/rules"
)

const (
	// SummaryMarker identifies the single sticky summary note maintained by ripSide.
	SummaryMarker = "<!-- ripside:summary -->"
	// legacySummaryMarker is the marker written by PreReviewCAL before the rename;
	// it is still recognized when reading existing MR state.
	legacySummaryMarker = "<!-- prereviewcal:summary -->"
	// summaryAckMarkerPrefix opens the hidden machine-readable list of warning
	// fingerprints a human acknowledged by resolving the summary discussion
	// ("Resolve thread" on the summary). Such warnings are not recreated as
	// inline threads on later pushes until they disappear or change identity.
	summaryAckMarkerPrefix       = "<!-- ripside:summary-ack fps="
	legacySummaryAckMarkerPrefix = "<!-- prereviewcal:summary-ack fps="
)

var inlineMarkerRE = regexp.MustCompile(`<!--\s*(?:ripside|prereviewcal):inline\s+fp=([0-9a-fA-F]+)(?:\s+sev=(error|warning|info))?\s*-->`)
var summaryAckRE = regexp.MustCompile(`<!--\s*(?:ripside|prereviewcal):summary-ack\s+fps=([0-9a-fA-F,]+)\s*-->`)

// isBotInlineNote reports whether body carries an inline finding marker written
// by ripSide or by legacy PreReviewCAL.
func isBotInlineNote(body string) bool {
	return strings.Contains(body, "ripside:inline") || strings.Contains(body, "prereviewcal:inline")
}

// hasSummaryMarker reports whether body carries the ripSide or legacy
// PreReviewCAL sticky-summary marker.
func hasSummaryMarker(body string) bool {
	return strings.Contains(body, SummaryMarker) || strings.Contains(body, legacySummaryMarker)
}

// SyncOptions controls how a report is synchronized to a GitLab Merge Request.
type SyncOptions struct {
	ProjectID string
	MRIID     int
	Review    config.ReviewConfig
	DryRun    bool
	// Language is the output language for MR comment bodies ("rus"/"enu");
	// empty or unknown values fall back to the default language (rus).
	Language string
	// NotifyUser enables one summary mentioning this GitLab login per pipeline.
	NotifyUser string
	PipelineID string
	// RequireSnapshot rejects reports without both analyzed commit SHAs and
	// requires them to match the MR's DiffRefs. Mutating CLI commands should
	// set this; false preserves compatibility for legacy report callers/dry-runs.
	RequireSnapshot       bool
	SnapshotRetryAttempts int
	SnapshotRetryDelay    time.Duration
	Sleep                 func(context.Context, time.Duration) error
}

// SyncResult summarizes every action performed (or planned in DryRun) on the MR.
type SyncResult struct {
	MRWebURL         string
	TargetBranch     string
	HeadSHA          string
	InlineCreated    int
	InlineKept       int
	InlineRelocated  int // drifted open thread recreated at the current (file, line); a new head SHA alone does NOT relocate
	InlineSuppressed int // still present in code, but manually resolved by a human
	InlineResolved   int // fixed in code -> auto-resolved
	InlineDeleted    int // fixed in code -> deleted (under delete-empty policy)
	DemotedOutside   int // inline finding whose line is not in MR diff
	DemotedOverflow  int // inline finding exceeding maxInlineComments cap
	DemotedFallback  int // inline finding rejected by GitLab with HTTP 400/422
	SummaryFindings  int
	SummaryAction    string // "created" | "updated" | "skipped" | "dry-run"
	SummaryBody      string
	PipelineSummary  string // empty if disabled or already posted for this pipeline
	inlineNoteIDs    map[string]int
	suppressedFPs    map[string]bool

	InlineDraftsPublished  int // inline draft notes materialized via one bulk_publish call (one consolidated notification)
	SummarySuppressed      int // non-error summary/demoted findings suppressed via resolved summary discussion
	ActiveWarnings         int // unsuppressed non-ignored warning/info findings remaining
	ActiveErrors           int // unsuppressed non-ignored error findings remaining
	SuppressedFingerprints map[string]bool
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
	finding    report.Finding
	reason     string
	suppressed bool // acknowledged via a resolved summary discussion (SummarySuppressed)
}

// existingSummary locates the sticky summary maintained on the MR. The modern
// format is a resolvable top-level discussion whose "Resolve thread" button
// acknowledges (suppresses) the warning fingerprints listed in its hidden ack
// marker; legacy MRs still carry a plain non-resolvable note.
type existingSummary struct {
	isDiscussion bool
	discussionID string
	noteID       int // root note ID of the discussion, or the legacy note ID
	resolved     bool
	body         string
}

// findExistingSummary searches discussions first (current summary format) and
// falls back to plain notes for backward compatibility with older MRs.
func findExistingSummary(discussions []Discussion, notes []Note) *existingSummary {
	for _, d := range discussions {
		if len(d.Notes) == 0 {
			continue
		}
		root := d.Notes[0]
		if root.System || !hasSummaryMarker(root.Body) {
			continue
		}
		return &existingSummary{
			isDiscussion: !d.IndividualNote,
			discussionID: d.ID,
			noteID:       root.ID,
			resolved:     root.Resolved,
			body:         root.Body,
		}
	}
	for i := range notes {
		if notes[i].System || !hasSummaryMarker(notes[i].Body) {
			continue
		}
		return &existingSummary{isDiscussion: false, noteID: notes[i].ID, body: notes[i].Body}
	}
	return nil
}

// parseSummaryAckFPs extracts the acknowledged fingerprint set from the hidden
// summary-ack marker. Returns nil when the marker is absent (legacy body).
func parseSummaryAckFPs(body string) map[string]bool {
	m := summaryAckRE.FindStringSubmatch(body)
	if m == nil {
		return nil
	}
	out := make(map[string]bool)
	for _, fp := range strings.Split(m[1], ",") {
		fp = strings.ToLower(strings.TrimSpace(fp))
		if fp != "" {
			out[fp] = true
		}
	}
	return out
}

// SyncMR synchronizes rep to the target GitLab Merge Request idempotently:
// important findings are synced as diff-anchored inline discussions keyed by
// hidden fingerprints, and all findings appear in one sticky summary.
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
	pipelineID, err := validatePipelineNotification(opts.NotifyUser, opts.PipelineID)
	if err != nil {
		return nil, err
	}

	// Output language for MR comment bodies (empty / unknown -> default rus).
	lang := i18n.Normalize(opts.Language)

	snapshotGuard := opts.RequireSnapshot || rep.BaseSHA != "" || rep.HeadSHA != ""
	mr, err := client.GetMergeRequest(ctx, opts.ProjectID, opts.MRIID)
	if err != nil {
		return nil, fmt.Errorf("fetch merge request !%d: %w", opts.MRIID, err)
	}
	if snapshotGuard && strings.TrimSpace(mr.SHA) != "" &&
		strings.EqualFold(strings.TrimSpace(mr.SHA), strings.TrimSpace(rep.HeadSHA)) &&
		!strings.EqualFold(strings.TrimSpace(mr.SHA), strings.TrimSpace(mr.DiffRefs.HeadSHA)) {
		attempts := opts.SnapshotRetryAttempts
		if attempts == 0 {
			attempts = 4
		}
		delay := opts.SnapshotRetryDelay
		if delay <= 0 {
			delay = 1500 * time.Millisecond
		}
		sleep := opts.Sleep
		if sleep == nil {
			sleep = contextSleep
		}
		for attempt := 0; attempts > 0 && attempt < attempts; attempt++ {
			if err := sleep(ctx, delay); err != nil {
				return nil, fmt.Errorf("wait for GitLab MR diff refs: %w", err)
			}
			mr, err = client.GetMergeRequest(ctx, opts.ProjectID, opts.MRIID)
			if err != nil {
				return nil, fmt.Errorf("fetch merge request !%d: %w", opts.MRIID, err)
			}
			// Only wait for Sidekiq when this report still describes the current
			// source head. A newer source head means the report is stale.
			if !strings.EqualFold(strings.TrimSpace(mr.SHA), strings.TrimSpace(rep.HeadSHA)) ||
				strings.EqualFold(strings.TrimSpace(mr.SHA), strings.TrimSpace(mr.DiffRefs.HeadSHA)) {
				break
			}
		}
	}
	if err := validateReportSnapshot(rep, mr, opts.RequireSnapshot); err != nil {
		return nil, err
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

	// Re-read refs after acquiring all remote state and before any mutation
	// (including draft cleanup). This detects pushes during state acquisition.
	// GitLab exposes no transaction/conditional-write API for these independent
	// requests, so a push after this check and before a later mutation remains
	// an unavoidable race.
	if snapshotGuard {
		currentMR, err := client.GetMergeRequest(ctx, opts.ProjectID, opts.MRIID)
		if err != nil {
			return nil, fmt.Errorf("recheck merge request !%d snapshot before sync: %w", opts.MRIID, err)
		}
		if err := validateReportSnapshot(rep, currentMR, opts.RequireSnapshot); err != nil {
			return nil, fmt.Errorf("merge request snapshot changed during state acquisition: %w", err)
		}
		if !sameSnapshotRefs(mr.DiffRefs, currentMR.DiffRefs) {
			return nil, fmt.Errorf("merge request !%d diff refs changed during state acquisition; regenerate the report for the current MR snapshot", opts.MRIID)
		}
		mr = currentMR
	}

	headSHA := mr.DiffRefs.HeadSHA
	if headSHA == "" {
		headSHA = mr.SHA
	}
	res := &SyncResult{
		MRWebURL:               mr.WebURL,
		TargetBranch:           mr.TargetBranch,
		HeadSHA:                headSHA,
		SuppressedFingerprints: make(map[string]bool),
	}

	// 0. Locate the sticky summary BEFORE reconciling inline threads: when a
	//    human resolved the summary discussion, the fingerprints listed in its
	//    hidden ack marker suppress non-error warnings (no new inline thread,
	//    no warning counters) until they disappear or a new finding shows up.
	existingSummary := findExistingSummary(discussions, notes)
	var ackedFPs map[string]bool
	if existingSummary != nil && existingSummary.isDiscussion && existingSummary.resolved {
		ackedFPs = parseSummaryAckFPs(existingSummary.body)
	}
	// Fingerprints excluded from ActiveWarnings/ActiveErrors (human-resolved
	// inline threads plus summary-acknowledged warnings).
	suppressedFPs := make(map[string]bool)
	res.suppressedFPs = suppressedFPs
	res.inlineNoteIDs = make(map[string]int)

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
	batch := &inlineBatcher{client: client, opts: opts}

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
			res.inlineNoteIDs[latestResolved.fingerprint] = latestResolved.rootNoteID
			if !isSeverityChanged(latestResolved.severity, f.Severity) {
				res.InlineSuppressed++
				if !isErrorFinding(f) {
					suppressedFPs[strings.ToLower(f.Fingerprint)] = true
				}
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
				if !isErrorFinding(f) {
					suppressedFPs[strings.ToLower(f.Fingerprint)] = true
				}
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
			delete(res.inlineNoteIDs, latestResolved.fingerprint)
			retireOld = false
		} else if !isThreadPositionStale(active, f, headSHA) {
			if isSeverityChanged(active.severity, f.Severity) && !opts.DryRun && active.rootNoteID > 0 {
				body := renderInlineBody(f, lang)
				if _, err := client.UpdateDiscussionNote(ctx, opts.ProjectID, opts.MRIID, active.discussionID, active.rootNoteID, body); err != nil {
					return nil, fmt.Errorf("update discussion %s severity: %w", active.discussionID, err)
				}
			}
			res.inlineNoteIDs[active.fingerprint] = active.rootNoteID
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
					st, serr := batch.stage(ctx, f, body, pos)
					if serr != nil {
						return nil, serr
					}
					if st == inlineStageRejected {
						// GitLab rejected the fresh position too: demote to summary.
						kind, reason = 3, i18n.Format(lang, i18n.UIGitLabReasonDiffPosition)
					} else if retireOld {
						// Defer retiring the stale ghost thread until the replacement
						// batch is actually published (batch.finish): if the bulk
						// publish fails, the existing discussion must not be lost.
						batch.retire = append(batch.retire, active)
					}
				}
			}
		}

		if kind == 0 {
			res.inlineNoteIDs[strings.ToLower(f.Fingerprint)] = 0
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
			// The finding got demoted instead of relocated: the outdated ghost
			// thread has no replacement, so retire it right away (bot-only threads
			// are deleted, threads with human conversation are only resolved;
			// the "keep" policy leaves it untouched).
			if retireOld && !opts.DryRun {
				if err := retireStaleBotThread(ctx, client, opts, resolvedPolicy, active); err != nil {
					return nil, err
				}
			}
		}
	}

	// 5. Create new inline discussions up to MaxInlineComments, demoting
	// outside-diff / overflow / HTTP-400/422 findings cleanly to the summary
	// note. Warnings already acknowledged via a resolved summary discussion
	// are suppressed outright: no new thread even with free cap budget, and no
	// cap slot is consumed. Error findings are never suppressed this way.
	for _, f := range inlineCandidates {
		if handledFP[f.Fingerprint] {
			continue
		}
		handledFP[f.Fingerprint] = true

		if !isErrorFinding(f) && ackedFPs[strings.ToLower(f.Fingerprint)] {
			demoted = append(demoted, demotedFinding{finding: f, suppressed: true})
			res.SummarySuppressed++
			suppressedFPs[strings.ToLower(f.Fingerprint)] = true
			continue
		}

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
			st, serr := batch.stage(ctx, f, body, pos)
			if serr != nil {
				return nil, serr
			}
			if st == inlineStageRejected {
				// GitLab rejected the diff position (e.g. truncated diff / moved context).
				// Fall back gracefully to the summary note rather than aborting review.
				demoted = append(demoted, demotedFinding{finding: f, reason: i18n.Format(lang, i18n.UIGitLabReasonDiffPosition)})
				res.DemotedFallback++
				continue
			}
		}
		res.inlineNoteIDs[strings.ToLower(f.Fingerprint)] = 0
		res.InlineCreated++
		activeOpenCount++
	}

	res.SummaryFindings = len(summaryFindings)

	// 6. Summary accounting: split summary-tier and demoted findings into
	// errors, already-acknowledged warnings (suppressed) and genuinely new
	// warnings; the latter two decide the resolvable summary discussion status.
	hasSummaryError := false
	hasNewSummaryWarning := false
	currentNonErrorFPs := make(map[string]bool)
	for i := range demoted {
		df := &demoted[i]
		if isErrorFinding(df.finding) {
			hasSummaryError = true
			continue
		}
		fp := strings.ToLower(df.finding.Fingerprint)
		currentNonErrorFPs[fp] = true
		if df.suppressed {
			continue // already counted while creating inline candidates
		}
		if ackedFPs[fp] {
			df.suppressed = true
			res.SummarySuppressed++
			suppressedFPs[fp] = true
			continue
		}
		hasNewSummaryWarning = true
	}
	for _, f := range summaryFindings {
		if isErrorFinding(f) {
			hasSummaryError = true
			continue
		}
		fp := strings.ToLower(f.Fingerprint)
		currentNonErrorFPs[fp] = true
		if ackedFPs[fp] {
			res.SummarySuppressed++
			suppressedFPs[fp] = true
			continue
		}
		hasNewSummaryWarning = true
	}

	// 7. Unsuppressed non-ignored findings still on the table drive the CI
	// warning/error counters (suppressed = human-resolved inline threads and
	// summary-acknowledged warnings).
	for _, f := range rep.Findings {
		if f.Placement == config.PlacementIgnore {
			continue
		}
		if suppressedFPs[strings.ToLower(f.Fingerprint)] {
			continue
		}
		if isErrorFinding(f) {
			res.ActiveErrors++
		} else {
			res.ActiveWarnings++
		}
	}
	for fp := range suppressedFPs {
		res.SuppressedFingerprints[fp] = true
	}

	if !opts.DryRun {
		if err := batch.finish(ctx, res, resolvedPolicy); err != nil {
			return nil, err
		}
		// bulk_publish returns 204. Draft IDs are not the published note IDs.
		if mr.WebURL != "" && res.InlineCreated+res.InlineRelocated > 0 {
			published, err := client.ListDiscussions(ctx, opts.ProjectID, opts.MRIID)
			if err != nil {
				return nil, fmt.Errorf("fetch published inline discussions: %w", err)
			}
			for _, d := range published {
				bt, ok := parseBotThread(d)
				if !ok || bt.resolved || bt.headSHA != headSHA {
					continue
				}
				if id, linked := res.inlineNoteIDs[bt.fingerprint]; linked && bt.rootNoteID > id {
					res.inlineNoteIDs[bt.fingerprint] = bt.rootNoteID
				}
			}
		}
	}

	// 8. Upsert the single sticky summary: resolvable discussion (modern
	// servers) or legacy plain note, respecting the human Resolve-thread ack.
	nonIgnoredCount := len(inlineCandidates) + len(summaryFindings)
	if nonIgnoredCount == 0 && existingSummary == nil && !opts.Review.ShouldPostSummaryWhenClean() && opts.NotifyUser == "" {
		res.SummaryAction = "skipped"
		return res, nil
	}

	summaryKeptResolved := false
	summaryReopen := false
	if existingSummary != nil && existingSummary.isDiscussion && existingSummary.resolved {
		if hasSummaryError || hasNewSummaryWarning {
			summaryReopen = true
		} else {
			summaryKeptResolved = true
		}
	}

	// Ack marker: reopened / fresh summaries list ALL current non-error fps so
	// the next Resolve covers everything visible; a kept-resolved summary lists
	// only current ∩ already-acked, so a fixed warning that later returns is
	// treated as new (and reopens the summary).
	ackFPs := sortedSetKeys(currentNonErrorFPs)
	if summaryKeptResolved {
		kept := make(map[string]bool, len(ackFPs))
		for _, fp := range ackFPs {
			if ackedFPs[fp] {
				kept[fp] = true
			}
		}
		ackFPs = sortedSetKeys(kept)
	}

	summaryBody := renderSummaryBody(rep, mr, res, demoted, summaryFindings, lang, ackFPs, summaryKeptResolved)
	summaryBody, resetBody := prepareSummaryNotification(summaryBody, existingSummary, notes, opts, pipelineID, rep, res)
	res.SummaryBody = summaryBody

	if opts.DryRun {
		res.SummaryAction = "dry-run"
		return res, nil
	}

	if existingSummary == nil {
		// A resolvable summary discussion (with Resolve-thread suppression) is
		// only posted on servers that expose the modern GitLab flows: if even
		// the Draft Notes API is missing, keep the legacy plain sticky note.
		if err := batch.probe(ctx); err != nil {
			return nil, err
		}
		if batch.fallback {
			if _, err := client.CreateNote(ctx, opts.ProjectID, opts.MRIID, summaryBody); err != nil {
				return nil, fmt.Errorf("create sticky summary note: %w", err)
			}
		} else {
			disc, err := client.CreateDiscussion(ctx, opts.ProjectID, opts.MRIID, summaryBody)
			if err != nil {
				return nil, fmt.Errorf("create sticky summary discussion: %w", err)
			}
			if nonIgnoredCount == 0 && resolvedPolicy != config.ResolvedPolicyKeep {
				if err := client.ResolveDiscussion(ctx, opts.ProjectID, opts.MRIID, disc.ID, true); err != nil {
					return nil, fmt.Errorf("resolve clean summary discussion %s: %w", disc.ID, err)
				}
			}
		}
		res.SummaryAction = "created"
		return res, nil
	}

	update := func(body string) error {
		if existingSummary.isDiscussion {
			_, err := client.UpdateDiscussionNote(ctx, opts.ProjectID, opts.MRIID, existingSummary.discussionID, existingSummary.noteID, body)
			return err
		}
		_, err := client.UpdateNote(ctx, opts.ProjectID, opts.MRIID, existingSummary.noteID, body)
		return err
	}
	if resetBody != "" {
		if err := update(resetBody); err != nil {
			return nil, fmt.Errorf("reset sticky summary mention: %w", err)
		}
	}
	if summaryReopen {
		if err := client.ResolveDiscussion(ctx, opts.ProjectID, opts.MRIID, existingSummary.discussionID, false); err != nil {
			return nil, fmt.Errorf("reopen summary discussion %s: %w", existingSummary.discussionID, err)
		}
	}
	if resetBody != "" || summaryBody != existingSummary.body {
		if err := update(summaryBody); err != nil {
			return nil, fmt.Errorf("update sticky summary note %d: %w", existingSummary.noteID, err)
		}
	}
	if existingSummary.isDiscussion && !existingSummary.resolved && nonIgnoredCount == 0 && resolvedPolicy != config.ResolvedPolicyKeep {
		if err := client.ResolveDiscussion(ctx, opts.ProjectID, opts.MRIID, existingSummary.discussionID, true); err != nil {
			return nil, fmt.Errorf("resolve clean summary discussion %s: %w", existingSummary.discussionID, err)
		}
	}
	res.SummaryAction = "updated"
	return res, nil
}

func validateReportSnapshot(rep *report.Report, mr *MergeRequest, require bool) error {
	baseSHA := strings.TrimSpace(rep.BaseSHA)
	headSHA := strings.TrimSpace(rep.HeadSHA)
	if require && (baseSHA == "" || headSHA == "") {
		return fmt.Errorf("report is missing analyzed commit SHAs; regenerate the report from the current Git snapshot before syncing MR notes")
	}
	if !require && baseSHA == "" && headSHA == "" {
		// Legacy reports remain readable and usable by existing callers.
		return nil
	}
	if baseSHA == "" || headSHA == "" {
		return fmt.Errorf("report has incomplete snapshot provenance (both baseSha and headSha are required); regenerate the report before syncing MR notes")
	}
	if mr == nil || strings.TrimSpace(mr.DiffRefs.BaseSHA) == "" ||
		strings.TrimSpace(mr.DiffRefs.HeadSHA) == "" || strings.TrimSpace(mr.DiffRefs.StartSHA) == "" {
		return fmt.Errorf("GitLab MR diff refs are missing commit SHAs; refusing to sync snapshot-bound report")
	}
	if sourceSHA := strings.TrimSpace(mr.SHA); sourceSHA != "" && !strings.EqualFold(sourceSHA, strings.TrimSpace(mr.DiffRefs.HeadSHA)) {
		return fmt.Errorf("GitLab MR diff refs are not current for source head %s; retry after GitLab updates the diff", sourceSHA)
	}
	if !strings.EqualFold(baseSHA, strings.TrimSpace(mr.DiffRefs.BaseSHA)) ||
		!strings.EqualFold(headSHA, strings.TrimSpace(mr.DiffRefs.HeadSHA)) {
		return fmt.Errorf("report snapshot (%s..%s) does not match current MR diff refs (%s..%s); regenerate the report for the current Git snapshot",
			baseSHA, headSHA, mr.DiffRefs.BaseSHA, mr.DiffRefs.HeadSHA)
	}
	return nil
}

func sameSnapshotRefs(a, b DiffRefs) bool {
	return strings.EqualFold(strings.TrimSpace(a.BaseSHA), strings.TrimSpace(b.BaseSHA)) &&
		strings.EqualFold(strings.TrimSpace(a.HeadSHA), strings.TrimSpace(b.HeadSHA)) &&
		strings.EqualFold(strings.TrimSpace(a.StartSHA), strings.TrimSpace(b.StartSHA))
}

// inlineBatcher publishes new and relocated inline threads as GitLab DRAFT
// notes and materializes the whole batch with a single bulk_publish call.
// GitLab decides which notifications to send. Servers without the Draft Notes
// API (HTTP 404/405) fall back to direct CreateInlineDiscussion calls.
type inlineBatcher struct {
	client *Client
	opts   SyncOptions

	draftIDs []int       // draft notes successfully staged this run
	fallback bool        // Draft Notes API unavailable: create discussions directly
	probed   bool        // ListDraftNotes availability probe + stale bot draft cleanup already done
	retire   []botThread // stale ghost threads to retire once the batch publishes
}

const (
	inlineStageStaged   = iota // thread staged as a draft note (or created directly in fallback mode)
	inlineStageRejected        // GitLab rejected the diff position with HTTP 400/422
)

// isDraftAPIUnsupported reports whether err is the classic "endpoint missing"
// answer of an old GitLab (404) or a method rejection (405).
func isDraftAPIUnsupported(err error) bool {
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr.StatusCode == http.StatusNotFound || apiErr.StatusCode == http.StatusMethodNotAllowed
	}
	return false
}

// isInlineRejected reports whether err is GitLab refusing the note/position
// payload (400 Bad Request / 422 Unprocessable Entity), which must demote the
// finding to the summary instead of aborting the whole sync.
func isInlineRejected(err error) bool {
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr.StatusCode == http.StatusBadRequest || apiErr.StatusCode == http.StatusUnprocessableEntity
	}
	return false
}

// probe lists pending draft notes once and discards unfinished bot drafts left
// by an interrupted previous run. Drafts authored by humans are never touched.
func (b *inlineBatcher) probe(ctx context.Context) error {
	if b.probed {
		return nil
	}
	b.probed = true
	drafts, err := b.client.ListDraftNotes(ctx, b.opts.ProjectID, b.opts.MRIID)
	if err != nil {
		if isDraftAPIUnsupported(err) {
			b.fallback = true
			return nil
		}
		return fmt.Errorf("list draft notes: %w", err)
	}
	for _, d := range drafts {
		if !isBotInlineNote(d.Note) && !hasSummaryMarker(d.Note) {
			continue
		}
		if err := b.client.DeleteDraftNote(ctx, b.opts.ProjectID, b.opts.MRIID, d.ID); err != nil {
			return fmt.Errorf("delete stale bot draft note %d: %w", d.ID, err)
		}
	}
	return nil
}

// stage creates (or re-anchors, when relocating) one inline thread: preferably
// as a staged draft note published later in bulk, via a direct discussion when
// the server has no Draft Notes API. A GitLab 400/422 on the position yields
// inlineStageRejected so the caller demotes the finding cleanly to the summary.
func (b *inlineBatcher) stage(ctx context.Context, f report.Finding, body string, pos NotePosition) (int, error) {
	if err := b.probe(ctx); err != nil {
		return 0, err
	}
	if b.fallback {
		return b.createDirect(ctx, f, body, pos)
	}
	draft, err := b.client.CreateDraftNote(ctx, b.opts.ProjectID, b.opts.MRIID, body, &pos)
	if err == nil {
		if b.opts.NotifyUser != "" && draft.ID <= 0 {
			return 0, fmt.Errorf("GitLab returned no ID for inline draft at %s:%d", f.File, f.Line)
		}
		b.draftIDs = append(b.draftIDs, draft.ID)
		return inlineStageStaged, nil
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		switch {
		case apiErr.StatusCode == http.StatusNotFound || apiErr.StatusCode == http.StatusMethodNotAllowed:
			// Draft Notes endpoint vanished (old GitLab): retry this very thread
			// the direct way so a partially supported API never loses findings.
			b.fallback = true
			return b.createDirect(ctx, f, body, pos)
		case apiErr.StatusCode == http.StatusBadRequest || apiErr.StatusCode == http.StatusUnprocessableEntity:
			return inlineStageRejected, nil
		}
	}
	return 0, fmt.Errorf("stage inline draft note at %s:%d: %w", f.File, f.Line, err)
}

func (b *inlineBatcher) createDirect(ctx context.Context, f report.Finding, body string, pos NotePosition) (int, error) {
	if _, err := b.client.CreateInlineDiscussion(ctx, b.opts.ProjectID, b.opts.MRIID, body, pos); err != nil {
		if isInlineRejected(err) {
			return inlineStageRejected, nil
		}
		return 0, fmt.Errorf("create inline discussion at %s:%d: %w", f.File, f.Line, err)
	}
	return inlineStageStaged, nil
}

// finish publishes every staged inline thread with exactly one bulk_publish
// call and only retires relocated ghost threads once the batch really landed:
// a failed publish must never leave the MR without the old thread AND without
// the new one.
func (b *inlineBatcher) finish(ctx context.Context, res *SyncResult, resolvedPolicy string) error {
	if n := len(b.draftIDs); n > 0 {
		var err error
		if b.opts.NotifyUser != "" {
			err = b.client.publishDraftIDs(ctx, b.opts.ProjectID, b.opts.MRIID, b.draftIDs)
		} else {
			err = b.client.BulkPublishDraftNotes(ctx, b.opts.ProjectID, b.opts.MRIID)
		}
		if err != nil {
			return fmt.Errorf("bulk publish %d draft notes: %w", n, err)
		}
		res.InlineDraftsPublished = n
	}
	for _, bt := range b.retire {
		if err := retireStaleBotThread(ctx, b.client, b.opts, resolvedPolicy, bt); err != nil {
			return err
		}
	}
	return nil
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
// the finding's current position: ONLY a changed file path or line number
// makes it stale (GitLab cannot rebase a discussion when the anchored line
// moves, leaving an outdated diff snapshot in the MR UI). A new head SHA by
// itself never relocates anything: GitLab keeps re-rendering the thread diff
// context after pushes, so recreating such threads would only churn the MR UI
// and re-notify participants on every commit. Threads without position
// metadata are trusted (backwards compatibility with notes lacking position).
func isThreadPositionStale(bt botThread, f report.Finding, headSHA string) bool {
	if !bt.hasPosition {
		return false
	}
	if !strings.EqualFold(bt.newPath, filepath.ToSlash(f.File)) {
		return true
	}
	return bt.newLine != f.Line
}

// isErrorFinding normalizes a finding's severity and reports whether it is an
// error. Error findings are never suppressed by summary-ack or human resolve.
func isErrorFinding(f report.Finding) bool {
	return normalizeFindingSeverity(f.Severity) == string(rules.SeverityError)
}

// sortedSetKeys returns map keys as a sorted slice (stable ack markers).
func sortedSetKeys(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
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
	fmt.Fprintf(&b, "\n<!-- ripside:inline fp=%s sev=%s -->", f.Fingerprint, normalizeFindingSeverity(f.Severity))
	return b.String()
}

func renderSummaryBody(rep *report.Report, mr *MergeRequest, res *SyncResult, demoted []demotedFinding, summaryFindings []report.Finding, lang string, ackFPs []string, keptResolved bool) string {
	var b strings.Builder
	findings := make([]report.Finding, 0, len(rep.Findings))
	hasErrors := false
	fixableCount := 0
	suppressedCount, attachedCount := 0, 0
	for _, f := range rep.Findings {
		if f.Placement == config.PlacementIgnore {
			continue
		}
		fp := strings.ToLower(f.Fingerprint)
		if res.suppressedFPs[fp] && !isErrorFinding(f) {
			suppressedCount++
		}
		if _, attached := res.inlineNoteIDs[fp]; attached {
			attachedCount++
		}
		findings = append(findings, f)
		if isErrorFinding(f) {
			hasErrors = true
		}
		if f.Fixable && !(res.suppressedFPs[fp] && !isErrorFinding(f)) {
			fixableCount++
		}
	}

	sort.SliceStable(findings, func(i, j int) bool {
		if findings[i].File != findings[j].File {
			return findings[i].File < findings[j].File
		}
		if findings[i].Line != findings[j].Line {
			return findings[i].Line < findings[j].Line
		}
		return findings[i].Rule < findings[j].Rule
	})
	total := len(findings)
	reasons := make(map[string]string, len(demoted))
	for _, df := range demoted {
		reasons[strings.ToLower(df.finding.Fingerprint)] = df.reason
	}
	switch {
	case total == 0:
		b.WriteString(i18n.Format(lang, i18n.UIGitLabSummaryClean) + "\n\n")
	case !hasErrors && suppressedCount == total:
		fmt.Fprintf(&b, "%s\n\n", i18n.Format(lang, i18n.UIGitLabSummaryAllSuppressed, total))
	default:
		title := i18n.UIGitLabSummaryWarnings
		if hasErrors {
			title = i18n.UIGitLabSummaryErrors
		}
		fmt.Fprintf(&b, "%s (%s)\n\n", i18n.Format(lang, title, total), formatStyleSeverityCounts(findings))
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
	if res.InlineResolved+res.InlineDeleted > 0 {
		meta = append(meta, i18n.Format(lang, i18n.UIGitLabMetaResolved, res.InlineResolved+res.InlineDeleted))
	}
	b.WriteString(strings.Join(meta, " · ") + "\n\n")
	if total > 0 {
		b.WriteString(i18n.Format(lang, i18n.UIGitLabMetaTriage, total-suppressedCount, suppressedCount, attachedCount, attachedCount-res.InlineSuppressed) + "\n\n")
	}

	// All remaining summary warnings acknowledged via Resolve-thread: reassure
	// the team that no further inline churn / notifications will happen.
	if keptResolved && res.SummarySuppressed > 0 {
		fmt.Fprintf(&b, "%s\n\n", i18n.Format(lang, i18n.UIGitLabSummarySuppressedBanner, res.SummarySuppressed))
	}

	// Non-error findings listed in the summary (drives the suppression hint:
	// "click Resolve thread on this summary" only makes sense when visible).
	summaryHasNonErrors := false
	for _, f := range summaryFindings {
		if !isErrorFinding(f) {
			summaryHasNonErrors = true
			break
		}
	}
	if !summaryHasNonErrors {
		for _, df := range demoted {
			if !isErrorFinding(df.finding) {
				summaryHasNonErrors = true
				break
			}
		}
	}

	if len(findings) > 0 {
		fmt.Fprintf(&b, "#### %s\n\n", i18n.Format(lang, i18n.UIGitLabFindingsHeader))
		for len(findings) > 0 {
			file := findings[0].File
			end := 1
			for end < len(findings) && findings[end].File == file {
				end++
			}
			items := findings[:end]
			findings = findings[end:]
			fmt.Fprintf(&b, "<details>\n<summary><code>%s</code> (%s)</summary>\n\n",
				safeDynamic(file), formatStyleSeverityCounts(items))
			b.WriteString(i18n.Format(lang, i18n.UIGitLabUnifiedTableHeader) + "\n")
			b.WriteString("| ---: | --- | --- |\n")
			for _, f := range items {
				level := severityIcon(f.Severity)
				if f.Fixable {
					level += "🔧"
				}
				fp := strings.ToLower(f.Fingerprint)
				status := summaryFindingStatus(res, fp)
				if status != "" {
					status = " " + status
				}
				desc := safeMDCell(f.MessageFor(lang))
				if reason := reasons[fp]; reason != "" {
					desc += " — " + safeMDCell(i18n.Format(lang, i18n.UIGitLabDemotedReason, reason))
				}
				fmt.Fprintf(&b, "| %d%s | `%s`%s | %s |\n",
					f.Line, status, safeMDCell(f.Rule), level, desc)
			}
			b.WriteString("\n</details>\n\n")
		}
	}

	if fixableCount > 0 {
		target := "main"
		if mr != nil && mr.TargetBranch != "" {
			target = mr.TargetBranch
		}
		fmt.Fprintf(&b, "%s\n> ```bash\n> rs fix --git-base origin/%s\n> ```\n\n",
			i18n.Format(lang, i18n.UIGitLabFixCallout, fixableCount), target)
	}
	if fixableCount > 0 || summaryHasNonErrors {
		fmt.Fprintf(&b, "%s\n\n", i18n.Format(lang, i18n.UIGitLabFixSelectiveHint))
	}

	b.WriteString(SummaryMarker)
	if len(ackFPs) > 0 {
		fmt.Fprintf(&b, "\n%s%s -->", summaryAckMarkerPrefix, strings.Join(ackFPs, ","))
	}
	return b.String()
}

func summaryFindingStatus(res *SyncResult, fp string) string {
	var status string
	if id, ok := res.inlineNoteIDs[fp]; ok {
		status = "📌"
		if id > 0 && res.MRWebURL != "" {
			status = fmt.Sprintf("[📌](%s#note_%d)", summaryLinkEscaper.Replace(res.MRWebURL), id)
		}
	}
	if res.suppressedFPs[fp] {
		status += "✅"
	}
	return status
}

// Keep data on a single line (no GitLab quick actions) and prevent extra
// mentions and hidden markers from file names or diagnostic text.
var summaryTextEscaper = strings.NewReplacer(
	"\r\n", " ", "\n", " ", "\r", " ", "@", "@\u200b", "&", "&amp;", "<", "&lt;", ">", "&gt;",
)
var summaryCellEscaper = strings.NewReplacer(`\`, `\\`, "|", `\|`, "`", "&#96;")
var summaryLinkEscaper = strings.NewReplacer(")", "%29", "(", "%28", "]", "%5D", "[", "%5B", "<", "%3C", ">", "%3E", " ", "%20", "@", "%40")

func safeDynamic(s string) string { return summaryTextEscaper.Replace(s) }
func safeMDCell(s string) string  { return summaryCellEscaper.Replace(safeDynamic(s)) }

func formatStyleSeverityCounts(findings []report.Finding) string {
	counts := make(map[string]int)
	for _, f := range findings {
		counts[severityIcon(f.Severity)]++
	}

	var parts []string
	for _, severity := range []rules.Severity{rules.SeverityError, rules.SeverityWarning, rules.SeverityInfo} {
		icon := severityIcon(string(severity))
		if count := counts[icon]; count > 0 {
			parts = append(parts, fmt.Sprintf("%s %d", icon, count))
		}
	}
	return strings.Join(parts, " ")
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
