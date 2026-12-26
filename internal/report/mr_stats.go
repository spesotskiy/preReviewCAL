package report

import (
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"sort"
	"strings"
)

// MRSnapshot represents one chronological check report within a merge request.
type MRSnapshot struct {
	// Label is an optional commit SHA or revision label. This package does
	// not interpret it; ordering comes from the slice order in MRHistory. It
	// is carried for callers that fall back to Report.HeadSHA when empty.
	Label string
	// Report is the parsed JSON report from `check --format json`. A nil
	// Report snapshot is ignored entirely (not counted, no transition).
	Report *Report
	// Renames optionally maps oldRelPath -> newRelPath for renames that
	// happened between the previous snapshot and this snapshot. Paths are
	// normalized like finding files (ToSlash, leading "./" stripped).
	Renames map[string]string
}

// MRHistory groups chronologically ordered snapshots for one merge request.
type MRHistory struct {
	ID        string       // optional MR identifier (not interpreted)
	Snapshots []MRSnapshot // chronological order: earliest -> latest
}

// RuleMRStats aggregates the lifecycle of tracked findings for one rule.
//
// Lifecycle model (per MR, between consecutive snapshots): a finding is
// identified by its Fingerprint when non-empty, otherwise by a fallback key
// file|line|rule|message. An exact key match in the next snapshot continues
// the same tracked episode. When a key disappears, the episode ends in
// exactly one terminal category, in priority order Renamed, OutOfDiff,
// Shifted, Fixed (see AggregateMRStats). A finding that reappears under a
// new fingerprint after a line shift or file rename therefore ends the old
// episode (Shifted/Renamed) and starts a new episode, counted once in
// TotalIntroduced. Every episode ends in exactly one category, so the
// invariant TotalIntroduced == ResolvedFixed + ResolvedShifted +
// ResolvedRenamed + ResolvedOutOfDiff + Remaining holds exactly, per rule
// and in the summary.
//
// FixRate is ResolvedFixed / (ResolvedFixed + Remaining), or 0 when that
// denominator is 0. Shifted/Renamed/OutOfDiff terminations are excluded
// from the rate on purpose: they are not evidence that a rule was fixed.
// This package only reports statistics; it never disables rules and applies
// no usefulness thresholds.
type RuleMRStats struct {
	Rule              string  `json:"rule"`              // normalized (trimmed, upper-cased) rule ID
	TotalIntroduced   int     `json:"totalIntroduced"`   // distinct tracked episodes observed across histories
	ResolvedFixed     int     `json:"resolvedFixed"`     // disappeared while its file stayed in diff, not shifted/renamed
	ResolvedShifted   int     `json:"resolvedShifted"`   // old fingerprint gone; same file+rule reappeared at another line
	ResolvedRenamed   int     `json:"resolvedRenamed"`   // disappeared under a path listed in the next snapshot's Renames
	ResolvedOutOfDiff int     `json:"resolvedOutOfDiff"` // file no longer present in the next snapshot
	Remaining         int     `json:"remaining"`         // still present in the final snapshot of its MR
	FixRate           float64 `json:"fixRate"`           // ResolvedFixed/(ResolvedFixed+Remaining), else 0
}

// MRStatsSummary totals RuleMRStats across all rules and histories.
type MRStatsSummary struct {
	MRCount           int     `json:"mrCount"`           // histories with at least one non-nil Report snapshot
	SnapshotCount     int     `json:"snapshotCount"`     // non-nil Report snapshots processed
	TotalIntroduced   int     `json:"totalIntroduced"`   // sum over rules
	ResolvedFixed     int     `json:"resolvedFixed"`     // sum over rules
	ResolvedShifted   int     `json:"resolvedShifted"`   // sum over rules
	ResolvedRenamed   int     `json:"resolvedRenamed"`   // sum over rules
	ResolvedOutOfDiff int     `json:"resolvedOutOfDiff"` // sum over rules
	Remaining         int     `json:"remaining"`         // sum over rules
	FixRate           float64 `json:"fixRate"`           // ResolvedFixed/(ResolvedFixed+Remaining), else 0
}

// MRStatsReport is the aggregate output of AggregateMRStats.
type MRStatsReport struct {
	Summary MRStatsSummary `json:"summary"`
	Rules   []RuleMRStats  `json:"rules"` // sorted deterministically by Rule ascending; never nil
}

// trackedEpisode is one finding episode. Rule is fixed at creation so the
// per-rule balance invariant holds even if a later exact fingerprint match
// carries a different Rule value in hand-made reports.
type trackedEpisode struct {
	rule    string
	finding Finding // normalized copy from the latest snapshot containing it
}

// AggregateMRStats aggregates rule-usefulness statistics over MR histories
// built from `check --format json` reports. It is pure analytics: no rule is
// enabled/disabled and no thresholds are applied.
//
// Matching between consecutive snapshots (prev -> next) within one history:
//
//  1. Exact: same fingerprint (or fallback key when fingerprint is empty),
//     matched 1-to-1 as a multiset; the episode continues.
//  2. Renamed: prev file appears in next.Renames. The episode ends as
//     ResolvedRenamed whether or not a same-rule finding with matching
//     snippet/message exists under the new path; such a finding is consumed
//     1-to-1 and starts a new episode under the new path. (If the finding
//     keeps its fingerprint across the rename it exact-matches in step 1
//     and is not counted as renamed.)
//  3. OutOfDiff: prev file is absent from next (neither Report.Files nor
//     any finding file) and was not renamed.
//  4. Shifted: prev file is present and an unmatched next finding in the
//     same file and rule, at a different line, matches on normalized
//     CodeSnippet (both non-empty, tried first for all prev findings) or on
//     normalized Message. Matching is greedy 1-to-1: each next finding is
//     consumed at most once. The matched finding starts a new episode.
//  5. Fixed: none of the above.
//
// Findings in next that no episode continues from (brand-new, shifted, or
// renamed continuations) each start a new tracked episode and increment
// TotalIntroduced once. Episodes alive after the last snapshot count as
// Remaining. Nil reports are skipped; empty input yields an empty report.
func AggregateMRStats(histories []MRHistory) *MRStatsReport {
	acc := newMRStatsAccumulator()
	for _, h := range histories {
		acc.addHistory(h)
	}
	return acc.finish()
}

// AggregateReportSequence is a convenience wrapper aggregating a single MR
// given as a chronological snapshot sequence.
func AggregateReportSequence(snapshots []MRSnapshot) *MRStatsReport {
	return AggregateMRStats([]MRHistory{{Snapshots: snapshots}})
}

type mrStatsAccumulator struct {
	byRule        map[string]*RuleMRStats
	mrCount       int
	snapshotCount int
}

func newMRStatsAccumulator() *mrStatsAccumulator {
	return &mrStatsAccumulator{byRule: make(map[string]*RuleMRStats)}
}

func (a *mrStatsAccumulator) ruleStats(rule string) *RuleMRStats {
	s, ok := a.byRule[rule]
	if !ok {
		s = &RuleMRStats{Rule: rule}
		a.byRule[rule] = s
	}
	return s
}

func (a *mrStatsAccumulator) addHistory(h MRHistory) {
	valid := make([]MRSnapshot, 0, len(h.Snapshots))
	for _, s := range h.Snapshots {
		if s.Report == nil {
			continue
		}
		valid = append(valid, s)
	}
	if len(valid) == 0 {
		return
	}
	a.mrCount++
	a.snapshotCount += len(valid)

	var tracked []*trackedEpisode
	for i, snap := range valid {
		next := normalizedFindings(snap.Report)
		if i == 0 {
			for _, f := range next {
				tracked = append(tracked, a.newEpisode(f))
			}
			continue
		}
		tracked = a.transition(tracked, snap, next)
	}
	for _, ep := range tracked {
		a.ruleStats(ep.rule).Remaining++
	}
}

func (a *mrStatsAccumulator) newEpisode(f Finding) *trackedEpisode {
	a.ruleStats(f.Rule).TotalIntroduced++
	return &trackedEpisode{rule: f.Rule, finding: f}
}

func (a *mrStatsAccumulator) finish() *MRStatsReport {
	out := &MRStatsReport{Rules: []RuleMRStats{}}
	for _, rule := range sortedRuleNames(a.byRule) {
		s := *a.byRule[rule]
		s.FixRate = fixRate(s.ResolvedFixed, s.Remaining)
		out.Rules = append(out.Rules, s)
		out.Summary.TotalIntroduced += s.TotalIntroduced
		out.Summary.ResolvedFixed += s.ResolvedFixed
		out.Summary.ResolvedShifted += s.ResolvedShifted
		out.Summary.ResolvedRenamed += s.ResolvedRenamed
		out.Summary.ResolvedOutOfDiff += s.ResolvedOutOfDiff
		out.Summary.Remaining += s.Remaining
	}
	out.Summary.MRCount = a.mrCount
	out.Summary.SnapshotCount = a.snapshotCount
	out.Summary.FixRate = fixRate(out.Summary.ResolvedFixed, out.Summary.Remaining)
	return out
}

func fixRate(fixed, remaining int) float64 {
	denom := fixed + remaining
	if denom <= 0 {
		return 0
	}
	return float64(fixed) / float64(denom)
}

func sortedRuleNames(m map[string]*RuleMRStats) []string {
	names := make([]string, 0, len(m))
	for name := range m {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// transition classifies every disappeared episode of prev and builds the
// tracked episodes for next.
func (a *mrStatsAccumulator) transition(prev []*trackedEpisode, nextSnap MRSnapshot, next []Finding) []*trackedEpisode {
	consumed := make([]bool, len(next)) // exact-matched or consumed by rename/shift matching

	// Step 1: exact key matches, 1-to-1.
	keyQueues := make(map[string][]int, len(next))
	for i, f := range next {
		k := findingKey(f)
		keyQueues[k] = append(keyQueues[k], i)
	}
	continuationOf := make(map[int]int, len(prev)) // next index -> prev index
	prevMatched := make([]bool, len(prev))
	for pi, ep := range prev {
		q := keyQueues[findingKey(ep.finding)]
		if len(q) == 0 {
			continue
		}
		ni := q[0]
		keyQueues[findingKey(ep.finding)] = q[1:]
		continuationOf[ni] = pi
		prevMatched[pi] = true
		consumed[ni] = true
	}

	disappeared := make([]int, 0, len(prev))
	for pi := range prev {
		if !prevMatched[pi] {
			disappeared = append(disappeared, pi)
		}
	}
	sortDisappeared(prev, disappeared)
	candidates := sortedCandidates(next, consumed)

	renames := normalizedRenames(nextSnap.Renames)
	present := presentFiles(nextSnap.Report, next)

	classify := func(pi int, kind string) {
		s := a.ruleStats(prev[pi].rule)
		switch kind {
		case "renamed":
			s.ResolvedRenamed++
		case "out":
			s.ResolvedOutOfDiff++
		case "shifted":
			s.ResolvedShifted++
		default:
			s.ResolvedFixed++
		}
	}
	done := make([]bool, len(prev))

	// Step 2 (Renamed): snippet-matching pass, then message-matching pass,
	// then any remaining episode whose file was renamed (finding gone in
	// the renamed file, or snippet/message changed beyond matching).
	for _, bySnippet := range []bool{true, false} {
		for _, pi := range disappeared {
			if done[pi] {
				continue
			}
			of := prev[pi].finding
			newPath, renamed := renames[of.File]
			if !renamed {
				continue
			}
			if ni, ok := findCandidate(next, candidates, consumed, func(c Finding) bool {
				return c.File == newPath && c.Rule == of.Rule && snippetOrMessageMatch(of, c, bySnippet)
			}); ok {
				consumed[ni] = true
				classify(pi, "renamed")
				done[pi] = true
			}
		}
	}
	for _, pi := range disappeared {
		if done[pi] {
			continue
		}
		if _, renamed := renames[prev[pi].finding.File]; renamed {
			classify(pi, "renamed")
			done[pi] = true
		}
	}

	// Step 3 (OutOfDiff).
	for _, pi := range disappeared {
		if done[pi] {
			continue
		}
		if !present[prev[pi].finding.File] {
			classify(pi, "out")
			done[pi] = true
		}
	}

	// Step 4 (Shifted): snippet pass for all remaining episodes first, then
	// message pass, so a same-message episode that was truly fixed cannot
	// steal the shifted candidate from the episode whose snippet matches.
	for _, bySnippet := range []bool{true, false} {
		for _, pi := range disappeared {
			if done[pi] {
				continue
			}
			of := prev[pi].finding
			if ni, ok := findCandidate(next, candidates, consumed, func(c Finding) bool {
				return c.File == of.File && c.Rule == of.Rule && c.Line != of.Line &&
					snippetOrMessageMatch(of, c, bySnippet)
			}); ok {
				consumed[ni] = true
				classify(pi, "shifted")
				done[pi] = true
			}
		}
	}

	// Step 5 (Fixed): file still in diff, no rename/shift match.
	for _, pi := range disappeared {
		if !done[pi] {
			classify(pi, "fixed")
			done[pi] = true
		}
	}

	// Build next episodes in next-snapshot order. Exact continuations keep
	// their episode (rule fixed at creation); every other finding — brand
	// new, shifted, or renamed continuation — starts a new episode.
	tracked := make([]*trackedEpisode, 0, len(next))
	for ni, f := range next {
		if pi, ok := continuationOf[ni]; ok {
			ep := prev[pi]
			ep.finding = f
			tracked = append(tracked, ep)
			continue
		}
		tracked = append(tracked, a.newEpisode(f))
	}
	return tracked
}

func findCandidate(next []Finding, candidates []int, consumed []bool, match func(Finding) bool) (int, bool) {
	for _, ni := range candidates {
		if !consumed[ni] && match(next[ni]) {
			return ni, true
		}
	}
	return 0, false
}

func sortDisappeared(prev []*trackedEpisode, idxs []int) {
	sort.SliceStable(idxs, func(i, j int) bool {
		x, y := prev[idxs[i]].finding, prev[idxs[j]].finding
		if x.File != y.File {
			return x.File < y.File
		}
		if x.Line != y.Line {
			return x.Line < y.Line
		}
		if x.Rule != y.Rule {
			return x.Rule < y.Rule
		}
		if x.CodeSnippet != y.CodeSnippet {
			return x.CodeSnippet < y.CodeSnippet
		}
		if x.Message != y.Message {
			return x.Message < y.Message
		}
		return x.Fingerprint < y.Fingerprint
	})
}

func sortedCandidates(next []Finding, consumed []bool) []int {
	idxs := make([]int, 0, len(next))
	for i := range next {
		if !consumed[i] {
			idxs = append(idxs, i)
		}
	}
	sort.SliceStable(idxs, func(i, j int) bool {
		x, y := next[idxs[i]], next[idxs[j]]
		if x.File != y.File {
			return x.File < y.File
		}
		if x.Line != y.Line {
			return x.Line < y.Line
		}
		if x.Rule != y.Rule {
			return x.Rule < y.Rule
		}
		if x.CodeSnippet != y.CodeSnippet {
			return x.CodeSnippet < y.CodeSnippet
		}
		if x.Message != y.Message {
			return x.Message < y.Message
		}
		return x.Fingerprint < y.Fingerprint
	})
	return idxs
}

func normalizedFindings(r *Report) []Finding {
	if r == nil {
		return nil
	}
	out := make([]Finding, 0, len(r.Findings))
	for _, f := range r.Findings {
		f.File = normalizePath(f.File)
		f.Rule = normalizeRule(f.Rule)
		out = append(out, f)
	}
	return out
}

func presentFiles(r *Report, findings []Finding) map[string]bool {
	present := make(map[string]bool)
	if r != nil {
		for _, fs := range r.Files {
			if p := normalizePath(fs.File); p != "" {
				present[p] = true
			}
		}
	}
	for _, f := range findings {
		if f.File != "" {
			present[f.File] = true
		}
	}
	return present
}

func normalizedRenames(m map[string]string) map[string]string {
	if len(m) == 0 {
		return nil
	}
	out := make(map[string]string, len(m))
	for oldPath, newPath := range m {
		o, n := normalizePath(oldPath), normalizePath(newPath)
		if o != "" && n != "" {
			out[o] = n
		}
	}
	return out
}

func normalizePath(p string) string {
	p = filepath.ToSlash(strings.TrimSpace(p))
	for strings.HasPrefix(p, "./") {
		p = strings.TrimPrefix(p, "./")
	}
	return p
}

func normalizeRule(r string) string {
	return strings.ToUpper(strings.TrimSpace(r))
}

func normalizeText(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// findingKey returns the deterministic identity key of a (normalized)
// finding: the fingerprint when present, otherwise file|line|rule|message.
func findingKey(f Finding) string {
	if fp := strings.ToLower(strings.TrimSpace(f.Fingerprint)); fp != "" {
		return "fp\x00" + fp
	}
	return strings.Join([]string{
		"fb", f.File, fmt.Sprint(f.Line), f.Rule, normalizeText(f.Message),
	}, "\x00")
}

func snippetOrMessageMatch(a, b Finding, bySnippet bool) bool {
	if bySnippet {
		sa, sb := normalizeText(a.CodeSnippet), normalizeText(b.CodeSnippet)
		return sa != "" && sa == sb
	}
	ma, mb := normalizeText(a.Message), normalizeText(b.Message)
	return ma != "" && ma == mb
}

// FormatMRStatsMarkdown renders a stable Markdown table of per-rule stats
// followed by a Total row. A nil stats value renders as an empty report.
func FormatMRStatsMarkdown(stats *MRStatsReport) string {
	if stats == nil {
		stats = &MRStatsReport{}
	}
	var b strings.Builder
	b.WriteString("| Rule | Total | Fixed | Shifted | Renamed | OutOfDiff | Remaining | FixRate |\n")
	b.WriteString("| --- | --- | --- | --- | --- | --- | --- | --- |\n")
	for _, r := range stats.Rules {
		fmt.Fprintf(&b, "| %s | %d | %d | %d | %d | %d | %d | %.1f%% |\n",
			markdownCell(r.Rule), r.TotalIntroduced, r.ResolvedFixed, r.ResolvedShifted,
			r.ResolvedRenamed, r.ResolvedOutOfDiff, r.Remaining, r.FixRate*100)
	}
	s := stats.Summary
	fmt.Fprintf(&b, "| **Total** | %d | %d | %d | %d | %d | %d | %.1f%% |\n",
		s.TotalIntroduced, s.ResolvedFixed, s.ResolvedShifted, s.ResolvedRenamed,
		s.ResolvedOutOfDiff, s.Remaining, s.FixRate*100)
	return b.String()
}

func markdownCell(s string) string {
	s = strings.ReplaceAll(s, "|", `\|`)
	s = strings.ReplaceAll(s, "\n", " ")
	return s
}

// WriteMRStatsJSON writes stats as indented JSON. A nil stats value is
// written as an empty report; a nil writer returns an error.
func WriteMRStatsJSON(w io.Writer, stats *MRStatsReport) error {
	if w == nil {
		return fmt.Errorf("write MR stats JSON: nil writer")
	}
	if stats == nil {
		stats = &MRStatsReport{Rules: []RuleMRStats{}}
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(stats)
}
