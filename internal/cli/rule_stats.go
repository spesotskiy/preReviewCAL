package cli

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"prereviewcal/internal/config"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/report"
)

const (
	ruleStatsFormatMarkdown = "md"
	ruleStatsFormatJSON     = "json"
)

// repeatedFlag collects every occurrence of a repeatable string flag, in order.
type repeatedFlag []string

func (r *repeatedFlag) String() string { return strings.Join(*r, " ") }

func (r *repeatedFlag) Set(v string) error {
	*r = append(*r, v)
	return nil
}

// runRuleStatsCommand aggregates MR rule-usefulness statistics from JSON reports
// produced by `check --format json`. Exit codes: 0 on success, 2 on invalid
// input or usage.
func runRuleStatsCommand(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("rule-stats", flag.ContinueOnError)
	flags.SetOutput(stderr)
	formatFlag := flags.String("format", ruleStatsFormatMarkdown, "output format: md (default) or json")
	outputPath := flags.String("output", "", "write statistics to file instead of stdout")
	langFlag := flags.String("language", "", "language for error messages: rus (default) or enu")
	var mrSpecs repeatedFlag
	flags.Var(&mrSpecs, "mr", "comma-separated report paths of one MR in chronological order; repeat for several MRs")
	flags.Usage = func() {
		fmt.Fprintln(stderr, "Usage: prereviewcal rule-stats [--format md|json] [--output <path>] [--language rus|enu] (--mr <a.json,b.json> ... | <report-or-dir> ...)")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}

	lang := config.DefaultLanguage
	if *langFlag != "" {
		norm, ok := config.NormalizeLanguage(*langFlag)
		if !ok {
			fmt.Fprintf(stderr, "error: --language must be %q or %q, got %q\n", config.LanguageRUS, config.LanguageENU, *langFlag)
			return 2
		}
		lang = norm
	}

	format := strings.ToLower(strings.TrimSpace(*formatFlag))
	switch format {
	case "", ruleStatsFormatMarkdown:
		format = ruleStatsFormatMarkdown
	case ruleStatsFormatJSON:
	default:
		fmt.Fprintf(stderr, "error: %s\n", i18n.Format(lang, i18n.UICLIRuleStatsFormat, *formatFlag))
		return 2
	}

	histories, err := loadRuleStatsHistories(lang, mrSpecs, flags.Args())
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 2
	}

	stats := report.AggregateMRStats(histories)
	var buf bytes.Buffer
	if format == ruleStatsFormatJSON {
		err = report.WriteMRStatsJSON(&buf, stats)
	} else {
		_, err = buf.WriteString(report.FormatMRStatsMarkdown(stats))
	}
	if err != nil {
		fmt.Fprintf(stderr, "error: %s\n", i18n.Format(lang, i18n.UICLIRuleStatsWrite, err))
		return 2
	}

	if *outputPath != "" {
		if err := os.WriteFile(*outputPath, buf.Bytes(), 0o644); err != nil {
			fmt.Fprintf(stderr, "error: %s\n", i18n.Format(lang, i18n.UICLIRuleStatsWrite, err))
			return 2
		}
		return 0
	}
	if _, err := stdout.Write(buf.Bytes()); err != nil {
		fmt.Fprintf(stderr, "error: %s\n", i18n.Format(lang, i18n.UICLIRuleStatsWrite, err))
		return 2
	}
	return 0
}

// loadRuleStatsHistories turns --mr specs (one MR per flag) or, without --mr,
// the positional paths (one MR, in the order given) into MR histories.
func loadRuleStatsHistories(lang string, mrSpecs, inputs []string) ([]report.MRHistory, error) {
	if len(mrSpecs) == 0 {
		if len(inputs) == 0 {
			return nil, ruleStatsError(lang, i18n.UICLIRuleStatsNoInput)
		}
		snapshots, err := loadRuleStatsSnapshots(lang, inputs)
		if err != nil {
			return nil, err
		}
		return []report.MRHistory{{Snapshots: snapshots}}, nil
	}
	if len(inputs) > 0 {
		return nil, ruleStatsError(lang, i18n.UICLIRuleStatsMRWithPositional)
	}
	histories := make([]report.MRHistory, 0, len(mrSpecs))
	for i, spec := range mrSpecs {
		snapshots, err := loadRuleStatsSnapshots(lang, splitRuleStatsList(spec))
		if err != nil {
			return nil, err
		}
		if len(snapshots) == 0 {
			return nil, ruleStatsError(lang, i18n.UICLIRuleStatsEmptyMR, i+1)
		}
		histories = append(histories, report.MRHistory{Snapshots: snapshots})
	}
	return histories, nil
}

func splitRuleStatsList(spec string) []string {
	var out []string
	for _, part := range strings.Split(spec, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

// loadRuleStatsSnapshots reads every report named by entries in order. A
// directory entry contributes its *.json files sorted by name.
func loadRuleStatsSnapshots(lang string, entries []string) ([]report.MRSnapshot, error) {
	paths, err := expandRuleStatsPaths(lang, entries)
	if err != nil {
		return nil, err
	}
	snapshots := make([]report.MRSnapshot, 0, len(paths))
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, ruleStatsError(lang, i18n.UICLIRuleStatsRead, path, err)
		}
		rep, err := report.ParseJSON(data)
		if err != nil {
			return nil, ruleStatsError(lang, i18n.UICLIRuleStatsParse, path, err)
		}
		snapshots = append(snapshots, report.MRSnapshot{Report: rep})
	}
	return snapshots, nil
}

func expandRuleStatsPaths(lang string, entries []string) ([]string, error) {
	var paths []string
	for _, entry := range entries {
		info, err := os.Stat(entry)
		if err != nil {
			return nil, ruleStatsError(lang, i18n.UICLIRuleStatsRead, entry, err)
		}
		if !info.IsDir() {
			paths = append(paths, entry)
			continue
		}
		dirEntries, err := os.ReadDir(entry)
		if err != nil {
			return nil, ruleStatsError(lang, i18n.UICLIRuleStatsRead, entry, err)
		}
		// os.ReadDir returns entries sorted by file name.
		var found int
		for _, de := range dirEntries {
			if de.IsDir() || !strings.EqualFold(filepath.Ext(de.Name()), ".json") {
				continue
			}
			paths = append(paths, filepath.Join(entry, de.Name()))
			found++
		}
		if found == 0 {
			return nil, ruleStatsError(lang, i18n.UICLIRuleStatsNoJSON, entry)
		}
	}
	return paths, nil
}

func ruleStatsError(lang, key string, args ...any) error {
	return errors.New(i18n.Format(lang, key, args...))
}
