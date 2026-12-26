// Package navmcp serves NAV Sync to a local agent over stdio with the Model
// Context Protocol. It is a narrow adapter: every operation calls navsync.Service
// directly. Trusted settings (workspace, configuration file, access level,
// overwrite policy) come only from the host's launch arguments and that
// configuration, never from tool arguments or environment overrides.
package navmcp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"prereviewcal/internal/config"
	"prereviewcal/internal/finsql"
	"prereviewcal/internal/gitdiff"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/navlock"
	"prereviewcal/internal/navsync"
)

// Exit codes returned by Run.
const (
	ExitOK          = 0
	ExitFailed      = 1
	ExitUsage       = 2
	ExitNotApproved = 3
)

const owner = "mcp"

// envOverrides name variables that would redirect the trusted finsql
// executable or the shared NAV Sync state. They are refused, not honored.
var envOverrides = []string{"PREREVIEWCAL_FINSQL", "PREREVIEWCAL_NAV_DATA_DIR"}

var accessLevels = map[string]navsync.Access{
	"readOnly": navsync.ReadOnly,
	"export":   navsync.ExportAccess,
	"write":    navsync.WriteAccess,
	"full":     navsync.Full,
}

// core is the subset of navsync.Service used by the adapter.
type core interface {
	Status(context.Context) (navsync.Status, error)
	List(context.Context, navsync.Request) (navsync.Plan, error)
	Plan(context.Context, navsync.Request) (navsync.Plan, error)
	Apply(context.Context, string) (navsync.Result, error)
	GetPlan(string) (navsync.Plan, error)
	Operation(string) (navsync.Result, error)
	History(int) ([]navsync.Result, error)
	DiffObject(context.Context, finsql.ObjectKey, string) (navsync.Diff, error)
}

var _ core = (*navsync.Service)(nil)

type exitError struct {
	code int
	text string
}

func (e exitError) Error() string { return e.text }

func fail(lang string, code int, key string, args ...any) error {
	return exitError{code, i18n.Format(lang, key, args...)}
}

// Run executes `prereviewcal mcp` with args (the arguments after "mcp") and
// returns the process exit code. Protocol messages go to out only; diagnostics
// and the approval prompt go to stderr. Run returns when in reaches end of file
// and all started tool calls have finished.
func Run(ctx context.Context, args []string, in io.Reader, out, stderr io.Writer) int {
	if ctx == nil {
		ctx = context.Background()
	}
	err := run(ctx, args, in, out, stderr)
	if err == nil {
		return ExitOK
	}
	var ee exitError
	if !errors.As(err, &ee) {
		ee = exitError{ExitFailed, i18n.Format(i18n.DefaultLang, i18n.MsgNavMCPInternal)}
	}
	fmt.Fprintln(stderr, ee.text)
	return ee.code
}

type launch struct {
	workspace, configPath, access, approvePlan string
	allowOverwrite, approvePlanSet, help       bool
}

// knownFlags never serve as the value of another flag, so a missing value
// is reported instead of swallowing the next flag.
var knownFlags = []string{"--workspace", "--config", "--access", "--approve-plan", "--allow-overwrite", "--help", "-h"}

func isKnownFlag(arg string) bool {
	name, _, _ := strings.Cut(arg, "=")
	for _, f := range knownFlags {
		if name == f {
			return true
		}
	}
	return false
}

// parseArgs reads the launch arguments. Each flag may appear once, with its
// value either in the next argument or after "=".
func parseArgs(args []string) (launch, error) {
	l := launch{access: "readOnly"}
	seen := map[string]bool{}
	bad := func(flag string) error {
		return fail(i18n.DefaultLang, ExitUsage, i18n.MsgNavMCPBadFlag, flag)
	}
	for i := 0; i < len(args); i++ {
		name, value, hasValue := args[i], "", false
		if strings.HasPrefix(name, "--") {
			if n, v, ok := strings.Cut(name, "="); ok {
				name, value, hasValue = n, v, true
			}
		}
		if name == "-h" || name == "--help" {
			if hasValue {
				return l, bad(args[i])
			}
			l.help = true
			continue
		}
		if seen[name] {
			return l, fail(i18n.DefaultLang, ExitUsage, i18n.MsgNavMCPDuplicateFlag, name)
		}
		seen[name] = true
		var dst *string
		switch name {
		case "--allow-overwrite":
			if hasValue {
				return l, bad(args[i])
			}
			l.allowOverwrite = true
			continue
		case "--workspace":
			dst = &l.workspace
		case "--config":
			dst = &l.configPath
		case "--access":
			dst = &l.access
		case "--approve-plan":
			dst = &l.approvePlan
			l.approvePlanSet = true
		default:
			return l, bad(args[i])
		}
		if !hasValue {
			if i+1 >= len(args) || isKnownFlag(args[i+1]) {
				return l, bad(name)
			}
			i++
			value = args[i]
		}
		*dst = value
	}
	if l.approvePlanSet {
		for _, f := range []string{"--access", "--allow-overwrite"} {
			if seen[f] {
				return l, fail(i18n.DefaultLang, ExitUsage, i18n.MsgNavMCPFlagConflict, f)
			}
		}
	}
	return l, nil
}

func run(ctx context.Context, args []string, in io.Reader, out, stderr io.Writer) error {
	l, err := parseArgs(args)
	if err != nil {
		return err
	}
	if l.help {
		fmt.Fprintln(out, i18n.Format(i18n.DefaultLang, i18n.MsgNavMCPUsage))
		return nil
	}
	if l.approvePlanSet && !validID(l.approvePlan) {
		return fail(i18n.DefaultLang, ExitUsage, i18n.MsgNavMCPBadFlag, "--approve-plan")
	}
	for _, name := range envOverrides {
		if strings.TrimSpace(os.Getenv(name)) != "" {
			return fail(i18n.DefaultLang, ExitUsage, i18n.MsgNavMCPEnvOverride, name)
		}
	}
	t, err := resolve(l)
	if err != nil {
		return err
	}
	h, err := newHost(t)
	if err != nil {
		return err
	}
	if l.approvePlanSet {
		return approve(h.core, h.approvals, l.approvePlan, in, stderr, t.lang, isTerminal(in))
	}
	// Interrupts cancel in-flight NAV work. The approval prompt keeps the
	// default behavior so that Ctrl+C still ends it.
	sctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := serve(sctx, h, in, out); err != nil {
		return fail(t.lang, ExitFailed, i18n.MsgNavMCPInternal)
	}
	return nil
}

// trust holds the settings that the host fixed at launch.
type trust struct {
	lang           string
	workspace      string
	cfg            *config.Config
	access         navsync.Access
	allowOverwrite bool
	dataDir        string
}

// resolve validates every trusted launch setting before any NAV operation.
func resolve(l launch) (trust, error) {
	lang := i18n.DefaultLang
	access, ok := accessLevels[l.access]
	if !ok {
		return trust{}, fail(lang, ExitUsage, i18n.MsgNavMCPBadAccess)
	}
	if devicePath(l.workspace) || !filepath.IsAbs(l.workspace) {
		return trust{}, fail(lang, ExitUsage, i18n.MsgNavMCPBadWorkspace)
	}
	ws, err := realPath(l.workspace)
	if err != nil {
		return trust{}, fail(lang, ExitUsage, i18n.MsgNavMCPBadWorkspace)
	}
	root, err := gitdiff.RepoRoot(ws)
	if err != nil {
		return trust{}, fail(lang, ExitUsage, i18n.MsgNavMCPBadWorkspace)
	}
	if rootReal, err := realPath(root); err != nil || rootReal != ws {
		return trust{}, fail(lang, ExitUsage, i18n.MsgNavMCPBadWorkspace)
	}
	if devicePath(l.configPath) || !filepath.IsAbs(l.configPath) {
		return trust{}, fail(lang, ExitUsage, i18n.MsgNavMCPBadConfig)
	}
	cfgPath, err := realPath(l.configPath)
	if err != nil || !isRegularFile(cfgPath) {
		return trust{}, fail(lang, ExitUsage, i18n.MsgNavMCPBadConfig)
	}
	if insideDir(ws, cfgPath) {
		return trust{}, fail(lang, ExitUsage, i18n.MsgNavMCPConfigInWorkspace)
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return trust{}, fail(lang, ExitUsage, i18n.MsgNavMCPBadConfig)
	}
	lang = i18n.Normalize(cfg.Language)
	if devicePath(cfg.Finsql.Path) || !filepath.IsAbs(cfg.Finsql.Path) {
		return trust{}, fail(lang, ExitUsage, i18n.MsgNavMCPBadFinsqlPath)
	}
	exe, err := realPath(cfg.Finsql.Path)
	if err != nil || insideDir(ws, exe) || !isRegularFile(exe) {
		return trust{}, fail(lang, ExitUsage, i18n.MsgNavMCPBadFinsqlPath)
	}
	cfg.Finsql.Path = exe
	// The expected directory is checked before navlock.DataDir creates it, so
	// a link that points into the workspace never gets files written there.
	base, err := os.UserConfigDir()
	if err != nil {
		return trust{}, fail(lang, ExitFailed, i18n.MsgNavMCPInternal)
	}
	expected := filepath.Join(base, "prereviewcal", "navsync", "v1")
	canonical, err := canonicalPath(expected)
	if err != nil || devicePath(canonical) {
		return trust{}, fail(lang, ExitFailed, i18n.MsgNavMCPInternal)
	}
	if insideDir(ws, canonical) {
		return trust{}, fail(lang, ExitUsage, i18n.MsgNavMCPDataInWorkspace)
	}
	dataDir, err := navlock.DataDir()
	if err != nil {
		return trust{}, fail(lang, ExitFailed, i18n.MsgNavMCPInternal)
	}
	dataReal, err := realPath(dataDir)
	if err != nil || devicePath(dataReal) {
		return trust{}, fail(lang, ExitFailed, i18n.MsgNavMCPInternal)
	}
	if insideDir(ws, dataReal) {
		return trust{}, fail(lang, ExitUsage, i18n.MsgNavMCPDataInWorkspace)
	}
	return trust{
		lang:           lang,
		workspace:      ws,
		cfg:            cfg,
		access:         access,
		allowOverwrite: l.allowOverwrite,
		dataDir:        dataReal,
	}, nil
}

func newHost(t trust) (*host, error) {
	h := &host{
		t:         t,
		sem:       make(chan struct{}, 1),
		approvals: approvalStore{dir: filepath.Join(t.dataDir, "mcp", "approvals")},
	}
	svc, err := navsync.New(navsync.Options{
		Workspace: t.workspace,
		Config:    t.cfg,
		Owner:     owner,
		Access:    t.access,
		Guard:     h.guard,
		Authorize: h.authorize,
		Progress:  h.progress,
	})
	if err != nil {
		var ne *navsync.Error
		if errors.As(err, &ne) {
			return nil, exitError{ExitUsage, ne.Message}
		}
		return nil, fail(t.lang, ExitFailed, i18n.MsgNavMCPInternal)
	}
	h.core = svc
	return h, nil
}

func realPath(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	return resolveLinks(abs)
}

// canonicalPath resolves links in the longest existing prefix of p and appends
// the missing rest unchanged. Unlike realPath, it works for a directory that has
// not been created yet.
func canonicalPath(p string) (string, error) {
	cur, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	rest := ""
	for {
		if _, err := os.Lstat(cur); err == nil {
			real, err := resolveLinks(cur)
			if err != nil {
				return "", err
			}
			return filepath.Join(real, rest), nil
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", errors.New("no existing ancestor")
		}
		rest = filepath.Join(filepath.Base(cur), rest)
		cur = parent
	}
}

func isRegularFile(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular()
}

// devicePath reports a Windows device or extended-length prefix. Such paths
// bypass the normal name rules, so they are refused rather than normalized.
func devicePath(p string) bool {
	p = strings.ReplaceAll(p, "/", `\`)
	for _, prefix := range []string{`\\?\`, `\\.\`, `\??\`} {
		if strings.HasPrefix(p, prefix) {
			return true
		}
	}
	return false
}

// insideDir reports whether p is root itself or below it. Both paths are first
// compared as written, then in resolved form, so that symbolic links, junctions
// and 8.3 short names that lead into root count as inside. The ancestors of the
// resolved path are also compared by file identity. Anything that cannot be
// resolved is reported as inside, which fails closed.
func insideDir(root, p string) bool {
	if within(root, p) {
		return true
	}
	resolved, err := canonicalPath(p)
	if err != nil {
		return true
	}
	rootResolved, err := canonicalPath(root)
	if err != nil {
		return true
	}
	if within(rootResolved, resolved) {
		return true
	}
	rootInfo, err := os.Stat(root)
	if err != nil {
		return true
	}
	for dir := resolved; ; {
		if info, err := os.Stat(dir); err == nil && os.SameFile(info, rootInfo) {
			return true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}
		dir = parent
	}
}

// within is the lexical part of insideDir. Comparison is case-insensitive on
// Windows.
func within(root, p string) bool {
	rel, err := filepath.Rel(pathKey(root), pathKey(p))
	return err == nil && filepath.IsLocal(rel)
}

// pathKey is the comparison form of a path: cleaned, and case-folded on
// Windows where file names are case-insensitive.
func pathKey(p string) string {
	p = filepath.Clean(p)
	if runtime.GOOS == "windows" {
		p = strings.ToLower(p)
	}
	return p
}
