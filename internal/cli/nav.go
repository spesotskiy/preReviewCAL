package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"prereviewcal/internal/config"
	"prereviewcal/internal/finsql"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/navsync"
)

// navService is the stateless NAV Sync surface used by the nav CLI.
type navService interface {
	Status(ctx context.Context, base navsync.Base) (navsync.Status, error)
	List(ctx context.Context, req navsync.ListRequest) (navsync.ListResult, error)
	DiffObject(ctx context.Context, key finsql.ObjectKey, base navsync.Base) (navsync.Diff, error)
	Run(ctx context.Context, req navsync.RunRequest) (navsync.RunResult, error)
}

// newNavService builds the real service; tests replace it with a fake.
var newNavService = func(opts navsync.Options) (navService, error) { return navsync.New(opts) }

type navKeyList []string

func (k *navKeyList) String() string { return strings.Join(*k, ",") }
func (k *navKeyList) Set(v string) error {
	*k = append(*k, v)
	return nil
}

type navFlags struct {
	workspace, configPath, baseRef, mode, side, modified string
	autoBase, jsonOut, all, dryRun, noCompile, byID      bool
	keys                                                 navKeyList
	parsedKeys                                           []finsql.ObjectKey
	modifiedPtr                                          *bool
}

func printNavUsage(w io.Writer) {
	fmt.Fprint(w, `Usage:
  prereviewcal nav status [flags]
  prereviewcal nav list [flags]
  prereviewcal nav diff [flags]
  prereviewcal nav import [flags]
  prereviewcal nav restore [flags]
  prereviewcal nav export [flags]
  prereviewcal nav compile [flags]

Common flags:
  --workspace <dir>   Workspace directory (default: current directory)
  --config <path>     Path to .prereviewcal.json (default: auto-discover from workspace)
  --base <ref>        Explicit base ref override
  --auto-base         Ignore configured navSync.baseRef
  --json              Machine-readable JSON output

list: --mode <importBranch|restoreBase|exportModified|exportById|compileExisting> (default importBranch), --key <Type:ID> (repeatable)
diff: --key <Type:ID> (required), --side <db|base|both> (default db)
import/restore: --all, --key <Type:ID>, --dry-run, --modified <true|false>, --no-compile
export: --all, --key <Type:ID>, --by-id, --dry-run
compile: --all, --key <Type:ID>, --dry-run
`)
}

func navExitForCode(code string) int {
	switch code {
	case i18n.NavSyncCodeInvalidRequest, i18n.NavSyncCodeInvalidConfig, i18n.NavSyncCodeInvalidGit:
		return 2
	default:
		return 1
	}
}

func navHasJSONFlag(args []string) bool {
	for _, a := range args {
		if a == "--json" {
			return true
		}
		if strings.HasPrefix(a, "--json=") {
			if v, err := strconv.ParseBool(strings.TrimPrefix(a, "--json=")); err == nil && v {
				return true
			}
		}
	}
	return false
}

type navErrorJSON struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func writeNavJSON(w io.Writer, v any) {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func writeNavError(stdout, stderr io.Writer, jsonMode bool, code, message string, exit int) int {
	if jsonMode {
		var p navErrorJSON
		p.Error.Code, p.Error.Message = code, message
		writeNavJSON(stdout, p)
		return exit
	}
	fmt.Fprintf(stderr, "error: %s: %s\n", code, message)
	return exit
}

func writeNavServiceError(stdout, stderr io.Writer, jsonMode bool, err error) int {
	var coded *navsync.Error
	if errors.As(err, &coded) {
		return writeNavError(stdout, stderr, jsonMode, coded.Code, coded.Message, navExitForCode(coded.Code))
	}
	return writeNavError(stdout, stderr, jsonMode, i18n.NavSyncCodeUnknown, err.Error(), 1)
}

func parseNavKey(raw string) (finsql.ObjectKey, bool) {
	typ, idStr, ok := strings.Cut(strings.TrimSpace(raw), ":")
	id, err := strconv.Atoi(strings.TrimSpace(idStr))
	if !ok || strings.TrimSpace(typ) == "" || err != nil || id <= 0 {
		return finsql.ObjectKey{}, false
	}
	key, ok := navsync.CanonicalKey(finsql.ObjectKey{Type: strings.TrimSpace(typ), ID: id})
	return key, ok
}

func printNavStatusText(w io.Writer, st navsync.Status) {
	for _, kv := range [][2]string{
		{"Workspace", st.Workspace}, {"Server", st.Server}, {"Database", st.Database},
		{"Branch", st.Branch}, {"BaseRef", st.BaseRef}, {"BaseTipSHA", st.BaseTipSHA}, {"HeadSHA", st.HeadSHA},
	} {
		if kv[1] != "" {
			fmt.Fprintf(w, "%s: %s\n", kv[0], kv[1])
		}
	}
}

func printNavListText(w io.Writer, res navsync.ListResult) {
	fmt.Fprintf(w, "Mode: %s\nBranch: %s BaseRef: %s Server: %s Database: %s\nType\tID\tName\tAction\tWarning\tPath\n",
		res.Mode, res.Status.Branch, res.Status.BaseRef, res.Status.Server, res.Status.Database)
	for _, it := range res.Items {
		fmt.Fprintf(w, "%s\t%d\t%s\t%s\t%s\t%s\n", it.Key.Type, it.Key.ID, it.Name, it.Action, it.Warning, it.Path)
	}
}

func printNavRunText(w io.Writer, res navsync.RunResult) {
	fmt.Fprintf(w, "Status: %s Mode: %s Branch: %s Succeeded: %d Failed: %d\n", res.Status, res.Mode, res.Branch, res.Succeeded, res.Failed)
	for _, step := range res.Steps {
		if step.OK {
			fmt.Fprintf(w, "OK %s %d %s %s\n", step.Key.Type, step.Key.ID, step.Action, step.Path)
		} else {
			fmt.Fprintf(w, "FAILED %s %d %s %s: %s %s\n", step.Key.Type, step.Key.ID, step.Action, step.Code, step.Message, step.Path)
		}
		for _, d := range step.Diagnostics {
			if d.Line > 0 {
				fmt.Fprintf(w, "  %s:%d: %s: %s\n", step.Path, d.Line, d.Severity, d.Message)
			} else if d.Message != "" {
				fmt.Fprintf(w, "  %s: %s\n", d.Severity, d.Message)
			}
		}
	}
}

func printNavDiffText(w io.Writer, d navsync.Diff, side string) {
	fmt.Fprintf(w, "%s %d %s\n", d.Key.Type, d.Key.ID, d.Path)
	section := func(label, text string) {
		fmt.Fprintf(w, "--- %s\n", label)
		if strings.TrimSpace(text) == "" {
			fmt.Fprintln(w, "(empty)")
		} else {
			fmt.Fprint(w, text)
			if !strings.HasSuffix(text, "\n") {
				fmt.Fprintln(w)
			}
		}
	}
	if side == "db" || side == "both" {
		section("file", d.File)
		fmt.Fprintln(w, "+++ db")
		section("db", d.DB)
	}
	if side == "base" || side == "both" {
		if side != "both" {
			section("file", d.File)
		}
		fmt.Fprintln(w, "+++ base")
		section("base", d.Base)
	}
}

func loadNavConfig(workspace, explicit string) (*config.Config, error) {
	path := explicit
	if path == "" {
		path = discoverConfigFile(workspace)
	}
	if path == "" {
		return config.Default(), nil
	}
	return config.LoadWithLocal(path)
}

func runNavCommand(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printNavUsage(stderr)
		return 2
	}
	sub := args[0]
	switch sub {
	case "-h", "--help", "help":
		printNavUsage(stdout)
		return 0
	case "status", "list", "diff", "import", "restore", "export", "compile":
	default:
		fmt.Fprintf(stderr, "unknown nav command: %q\n\n", sub)
		printNavUsage(stderr)
		return 2
	}
	subArgs := args[1:]
	for _, a := range subArgs {
		if a == "-h" || a == "--help" {
			printNavUsage(stdout)
			return 0
		}
	}

	var f navFlags
	fs := flag.NewFlagSet("nav "+sub, flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&f.workspace, "workspace", "", "workspace directory")
	fs.StringVar(&f.configPath, "config", "", "path to .prereviewcal.json")
	fs.StringVar(&f.baseRef, "base", "", "explicit base ref override")
	fs.BoolVar(&f.autoBase, "auto-base", false, "ignore configured navSync.baseRef")
	fs.BoolVar(&f.jsonOut, "json", false, "machine-readable JSON output")
	fs.StringVar(&f.mode, "mode", navsync.ModeImport, "list mode")
	fs.StringVar(&f.side, "side", "db", "diff side: db, base, or both")
	fs.StringVar(&f.modified, "modified", "", "modified flag override: true or false")
	fs.Var(&f.keys, "key", "object key <Type:ID> (repeatable)")
	fs.BoolVar(&f.all, "all", false, "apply to all candidate objects")
	fs.BoolVar(&f.dryRun, "dry-run", false, "list candidates without executing")
	fs.BoolVar(&f.noCompile, "no-compile", false, "do not compile after import/restore")
	fs.BoolVar(&f.byID, "by-id", false, "export objects by ID")
	if err := fs.Parse(subArgs); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			printNavUsage(stdout)
			return 0
		}
		return writeNavError(stdout, stderr, navHasJSONFlag(subArgs), i18n.NavSyncCodeInvalidRequest, err.Error(), 2)
	}
	jsonMode := f.jsonOut
	bad := func(msg string) int {
		return writeNavError(stdout, stderr, jsonMode, i18n.NavSyncCodeInvalidRequest, msg, 2)
	}
	if fs.NArg() > 0 {
		return bad("unexpected arguments: " + strings.Join(fs.Args(), " "))
	}
	if f.baseRef != "" && f.autoBase {
		return bad("--base and --auto-base cannot be used together")
	}
	for _, raw := range f.keys {
		key, ok := parseNavKey(raw)
		if !ok {
			return bad(fmt.Sprintf("invalid --key %q (expected <Type:ID>, e.g. Codeunit:50000)", raw))
		}
		f.parsedKeys = append(f.parsedKeys, key)
	}
	if f.modified != "" {
		v, err := strconv.ParseBool(strings.TrimSpace(f.modified))
		if err != nil {
			return bad(fmt.Sprintf("invalid --modified %q (expected true or false)", f.modified))
		}
		f.modifiedPtr = &v
	}

	base := navsync.Base{Ref: f.baseRef, Auto: f.autoBase}
	isMutating := sub == "import" || sub == "restore" || sub == "export" || sub == "compile"
	mode := map[string]string{
		"import": navsync.ModeImport, "restore": navsync.ModeRestore,
		"export": navsync.ModeExport, "compile": navsync.ModeCompile,
	}[sub]
	switch sub {
	case "list":
		mode = f.mode
		valid := false
		for _, m := range navsync.Modes() {
			valid = valid || m == mode
		}
		if !valid {
			return bad(fmt.Sprintf("invalid --mode %q", mode))
		}
		if mode == navsync.ModeExportByID && len(f.parsedKeys) == 0 {
			return bad("--mode exportById requires at least one --key")
		}
	case "diff":
		if len(f.parsedKeys) != 1 {
			return bad("diff requires exactly one --key")
		}
		if f.side != "db" && f.side != "base" && f.side != "both" {
			return bad(fmt.Sprintf("invalid --side %q (expected db, base, or both)", f.side))
		}
	case "export":
		if f.byID {
			mode = navsync.ModeExportByID
		}
	}
	if isMutating {
		if f.all && len(f.parsedKeys) > 0 {
			return bad("--all and --key cannot be used together")
		}
		if sub == "export" && f.byID && (f.all || len(f.parsedKeys) == 0) {
			return bad("export --by-id requires --key and cannot be used with --all")
		}
		if !f.dryRun && !f.all && len(f.parsedKeys) == 0 {
			return bad(fmt.Sprintf("%s requires --all or --key (or --dry-run)", sub))
		}
	}

	workspace := f.workspace
	if workspace == "" {
		wd, err := os.Getwd()
		if err != nil {
			return bad(err.Error())
		}
		workspace = wd
	}
	cfg, err := loadNavConfig(workspace, f.configPath)
	if err != nil {
		return writeNavError(stdout, stderr, jsonMode, i18n.NavSyncCodeInvalidConfig, err.Error(), 2)
	}
	svc, err := newNavService(navsync.Options{Workspace: workspace, Config: cfg})
	if err != nil {
		return writeNavServiceError(stdout, stderr, jsonMode, err)
	}
	ctx := context.Background()
	// emit reports a read-only result (exit code is 0 on success).
	emit := func(v any, err error, print func()) int {
		if err != nil {
			return writeNavServiceError(stdout, stderr, jsonMode, err)
		}
		if jsonMode {
			writeNavJSON(stdout, v)
		} else {
			print()
		}
		return 0
	}
	listReq := navsync.ListRequest{Mode: mode, Base: base, Keys: f.parsedKeys}

	switch sub {
	case "status":
		st, err := svc.Status(ctx, base)
		return emit(st, err, func() { printNavStatusText(stdout, st) })
	case "list":
		res, err := svc.List(ctx, listReq)
		return emit(res, err, func() { printNavListText(stdout, res) })
	case "diff":
		d, err := svc.DiffObject(ctx, f.parsedKeys[0], base)
		return emit(d, err, func() { printNavDiffText(stdout, d, f.side) })
	}

	if f.dryRun {
		res, err := svc.List(ctx, listReq)
		return emit(res, err, func() { printNavListText(stdout, res) })
	}
	req := navsync.RunRequest{Mode: mode, Base: base, Keys: f.parsedKeys, All: f.all}
	if sub == "import" || sub == "restore" {
		req.Modified = f.modifiedPtr
		if f.noCompile {
			noCompile := false
			req.Compile = &noCompile
		}
	}
	res, err := svc.Run(ctx, req)
	if err != nil {
		return writeNavServiceError(stdout, stderr, jsonMode, err)
	}
	if jsonMode {
		writeNavJSON(stdout, res)
	} else {
		printNavRunText(stdout, res)
	}
	if res.Status == "succeeded" {
		return 0
	}
	return 1
}
