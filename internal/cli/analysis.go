package cli

import (
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"prereviewcal/internal/config"
	"prereviewcal/internal/gitdiff"
	"prereviewcal/internal/report"
	"prereviewcal/internal/rules"
	"prereviewcal/internal/uniqueness"
)

type gitAnalysis struct {
	opts     gitdiff.Options
	snapshot gitdiff.Snapshot
	targets  []gitdiff.TargetFile
	plan     *uniqueness.Plan
	outcomes []gitOutcome
}

type gitOutcome struct {
	renum *uniqueness.Action
	res   *rules.Result
	err   error
}

func analyzeGit(cfg *config.Config, p gitRunParams, apply, keepOutput bool) (*gitAnalysis, error) {
	opts := resolveGitDiffOptions(p)
	opts.Naming = cfg.FileNaming
	targets, root, snapshot, err := gitdiff.CollectTargets(opts, p.targets, apply)
	if err != nil {
		return nil, fmt.Errorf("git diff error: %w", err)
	}
	reader := gitdiff.NewBlobReader(root)
	defer reader.Close()
	analysis := &gitAnalysis{opts: opts, snapshot: snapshot, targets: targets}
	if len(targets) == 0 {
		return analysis, nil
	}
	stagedFix := apply && opts.Mode == gitdiff.ModeStaged
	if stagedFix {
		if err := gitdiff.ValidateStagedWorktree(root, targets); err != nil {
			return nil, fmt.Errorf("staged fix preflight failed: %w", err)
		}
	}
	ws, err := prepareGitWorkspace(cfg, root, p.symbolsDir, opts.Mode, snapshot, targets, reader)
	if err != nil {
		return nil, fmt.Errorf("error preparing schema snapshot: %w", err)
	}
	if cfg.IsRuleEnabled(config.RuleNumericIDUniqueness) {
		analysis.plan, err = buildUniquenessPlan(cfg, root, p.priorityRef, snapshot, opts.Mode, targets)
		if err != nil {
			return nil, fmt.Errorf("error building CAL040 uniqueness baseline: %w", err)
		}
	}
	analysis.outcomes = make([]gitOutcome, len(targets))
	processParallel(len(targets), func(i int) {
		tf := targets[i]
		renum := analysis.plan.ActionFor(tf.RelPath)
		res, err := rules.ProcessDiffWithOptions(tf.Base, tf.Current, cfg, ws, rules.ProcessOptions{FilePath: tf.RelPath, Renumber: renum, CollectProfile: p.profile})
		if err == nil && (!keepOutput || !res.Changed) {
			res.Output = nil
		}
		analysis.outcomes[i] = gitOutcome{renum: renum, res: res, err: err}
	})
	if stagedFix {
		if err := gitdiff.ValidateStagedWorktree(root, targets); err != nil {
			return nil, fmt.Errorf("staged fix preflight failed: %w", err)
		}
	}
	return analysis, nil
}

func (a *gitAnalysis) conflicts() []uniqueness.Conflict {
	if a.plan == nil {
		return nil
	}
	return a.plan.Conflicts
}

func (a *gitAnalysis) buildReport(cfg *config.Config, stderr io.Writer) (rep *report.Report, hasIssues, failed bool) {
	rb := report.NewBuilder(cfg, a.opts.BaseRef, a.opts.HeadRef)
	if a.snapshot.HeadSHA != "" {
		rb.SetSnapshot(a.snapshot.BaseSHA, a.snapshot.HeadSHA)
	}
	if conflicts := a.conflicts(); len(conflicts) > 0 {
		hasIssues = true
		byPath := make(map[string][]byte, len(a.targets))
		for _, tf := range a.targets {
			byPath[strings.ToLower(filepath.ToSlash(tf.RelPath))] = tf.Current
		}
		for _, conflict := range conflicts {
			rb.AddConflict(conflict, byPath[strings.ToLower(filepath.ToSlash(conflict.RelPath))])
		}
	}
	for i, o := range a.outcomes {
		tf := a.targets[i]
		if o.err != nil {
			fmt.Fprintf(stderr, "%s: parse error: %v\n", tf.RelPath, o.err)
			failed = true
			continue
		}
		hasIssues = hasIssues || checkHasIssues(o.res)
		rb.AddFile(tf.RelPath, tf.Current, o.res, o.renum)
	}
	return rb.Build(), hasIssues, failed
}

func checkHasIssues(res *rules.Result) bool {
	if res.Changed {
		return true
	}
	for _, d := range res.Diagnostics {
		if !d.Fixed {
			return true
		}
	}
	return false
}

func writeFileDiagnostics(w io.Writer, path, lang string, res *rules.Result, check, apply, verbose bool) {
	for _, d := range res.Diagnostics {
		if d.Fixed && !check && !verbose && d.Severity != rules.SeverityWarning && d.Rule != config.RuleNumericIDUniqueness {
			continue
		}
		if apply {
			fmt.Fprintf(w, "%s: %s\n", path, d.Format(lang))
		} else {
			fmt.Fprintf(w, "%s: %s\n", path, d.FormatProblem(lang))
		}
	}
}
