package cli

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"prereviewcal/internal/config"
	"prereviewcal/internal/finsql"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/navsync"
)

// JSON envelope emitted on stdout by every `nav` command in --json mode, on
// success and on failure alike. Progress and diagnostics go to stderr.
type navEnvelope struct {
	SchemaVersion int          `json:"schemaVersion"`
	Command       string       `json:"command"`
	OK            bool         `json:"ok"`
	Data          any          `json:"data,omitempty"`
	Error         *navErrorOut `json:"error,omitempty"`
}

type navErrorOut struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type navHistoryData struct {
	Items []navsync.Result `json:"items"`
}

// navFailure is a pre-service validation failure with a stable machine code.
type navFailure struct {
	code    string
	message string
}

type navStringList []string

func (l *navStringList) String() string { return strings.Join(*l, ",") }
func (l *navStringList) Set(v string) error {
	*l = append(*l, v)
	return nil
}

type navOpts struct {
	workspace       string
	jsonMode        bool
	language        string
	mode            string
	baseRef         string
	objects         navStringList
	resolve         navStringList
	allEligible     bool
	modified        string
	restoreModified string
	backupID        string
	planID          string
	operationID     string
	limit           int
	yes             bool
}

var navModes = []string{
	navsync.Import, navsync.Restore, navsync.Export, navsync.Compare,
	navsync.Switch, navsync.Changed, navsync.ExportByID, navsync.Compile,
	navsync.Backup, navsync.ClearModified,
}

// runNavCommand implements `prereviewcal nav <subcommand>`. Unlike the
// low-level `finsql` command it works through saved NAV Sync plans: `plan`
// only previews, `apply --plan-id <id> --yes` is the sole write entry point.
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
	}
	jsonMode := navJSONRequested(args[1:])
	lang := navProvisionalLanguage(args[1:])
	known := map[string]bool{
		"status": true, "list": true, "diff": true, "plan": true,
		"apply": true, "operation": true, "history": true, "show-plan": true,
	}
	if !known[sub] {
		return navFail(stdout, stderr, jsonMode, lang, sub, "INVALID_REQUEST",
			navInvalid(lang, i18n.Format(lang, i18n.UINavCLIDetailUnknownCommand, sub)))
	}

	var opts navOpts
	fs := flag.NewFlagSet("nav "+sub, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&opts.workspace, "workspace", ".", "repository root (default: current directory)")
	fs.BoolVar(&opts.jsonMode, "json", false, "emit one JSON envelope on stdout")
	fs.StringVar(&opts.language, "language", "", "output language: rus or enu (default: config)")
	fs.StringVar(&opts.mode, "mode", "", "navsync mode (default: "+navsync.Import+")")
	fs.StringVar(&opts.baseRef, "base-ref", "", "git base ref (default: navSync.baseRef or automatic detection)")
	fs.Var(&opts.objects, "object", "object key Type:ID (repeatable)")
	fs.Var(&opts.resolve, "resolve", "conflict resolution key Type:ID (repeatable)")
	fs.BoolVar(&opts.allEligible, "all-eligible", false, "select all eligible objects")
	fs.StringVar(&opts.modified, "modified", "", "Modified flag for imported objects: yes or no")
	fs.StringVar(&opts.restoreModified, "restore-modified", "", "Modified flag for restored objects: yes or no")
	fs.StringVar(&opts.backupID, "backup-id", "", "operation id whose backups a restoreBackup plan replays")
	fs.StringVar(&opts.planID, "plan-id", "", "saved plan id")
	fs.StringVar(&opts.operationID, "operation-id", "", "operation id (same id space as plan ids)")
	fs.IntVar(&opts.limit, "limit", 20, "history entries to return (0 = all)")
	fs.BoolVar(&opts.yes, "yes", false, "confirm applying the saved plan (apply only)")
	if err := fs.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			printNavUsage(stdout)
			return 0
		}
		return navFail(stdout, stderr, opts.jsonMode || jsonMode, lang, sub, "INVALID_REQUEST",
			navInvalid(lang, err.Error()))
	}
	// When parsing consumed every argument, opts.jsonMode is authoritative
	// (last --json wins). Only with trailing positionals (flag parsing stops
	// there) fall back to scanning, so --json after a positional still counts.
	if fs.NArg() == 0 {
		jsonMode = opts.jsonMode
	} else {
		jsonMode = opts.jsonMode || navJSONRequested(args[1:])
	}
	visited := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { visited[f.Name] = true })

	fail := func(code, message string) int {
		return navFail(stdout, stderr, jsonMode, lang, sub, code, message)
	}
	failInvalid := func(detail string) int {
		return fail("INVALID_REQUEST", navInvalid(lang, detail))
	}

	if visited["language"] {
		norm, ok := config.NormalizeLanguage(opts.language)
		if !ok {
			return failInvalid(i18n.Format(lang, i18n.UINavCLIDetailInvalidLanguage, opts.language))
		}
		opts.language = norm
	}
	if info, err := os.Stat(opts.workspace); err != nil || !info.IsDir() {
		return fail("INVALID_GIT", navInvalid(lang,
			i18n.Format(lang, i18n.UINavCLIDetailInvalidWorkspace, opts.workspace)))
	}

	// Config comes from the workspace root only; absent file means defaults
	// (which then fail NAV Sync validation if finsql server/database omit).
	cfg := config.Default()
	if path := filepath.Join(opts.workspace, ".prereviewcal.json"); fileExists(path) {
		loaded, err := config.Load(path)
		if err != nil {
			return fail("INVALID_CONFIG", i18n.NavSyncMessage(lang, "INVALID_CONFIG")+": "+err.Error())
		}
		cfg = loaded
	}
	if visited["language"] {
		cfg.Language = opts.language
	}
	lang = cfg.LanguageValue()

	// Flags outside a subcommand's applicable set are rejected, never ignored.
	allowed := navAllowedFlags(sub)
	for name := range visited {
		if !allowed[name] {
			return failInvalid(i18n.Format(lang, i18n.UINavCLIDetailFlagNotApplicableCommand, "--"+name, sub))
		}
	}
	if fs.NArg() > 0 {
		return failInvalid(i18n.Format(lang, i18n.UINavCLIDetailNoPositional, "nav "+sub))
	}

	// Pure validation (selection, modes, ids, --yes) happens before the
	// service is constructed, so refused calls touch neither NAV nor storage.
	req, key, token, failure := navValidate(sub, &opts, visited, lang)
	if failure != nil {
		return fail(failure.code, failure.message)
	}

	progress := func(done, total int, k finsql.ObjectKey, step string) {
		fmt.Fprintln(stderr, i18n.Format(lang, i18n.UINavCLIProgress, step, done+1, total, k.Type, k.ID))
	}
	var authorize func(navsync.Plan) bool
	if sub == "apply" {
		planID := token
		authorize = func(p navsync.Plan) bool { return opts.yes && p.PlanID == planID }
	}
	svc, err := navsync.New(navsync.Options{
		Workspace: opts.workspace, Config: cfg, Owner: "cli",
		Access: navsync.Full, Progress: progress, Authorize: authorize,
	})
	if err != nil {
		return navFailErr(stdout, stderr, jsonMode, lang, sub, err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	succeed := func(data any, text string, exit int) int {
		if jsonMode {
			if err := navEncode(stdout, navEnvelope{SchemaVersion: 1, Command: sub, OK: exit == 0, Data: data}); err != nil {
				fmt.Fprintln(stderr, err)
				return 1
			}
			return exit
		}
		fmt.Fprint(stdout, text)
		return exit
	}
	failErr := func(err error) int { return navFailErr(stdout, stderr, jsonMode, lang, sub, err) }

	switch sub {
	case "status":
		st, err := svc.Status(ctx)
		if err != nil {
			return failErr(err)
		}
		return succeed(st, navStatusText(lang, st), 0)
	case "list":
		plan, err := svc.List(ctx, req)
		if err != nil {
			return failErr(err)
		}
		plan = navNormalizePlan(plan)
		return succeed(plan, navPlanText(lang, plan), 0)
	case "diff":
		d, err := svc.DiffObject(ctx, key, opts.baseRef)
		if err != nil {
			return failErr(err)
		}
		return succeed(d, navDiffText(d), 0)
	case "plan":
		plan, err := svc.Plan(ctx, req)
		if err != nil {
			return failErr(err)
		}
		plan = navNormalizePlan(plan)
		return succeed(plan, navPlanText(lang, plan), 0)
	case "apply":
		res, err := svc.Apply(ctx, token)
		if err != nil {
			return failErr(err)
		}
		res = navNormalizeResult(res)
		return succeed(res, navOperationText(lang, res), navOperationExit(res.Status))
	case "operation":
		res, err := svc.Operation(token)
		if err != nil {
			return failErr(err)
		}
		res = navNormalizeResult(res)
		return succeed(res, navOperationText(lang, res), navOperationExit(res.Status))
	case "history":
		items, err := svc.History(opts.limit)
		if err != nil {
			return failErr(err)
		}
		if items == nil {
			items = []navsync.Result{}
		}
		for i := range items {
			items[i] = navNormalizeResult(items[i])
		}
		text := ""
		for _, r := range items {
			text += navOperationText(lang, r)
		}
		return succeed(navHistoryData{Items: items}, text, 0)
	case "show-plan":
		plan, err := svc.GetPlan(token)
		if err != nil {
			return failErr(err)
		}
		plan = navNormalizePlan(plan)
		return succeed(plan, navPlanText(lang, plan), 0)
	}
	return failInvalid(i18n.Format(lang, i18n.UINavCLIDetailUnknownCommand, sub))
}

func navAllowedFlags(sub string) map[string]bool {
	allowed := map[string]bool{"workspace": true, "json": true, "language": true}
	switch sub {
	case "list":
		allowed["mode"], allowed["base-ref"], allowed["object"], allowed["backup-id"] = true, true, true, true
	case "diff":
		allowed["base-ref"], allowed["object"] = true, true
	case "plan":
		for _, n := range []string{"mode", "base-ref", "object", "all-eligible", "modified", "restore-modified", "resolve", "backup-id"} {
			allowed[n] = true
		}
	case "apply":
		allowed["plan-id"], allowed["yes"] = true, true
	case "operation":
		allowed["operation-id"], allowed["plan-id"] = true, true
	case "history":
		allowed["limit"] = true
	case "show-plan":
		allowed["plan-id"] = true
	}
	return allowed
}

// navValidate checks argument types and selection purely, without storage or
// NAV access, and builds the service request / key / token for execution.
func navValidate(sub string, opts *navOpts, visited map[string]bool, lang string) (navsync.Request, finsql.ObjectKey, string, *navFailure) {
	invalid := func(detail string) *navFailure {
		return &navFailure{"INVALID_REQUEST", navInvalid(lang, detail)}
	}
	switch sub {
	case "status":
		return navsync.Request{}, finsql.ObjectKey{}, "", nil
	case "list", "plan":
		mode := opts.mode
		if mode == "" {
			mode = navsync.Import
		}
		valid := false
		for _, m := range navModes {
			valid = valid || mode == m
		}
		if !valid {
			return navsync.Request{}, finsql.ObjectKey{}, "",
				invalid(i18n.Format(lang, i18n.UINavCLIDetailInvalidMode, mode, strings.Join(navModes, ", ")))
		}
		keys, f := navParseObjects(opts.objects, lang)
		if f != nil {
			return navsync.Request{}, finsql.ObjectKey{}, "", f
		}
		if sub == "list" {
			if mode == navsync.ExportByID && len(keys) == 0 {
				return navsync.Request{}, finsql.ObjectKey{}, "",
					invalid(i18n.Format(lang, i18n.UINavCLIDetailFlagRequired, "--object"))
			}
			req := navsync.Request{Mode: mode, BaseRef: opts.baseRef, Keys: keys}
			if mode == navsync.Backup {
				if !visited["backup-id"] || opts.backupID == "" {
					return navsync.Request{}, finsql.ObjectKey{}, "",
						invalid(i18n.Format(lang, i18n.UINavCLIDetailFlagRequired, "--backup-id"))
				}
				if !navValidID(opts.backupID) {
					return navsync.Request{}, finsql.ObjectKey{}, "",
						invalid(i18n.Format(lang, i18n.UINavCLIDetailInvalidID, opts.backupID, "--backup-id"))
				}
				req.BackupID = opts.backupID
			} else if visited["backup-id"] {
				return navsync.Request{}, finsql.ObjectKey{}, "",
					invalid(i18n.Format(lang, i18n.UINavCLIDetailFlagNotApplicableMode, "--backup-id", mode))
			}
			return req, finsql.ObjectKey{}, "", nil
		}
		resolved, f := navParseObjects(opts.resolve, lang)
		if f != nil {
			return navsync.Request{}, finsql.ObjectKey{}, "", f
		}
		if mode == navsync.ExportByID && opts.allEligible {
			return navsync.Request{}, finsql.ObjectKey{}, "",
				invalid(i18n.Format(lang, i18n.UINavCLIDetailFlagNotApplicableMode, "--all-eligible", mode))
		}
		if opts.allEligible && len(keys) > 0 {
			return navsync.Request{}, finsql.ObjectKey{}, "",
				invalid(i18n.Format(lang, i18n.UINavCLIDetailSelectionConflict))
		}
		if !opts.allEligible && len(keys) == 0 {
			return navsync.Request{}, finsql.ObjectKey{}, "",
				invalid(i18n.Format(lang, i18n.UINavCLIDetailEmptySelection))
		}
		selected := map[finsql.ObjectKey]bool{}
		for _, k := range keys {
			selected[k] = true
		}
		for _, k := range resolved {
			if len(keys) > 0 && !selected[k] {
				return navsync.Request{}, finsql.ObjectKey{}, "",
					invalid(i18n.Format(lang, i18n.UINavCLIDetailResolveNotSelected, navFormatKey(k)))
			}
		}
		req := navsync.Request{Mode: mode, BaseRef: opts.baseRef, Keys: keys,
			AllEligible: opts.allEligible, Resolve: resolved}
		if visited["modified"] {
			if mode != navsync.Import && mode != navsync.Switch {
				return navsync.Request{}, finsql.ObjectKey{}, "",
					invalid(i18n.Format(lang, i18n.UINavCLIDetailFlagNotApplicableMode, "--modified", mode))
			}
			v, f := navParseBool("--modified", opts.modified, lang)
			if f != nil {
				return navsync.Request{}, finsql.ObjectKey{}, "", f
			}
			req.Modified = v
		}
		if visited["restore-modified"] {
			if mode != navsync.Restore && mode != navsync.Switch && mode != navsync.Backup {
				return navsync.Request{}, finsql.ObjectKey{}, "",
					invalid(i18n.Format(lang, i18n.UINavCLIDetailFlagNotApplicableMode, "--restore-modified", mode))
			}
			v, f := navParseBool("--restore-modified", opts.restoreModified, lang)
			if f != nil {
				return navsync.Request{}, finsql.ObjectKey{}, "", f
			}
			req.RestoreModified = v
		}
		if mode == navsync.Backup {
			if !visited["backup-id"] || opts.backupID == "" {
				return navsync.Request{}, finsql.ObjectKey{}, "",
					invalid(i18n.Format(lang, i18n.UINavCLIDetailFlagRequired, "--backup-id"))
			}
			if !navValidID(opts.backupID) {
				return navsync.Request{}, finsql.ObjectKey{}, "",
					invalid(i18n.Format(lang, i18n.UINavCLIDetailInvalidID, opts.backupID, "--backup-id"))
			}
			req.BackupID = opts.backupID
		} else if visited["backup-id"] {
			return navsync.Request{}, finsql.ObjectKey{}, "",
				invalid(i18n.Format(lang, i18n.UINavCLIDetailFlagNotApplicableMode, "--backup-id", mode))
		}
		return req, finsql.ObjectKey{}, "", nil
	case "diff":
		if len(opts.objects) != 1 {
			return navsync.Request{}, finsql.ObjectKey{}, "",
				invalid(i18n.Format(lang, i18n.UINavCLIDetailExactlyOneObject, "nav diff"))
		}
		keys, f := navParseObjects(opts.objects, lang)
		if f != nil {
			return navsync.Request{}, finsql.ObjectKey{}, "", f
		}
		return navsync.Request{}, keys[0], "", nil
	case "apply":
		token, f := navRequireID(opts.planID, visited["plan-id"], "--plan-id", lang)
		if f != nil {
			return navsync.Request{}, finsql.ObjectKey{}, "", f
		}
		if !opts.yes {
			return navsync.Request{}, finsql.ObjectKey{}, "", &navFailure{
				"APPROVAL_REQUIRED", i18n.Format(lang, i18n.UINavCLIDetailYesRequired, token)}
		}
		return navsync.Request{}, finsql.ObjectKey{}, token, nil
	case "operation":
		if visited["operation-id"] && visited["plan-id"] && opts.operationID != opts.planID {
			return navsync.Request{}, finsql.ObjectKey{}, "",
				invalid(i18n.Format(lang, i18n.UINavCLIDetailIDConflict))
		}
		id, isOp := opts.operationID, visited["operation-id"]
		if !isOp {
			id, isOp = opts.planID, visited["plan-id"]
		}
		token, f := navRequireID(id, isOp, "--operation-id", lang)
		if f != nil {
			return navsync.Request{}, finsql.ObjectKey{}, "", f
		}
		return navsync.Request{}, finsql.ObjectKey{}, token, nil
	case "history":
		if opts.limit < 0 {
			return navsync.Request{}, finsql.ObjectKey{}, "",
				invalid(i18n.Format(lang, i18n.UINavCLIDetailInvalidLimit))
		}
		return navsync.Request{}, finsql.ObjectKey{}, "", nil
	case "show-plan":
		token, f := navRequireID(opts.planID, visited["plan-id"], "--plan-id", lang)
		if f != nil {
			return navsync.Request{}, finsql.ObjectKey{}, "", f
		}
		return navsync.Request{}, finsql.ObjectKey{}, token, nil
	}
	return navsync.Request{}, finsql.ObjectKey{}, "",
		invalid(i18n.Format(lang, i18n.UINavCLIDetailUnknownCommand, sub))
}

func navParseObjects(list navStringList, lang string) ([]finsql.ObjectKey, *navFailure) {
	keys := make([]finsql.ObjectKey, 0, len(list))
	seen := map[finsql.ObjectKey]bool{}
	for _, raw := range list {
		k, ok := navParseObject(raw)
		if !ok {
			return nil, &navFailure{"INVALID_REQUEST",
				navInvalid(lang, i18n.Format(lang, i18n.UINavCLIDetailInvalidObject, raw))}
		}
		if seen[k] {
			return nil, &navFailure{"INVALID_REQUEST",
				navInvalid(lang, i18n.Format(lang, i18n.UINavCLIDetailDuplicateObject, navFormatKey(k)))}
		}
		seen[k] = true
		keys = append(keys, k)
	}
	return keys, nil
}

func navParseObject(raw string) (finsql.ObjectKey, bool) {
	typ, idText, found := strings.Cut(raw, ":")
	if !found || strings.Contains(idText, ":") {
		return finsql.ObjectKey{}, false
	}
	navInt, ok := finsql.NAVIntFromObjectType(strings.TrimSpace(typ))
	if !ok {
		return finsql.ObjectKey{}, false
	}
	canon, _ := finsql.ObjectTypeFromNAVInt(navInt)
	idText = strings.TrimSpace(idText)
	if idText == "" {
		return finsql.ObjectKey{}, false
	}
	for _, r := range idText {
		if r < '0' || r > '9' {
			return finsql.ObjectKey{}, false
		}
	}
	id, err := strconv.Atoi(idText)
	if err != nil || id <= 0 {
		return finsql.ObjectKey{}, false
	}
	return finsql.ObjectKey{Type: canon, ID: id}, true
}

func navParseBool(flagName, value, lang string) (*bool, *navFailure) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "yes":
		v := true
		return &v, nil
	case "no":
		v := false
		return &v, nil
	default:
		return nil, &navFailure{"INVALID_REQUEST",
			navInvalid(lang, i18n.Format(lang, i18n.UINavCLIDetailInvalidBool, value, flagName))}
	}
}

func navRequireID(value string, present bool, flagName, lang string) (string, *navFailure) {
	if !present || value == "" {
		return "", &navFailure{"INVALID_REQUEST",
			navInvalid(lang, i18n.Format(lang, i18n.UINavCLIDetailFlagRequired, flagName))}
	}
	if !navValidID(value) {
		return "", &navFailure{"INVALID_REQUEST",
			navInvalid(lang, i18n.Format(lang, i18n.UINavCLIDetailInvalidID, value, flagName))}
	}
	return value, nil
}

// navValidID mirrors navsync's persisted id shape: 32 lowercase hex chars.
func navValidID(s string) bool {
	if len(s) != 32 || strings.ToLower(s) != s {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

func navFormatKey(k finsql.ObjectKey) string { return fmt.Sprintf("%s:%d", k.Type, k.ID) }
func navInvalid(lang, detail string) string {
	return i18n.Format(lang, i18n.UINavCLIInvalidArgument, detail)
}

// navValueFlags are the flags that consume the following argument as their
// value; provisional scanners must skip those values so a value such as
// "--json" (e.g. after --base-ref) is never mistaken for a flag.
var navValueFlags = map[string]bool{
	"workspace": true, "language": true, "mode": true, "base-ref": true,
	"object": true, "resolve": true, "modified": true, "restore-modified": true,
	"backup-id": true, "plan-id": true, "operation-id": true, "limit": true,
}

// navFlagToken splits a "-name", "--name=value" style token. ok is false for
// positional arguments and a lone "-".
func navFlagToken(a string) (name, value string, hasValue, ok bool) {
	if len(a) < 2 || a[0] != '-' {
		return "", "", false, false
	}
	s := a[1:]
	if strings.HasPrefix(s, "-") {
		s = s[1:]
	}
	if s == "" {
		return "", "", false, false
	}
	if n, v, found := strings.Cut(s, "="); found {
		return n, v, true, true
	}
	return s, "", false, true
}

func navJSONRequested(args []string) bool {
	result := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			break
		}
		name, value, hasValue, isFlag := navFlagToken(a)
		if !isFlag {
			continue
		}
		if name == "json" {
			if !hasValue {
				result = true
			} else if b, err := strconv.ParseBool(strings.TrimSpace(value)); err == nil {
				result = b
			} else {
				result = false
			}
			continue
		}
		if navValueFlags[name] && !hasValue {
			i++ // skip this flag's value
		}
	}
	return result
}

// navProvisionalLanguage best-effort reads --language before config loading.
// The last occurrence wins, matching flag-package parsing.
func navProvisionalLanguage(args []string) string {
	result := i18n.DefaultLang
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			break
		}
		name, value, hasValue, isFlag := navFlagToken(a)
		if !isFlag {
			continue
		}
		if name == "language" {
			if !hasValue && i+1 < len(args) {
				value = args[i+1]
				i++
			}
			if norm, ok := config.NormalizeLanguage(value); ok {
				result = norm
			} else {
				result = i18n.DefaultLang
			}
			continue
		}
		if navValueFlags[name] && !hasValue {
			i++ // skip this flag's value
		}
	}
	return result
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func navEncode(w io.Writer, env navEnvelope) error {
	return json.NewEncoder(w).Encode(env)
}

// navFail writes the diagnostic to stderr and, in JSON mode, exactly one
// envelope to stdout. Exit codes: 0 ok, 1 partial/failed or other runtime
// errors, 2 invalid argument/config/git (incl. not found), 3 forbidden or
// approval required, 4 stale plan.
func navFail(stdout, stderr io.Writer, jsonMode bool, lang, command, code, message string) int {
	fmt.Fprintln(stderr, i18n.Format(lang, i18n.UINavCLIErrorLine, code, message))
	if jsonMode {
		if err := navEncode(stdout, navEnvelope{SchemaVersion: 1, Command: command, OK: false,
			Error: &navErrorOut{Code: code, Message: message}}); err != nil {
			fmt.Fprintln(stderr, err)
		}
	}
	return navExitForCode(code)
}

func navFailErr(stdout, stderr io.Writer, jsonMode bool, lang, command string, err error) int {
	var navErr *navsync.Error
	if errors.As(err, &navErr) {
		return navFail(stdout, stderr, jsonMode, lang, command, navErr.Code, navErr.Message)
	}
	return navFail(stdout, stderr, jsonMode, lang, command, "UNKNOWN",
		i18n.NavSyncMessage(lang, "UNKNOWN"))
}

func navExitForCode(code string) int {
	switch code {
	case "PLAN_STALE":
		return 4
	case "ACCESS_DENIED", "APPROVAL_REQUIRED":
		return 3
	case "INVALID_REQUEST", "INVALID_CONFIG", "INVALID_GIT", "BASE_REF_UNAVAILABLE", "NOT_FOUND":
		return 2
	default:
		return 1
	}
}

func navOperationExit(status string) int {
	if status == "succeeded" || status == "running" {
		return 0
	}
	return 1 // partial, needsReview, failed, cancelled
}

func navNormalizePlan(p navsync.Plan) navsync.Plan {
	if p.Actions == nil {
		p.Actions = []navsync.Action{}
	}
	return p
}

func navNormalizeResult(r navsync.Result) navsync.Result {
	if r.Steps == nil {
		r.Steps = []navsync.Step{}
	}
	return r
}

func navStatusText(lang string, s navsync.Status) string {
	return i18n.Format(lang, i18n.UINavCLIStatusLine, s.Workspace, s.Server, s.Database,
		s.Branch, s.DBBranch, s.BaseRef, s.BaseTipSHA, s.HeadSHA, s.Revision) + "\n"
}

func navPlanText(lang string, p navsync.Plan) string {
	var b strings.Builder
	b.WriteString(navStatusText(lang, p.Status))
	fmt.Fprintf(&b, "%s\n", i18n.Format(lang, i18n.UINavCLIPlanLine, p.PlanID, p.Request.Mode, p.CanApply, len(p.Actions)))
	for _, a := range p.Actions {
		fmt.Fprintf(&b, "%s\n", i18n.Format(lang, i18n.UINavCLIActionLine,
			a.Key.Type, a.Key.ID, a.Name, a.Action, a.Code, a.Selected, a.Path))
		if a.Modified != nil {
			fmt.Fprintf(&b, "    Modified=%t\n", *a.Modified)
		}
		if a.IndexDiff {
			fmt.Fprintln(&b, "    indexDiff=true source=worktree")
		}
		if a.Compile {
			fmt.Fprintf(&b, "    compile=true synchronizeschemachanges=%s\n", a.SchemaSync)
		}
		if a.Message != "" {
			fmt.Fprintf(&b, "    %s\n", a.Message)
		}
	}
	return b.String()
}

func navOperationText(lang string, r navsync.Result) string {
	var b strings.Builder
	fmt.Fprintln(&b, i18n.Format(lang, i18n.UINavCLIOperationLine,
		r.OperationID, r.PlanID, r.Status, r.Succeeded, r.Failed))
	for _, step := range r.Steps {
		fmt.Fprintf(&b, "  %s %s %s %s\n", navFormatKey(step.Key), step.Action, step.Code, step.Message)
		for _, d := range step.Diagnostics {
			fmt.Fprintf(&b, "    %s %s %s\n", d.Severity, d.Procedure, d.Message)
		}
	}
	return b.String()
}

func navDiffText(d navsync.Diff) string {
	label := d.Path
	if label == "" {
		label = navFormatKey(d.Key)
	}
	return unifiedDiffPaths(label+" (file)", label+" (db)", []byte(d.File), []byte(d.DB))
}

func printNavUsage(w io.Writer) {
	fmt.Fprintln(w, "Usage:")
	fmt.Fprintln(w, "  prereviewcal nav status [--workspace <repo-root>] [--json]")
	fmt.Fprintln(w, "  prereviewcal nav list [--mode <mode>] [--base-ref <ref>] [--object Type:ID ...] [flags]")
	fmt.Fprintln(w, "  prereviewcal nav diff --object Type:ID [--base-ref <ref>] [flags]")
	fmt.Fprintln(w, "  prereviewcal nav plan --mode <mode> (--all-eligible | --object Type:ID ...) [flags]")
	fmt.Fprintln(w, "  prereviewcal nav apply --plan-id <id> --yes [flags]")
	fmt.Fprintln(w, "  prereviewcal nav operation (--operation-id <id> | --plan-id <id>) [flags]")
	fmt.Fprintln(w, "  prereviewcal nav history [--limit <n>] [flags]")
	fmt.Fprintln(w, "  prereviewcal nav show-plan --plan-id <id> [flags]")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Flags:")
	fmt.Fprintln(w, "  --workspace <dir>       Repository root (default: current directory); config is <dir>/.prereviewcal.json")
	fmt.Fprintln(w, "  --mode <mode>           One of: "+strings.Join(navModes, ", ")+" (default: "+navsync.Import+")")
	fmt.Fprintln(w, "  --base-ref <ref>        Git base ref for list/diff/plan (default: navSync.baseRef or automatic detection)")
	fmt.Fprintln(w, "  --object Type:ID        Object key, repeatable; empty plan selection is rejected")
	fmt.Fprintln(w, "  --all-eligible          Select every eligible object (mutually exclusive with --object)")
	fmt.Fprintln(w, "  --modified yes|no       Modified flag for imported objects (importBranch, switchBranch)")
	fmt.Fprintln(w, "  --restore-modified yes|no Modified flag for restored objects (restoreBase, switchBranch, restoreBackup)")
	fmt.Fprintln(w, "  --resolve Type:ID       Mark a conflicted object resolved, repeatable")
	fmt.Fprintln(w, "  --backup-id <id>        Required only with --mode restoreBackup")
	fmt.Fprintln(w, "  --plan-id <id>          Saved plan id (apply, show-plan; also accepted by operation)")
	fmt.Fprintln(w, "  --operation-id <id>     Operation id for 'operation' (same id space as plan ids)")
	fmt.Fprintln(w, "  --limit <n>             History entries (default 20; 0 = all)")
	fmt.Fprintln(w, "  --yes                   Confirm applying the saved plan (apply only; never waits for input)")
	fmt.Fprintln(w, "  --json                  One JSON envelope on stdout; progress/diagnostics go to stderr")
	fmt.Fprintln(w, "  --language rus|enu      Output language (default: config language)")
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Exit codes: 0 ok, 1 partial/failed or other runtime error, 2 invalid argument/config/git (incl. not found),")
	fmt.Fprintln(w, "            3 forbidden or approval required, 4 stale plan.")
	fmt.Fprintln(w, "nav works through saved NAV Sync plans; 'finsql' remains the low-level object-file command.")
}
