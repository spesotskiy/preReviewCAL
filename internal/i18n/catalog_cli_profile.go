package i18n

const (
	UICLIProfileHeader             = "ui.cli.profile.header"
	UICLIProfileColumns            = "ui.cli.profile.columns"
	UICLIProfileNoPasses           = "ui.cli.profile.no-passes"
	UICLIRuleStatsNoInput          = "ui.cli.rule-stats.no-input"
	UICLIRuleStatsMRWithPositional = "ui.cli.rule-stats.mr-with-positional"
	UICLIRuleStatsEmptyMR          = "ui.cli.rule-stats.empty-mr"
	UICLIRuleStatsNoJSON           = "ui.cli.rule-stats.no-json"
	UICLIRuleStatsRead             = "ui.cli.rule-stats.read"
	UICLIRuleStatsParse            = "ui.cli.rule-stats.parse"
	UICLIRuleStatsFormat           = "ui.cli.rule-stats.format"
	UICLIRuleStatsWrite            = "ui.cli.rule-stats.write"
)

func init() {
	registerCatalog(map[string]Entry{
		UICLIProfileHeader: {
			ENU: "profile: files=%d total=%s initial-parse=%s reparses=%d",
			RUS: "профиль: файлов=%d, всего=%s, первичный разбор=%s, повторных разборов=%d",
		},
		UICLIProfileColumns: {
			ENU: "pass\tduration\tcalls\treparses\tdiags\tedits\tcache-hits\tcache-misses",
			RUS: "проход\tвремя\tвызовы\tповт. разборы\tдиагн.\tправки\tкэш: попадания\tкэш: промахи",
		},
		UICLIProfileNoPasses: {
			ENU: "profile: no passes executed",
			RUS: "профиль: проходы не выполнялись",
		},
		UICLIRuleStatsNoInput: {
			ENU: "rule-stats: no reports given: pass JSON files or directories, or --mr <paths>",
			RUS: "rule-stats: не указаны отчёты: передайте JSON-файлы или директории либо --mr <пути>",
		},
		UICLIRuleStatsMRWithPositional: {
			ENU: "rule-stats: positional paths cannot be combined with --mr",
			RUS: "rule-stats: позиционные пути нельзя комбинировать с --mr",
		},
		UICLIRuleStatsEmptyMR: {
			ENU: "rule-stats: --mr #%d lists no report files",
			RUS: "rule-stats: в --mr #%d нет ни одного файла отчёта",
		},
		UICLIRuleStatsNoJSON: {
			ENU: "rule-stats: no *.json reports in %s",
			RUS: "rule-stats: в %s нет файлов *.json",
		},
		UICLIRuleStatsRead: {
			ENU: "rule-stats: cannot read %s: %v",
			RUS: "rule-stats: не удалось прочитать %s: %v",
		},
		UICLIRuleStatsParse: {
			ENU: "rule-stats: invalid report %s: %v",
			RUS: "rule-stats: некорректный отчёт %s: %v",
		},
		UICLIRuleStatsFormat: {
			ENU: "rule-stats: unknown --format %q (expected md or json)",
			RUS: "rule-stats: неизвестный --format %q (ожидается md или json)",
		},
		UICLIRuleStatsWrite: {
			ENU: "rule-stats: cannot write statistics: %v",
			RUS: "rule-stats: не удалось записать статистику: %v",
		},
	})
}
