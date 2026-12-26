package cli

import (
	"fmt"
	"io"
	"sort"
	"text/tabwriter"
	"time"

	"prereviewcal/internal/i18n"
	"prereviewcal/internal/rules"
)

// profileSummary sums per-file rules.PipelineProfile values for one run. It is
// only filled on the goroutine that joined the worker pool, after
// processParallel returns, so it needs no locking.
type profileSummary struct {
	files        int
	total        time.Duration
	initialParse time.Duration
	reparses     int
	passes       map[string]*rules.PassProfile
}

func newProfileSummary() *profileSummary {
	return &profileSummary{passes: make(map[string]*rules.PassProfile)}
}

// add folds one file's profile into the summary; a nil profile is ignored.
func (s *profileSummary) add(p *rules.PipelineProfile) {
	if p == nil {
		return
	}
	s.files++
	s.total += p.Total
	s.initialParse += p.InitialParse
	s.reparses += p.Reparses
	for _, pass := range p.Passes {
		sum, ok := s.passes[pass.Name]
		if !ok {
			sum = &rules.PassProfile{Name: pass.Name, RuleIDs: pass.RuleIDs}
			s.passes[pass.Name] = sum
		}
		sum.Duration += pass.Duration
		sum.Calls += pass.Calls
		sum.Reparses += pass.Reparses
		sum.Diagnostics += pass.Diagnostics
		sum.Edits += pass.Edits
		sum.CacheHits += pass.CacheHits
		sum.CacheMisses += pass.CacheMisses
	}
}

// collectProfile builds the summary of every processed file of a Git analysis.
func (a *gitAnalysis) collectProfile() *profileSummary {
	summary := newProfileSummary()
	for _, o := range a.outcomes {
		if o.res != nil {
			summary.add(o.res.Profile)
		}
	}
	return summary
}

// rows returns the executed passes, slowest first. Ties are broken by pass name
// so the table is stable.
func (s *profileSummary) rows() []rules.PassProfile {
	rows := make([]rules.PassProfile, 0, len(s.passes))
	for _, p := range s.passes {
		if p.Calls > 0 {
			rows = append(rows, *p)
		}
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Duration != rows[j].Duration {
			return rows[i].Duration > rows[j].Duration
		}
		return rows[i].Name < rows[j].Name
	})
	return rows
}

// write renders the summary as a localized table. It always goes to the
// stderr writer supplied by the caller, never to stdout, so structured and diff
// output stay machine-readable.
func (s *profileSummary) write(w io.Writer, lang string) {
	fmt.Fprintln(w, i18n.Format(lang, i18n.UICLIProfileHeader, s.files,
		s.total.Round(time.Microsecond), s.initialParse.Round(time.Microsecond), s.reparses))
	rows := s.rows()
	if len(rows) == 0 {
		fmt.Fprintln(w, i18n.Format(lang, i18n.UICLIProfileNoPasses))
		return
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, i18n.Format(lang, i18n.UICLIProfileColumns))
	for _, p := range rows {
		fmt.Fprintf(tw, "%s\t%s\t%d\t%d\t%d\t%d\t%d\t%d\n", p.Name,
			p.Duration.Round(time.Microsecond), p.Calls, p.Reparses, p.Diagnostics,
			p.Edits, p.CacheHits, p.CacheMisses)
	}
	tw.Flush()
}
