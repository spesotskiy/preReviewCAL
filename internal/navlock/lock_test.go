package navlock

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"ripside/internal/config"
)

func testConfig(server, database string) config.FinsqlConfig {
	cfg := config.DefaultFinsql()
	cfg.ServerName = server
	cfg.Database = database
	cfg.TimeoutSeconds = 30
	return cfg
}

func isolateDataDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv(dataDirOverrideEnv, dir)
	return dir
}

func TestProfileTrimsDatabaseAlias(t *testing.T) {
	f := testConfig("sql-server", "navdb")
	if got := Profile(f, config.NavSyncConfig{DatabaseAlias: "  shared-dev  "}).ServerName; got != "shared-dev" {
		t.Fatalf("alias with spaces: ServerName = %q, want %q", got, "shared-dev")
	}
	if got := Profile(f, config.NavSyncConfig{DatabaseAlias: "   "}).ServerName; got != "sql-server" {
		t.Fatalf("blank alias: ServerName = %q, want %q", got, "sql-server")
	}
	if got := Profile(f, config.NavSyncConfig{}).ServerName; got != "sql-server" {
		t.Fatalf("no alias: ServerName = %q, want %q", got, "sql-server")
	}
}

func TestDatabaseAliasCoordinatesTwoNamesForOneServer(t *testing.T) {
	a := testConfig("SQL01", "NAV_DEV")
	b := testConfig("sql01.corp.local", "NAV_DEV")
	if DatabaseID(a) == DatabaseID(b) {
		t.Fatal("different server names should produce separate locks by default")
	}
	shared := config.NavSyncConfig{DatabaseAlias: "nav-dev"}
	if DatabaseID(Profile(a, shared)) != DatabaseID(Profile(b, shared)) {
		t.Fatal("the same alias and database should share a lock")
	}
	b.Database = "NAV_TEST"
	if DatabaseID(Profile(a, shared)) == DatabaseID(Profile(b, shared)) {
		t.Fatal("different databases should keep separate locks")
	}
}

func TestNavlockHelperProcess(t *testing.T) {
	if os.Getenv("NAVLOCK_HELPER") != "1" {
		return
	}
	var cfg config.FinsqlConfig
	if err := json.Unmarshal([]byte(os.Getenv("NAVLOCK_HELPER_CFG")), &cfg); err != nil {
		fmt.Fprintf(os.Stderr, "decode helper config: %v\n", err)
		os.Exit(2)
	}
	worktree := os.Getenv("NAVLOCK_HELPER_WORKTREE")
	ready := os.Getenv("NAVLOCK_HELPER_READY")
	release, err := Acquire(context.Background(), cfg, worktree)
	if err != nil {
		fmt.Fprintf(os.Stderr, "helper acquire: %v\n", err)
		os.Exit(2)
	}
	defer release()
	if err := os.WriteFile(ready, []byte("ready"), 0o600); err != nil {
		fmt.Fprintf(os.Stderr, "helper ready: %v\n", err)
		os.Exit(2)
	}
	for {
		time.Sleep(time.Hour)
	}
}

type navlockHelper struct {
	cmd    *exec.Cmd
	ready  string
	stderr bytes.Buffer
	done   chan struct{}
	mu     sync.Mutex
	err    error
}

func (h *navlockHelper) waitErr() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.err
}

func (h *navlockHelper) finished() bool {
	select {
	case <-h.done:
		return true
	default:
		return false
	}
}

func (h *navlockHelper) kill() {
	if !h.finished() {
		_ = h.cmd.Process.Kill()
	}
	select {
	case <-h.done:
	case <-time.After(5 * time.Second):
	}
}

func startNavlockHelper(t *testing.T, cfg config.FinsqlConfig, worktree, workDir string) *navlockHelper {
	t.Helper()
	payload, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ready := filepath.Join(t.TempDir(), "ready")
	cmd := exec.Command(os.Args[0], "-test.run=^TestNavlockHelperProcess$")
	cmd.Dir = workDir
	cmd.Env = append(os.Environ(),
		"NAVLOCK_HELPER=1",
		"NAVLOCK_HELPER_CFG="+string(payload),
		"NAVLOCK_HELPER_WORKTREE="+worktree,
		"NAVLOCK_HELPER_READY="+ready,
	)
	h := &navlockHelper{cmd: cmd, ready: ready, done: make(chan struct{})}
	cmd.Stderr = &h.stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start lock helper: %v", err)
	}
	go func() {
		err := cmd.Wait()
		h.mu.Lock()
		h.err = err
		h.mu.Unlock()
		close(h.done)
	}()
	t.Cleanup(h.kill)
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(ready); err == nil {
			return h
		}
		if h.finished() {
			t.Fatalf("lock helper exited before acquiring the lock: err=%v stderr=%s", h.waitErr(), h.stderr.String())
		}
		if time.Now().After(deadline) {
			h.kill()
			t.Fatalf("lock helper did not become ready: stderr=%s", h.stderr.String())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func initGitRepo(t *testing.T, dir string) {
	t.Helper()
	cmd := exec.Command("git", "init", "-q", dir)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init %s: %v\n%s", dir, err, out)
	}
}

func canonicalForTest(t *testing.T, path string) string {
	t.Helper()
	abs, err := filepath.Abs(path)
	if err != nil {
		t.Fatal(err)
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return resolved
	}
	return abs
}

func TestDatabaseID(t *testing.T) {
	base := testConfig(" SQLSERVER\\NAV2017 ", " Demo Database NAV (10-0) ")
	want := sha256.Sum256([]byte("sqlserver\\nav2017\x00demo database nav (10-0)"))
	wantHex := hex.EncodeToString(want[:])
	if got := DatabaseID(base); got != wantHex {
		t.Fatalf("DatabaseID() = %q, want %q", got, wantHex)
	}
	if len(DatabaseID(base)) != 64 || strings.ToLower(DatabaseID(base)) != DatabaseID(base) {
		t.Fatalf("DatabaseID() must be 64 lowercase hex characters: %q", DatabaseID(base))
	}

	same := testConfig("sqlserver\\nav2017", "demo database nav (10-0)")
	same.Username = "DOMAIN\\user"
	same.Path = `C:\Program Files\NAV\finsql.exe`
	same.Encoding = "cp1251"
	same.TimeoutSeconds = 5
	same.CompileOnSave = true
	same.NavServerName = "other-nav"
	same.NavServerInstance = "OtherInstance"
	f := false
	same.NTAuthentication = &f
	if got := DatabaseID(same); got != wantHex {
		t.Fatalf("DatabaseID() changed with login/path/options: %q, want %q", got, wantHex)
	}

	otherDatabase := testConfig("SQLSERVER\\NAV2017", "Other DB")
	if got := DatabaseID(otherDatabase); got == wantHex {
		t.Fatal("DatabaseID() must differ for a different database")
	}
	otherInstance := testConfig("SQLSERVER\\OTHERINSTANCE", "Demo Database NAV (10-0)")
	if got := DatabaseID(otherInstance); got == wantHex {
		t.Fatal("DatabaseID() must differ for a different SQL instance")
	}
	otherServer := testConfig("OTHERSERVER\\NAV2017", "Demo Database NAV (10-0)")
	if got := DatabaseID(otherServer); got == wantHex {
		t.Fatal("DatabaseID() must differ for a different server")
	}
	empty := testConfig("", "")
	emptySum := sha256.Sum256([]byte("\x00"))
	if got := DatabaseID(empty); got != hex.EncodeToString(emptySum[:]) {
		t.Fatalf("DatabaseID(empty) = %q", got)
	}
}

func TestDataDir(t *testing.T) {
	t.Run("user_config_directory", func(t *testing.T) {
		tmp := t.TempDir()
		t.Setenv("HOME", filepath.Join(tmp, "home"))
		t.Setenv("APPDATA", filepath.Join(tmp, "appdata"))
		t.Setenv("XDG_CONFIG_HOME", filepath.Join(tmp, "xdg"))
		t.Setenv(dataDirOverrideEnv, "")
		t.Setenv(legacyDataDirOverrideEnv, "")
		base, err := os.UserConfigDir()
		if err != nil {
			t.Fatal(err)
		}
		want := filepath.Join(base, "ripside", "navsync", "v1")
		got, err := DataDir()
		if err != nil {
			t.Fatalf("DataDir() error: %v", err)
		}
		if got != want {
			t.Fatalf("DataDir() = %q, want %q", got, want)
		}
		info, err := os.Stat(got)
		if err != nil || !info.IsDir() {
			t.Fatalf("DataDir() must create a directory: info=%v err=%v", info, err)
		}
		if runtime.GOOS != "windows" && info.Mode().Perm() != 0o700 {
			t.Fatalf("DataDir() permissions = %o, want 700", info.Mode().Perm())
		}
	})

	t.Run("override", func(t *testing.T) {
		want := filepath.Join(t.TempDir(), "custom", "data")
		t.Setenv(dataDirOverrideEnv, want)
		t.Setenv(legacyDataDirOverrideEnv, "")
		got, err := DataDir()
		if err != nil {
			t.Fatalf("DataDir() error: %v", err)
		}
		absWant, err := filepath.Abs(want)
		if err != nil {
			t.Fatal(err)
		}
		if got != filepath.Clean(absWant) {
			t.Fatalf("DataDir() = %q, want %q", got, filepath.Clean(absWant))
		}
		if info, err := os.Stat(got); err != nil || !info.IsDir() {
			t.Fatalf("override directory was not created: info=%v err=%v", info, err)
		}
	})

	t.Run("legacy_override_fallback", func(t *testing.T) {
		want := filepath.Join(t.TempDir(), "legacy", "data")
		t.Setenv(dataDirOverrideEnv, "")
		t.Setenv(legacyDataDirOverrideEnv, want)
		got, err := DataDir()
		if err != nil {
			t.Fatalf("DataDir() error: %v", err)
		}
		absWant, err := filepath.Abs(want)
		if err != nil {
			t.Fatal(err)
		}
		if got != filepath.Clean(absWant) {
			t.Fatalf("DataDir() = %q, want legacy override %q", got, filepath.Clean(absWant))
		}
	})

	t.Run("primary_override_wins_over_legacy", func(t *testing.T) {
		primary := filepath.Join(t.TempDir(), "primary", "data")
		legacy := filepath.Join(t.TempDir(), "legacy", "data")
		t.Setenv(dataDirOverrideEnv, primary)
		t.Setenv(legacyDataDirOverrideEnv, legacy)
		got, err := DataDir()
		if err != nil {
			t.Fatalf("DataDir() error: %v", err)
		}
		absPrimary, err := filepath.Abs(primary)
		if err != nil {
			t.Fatal(err)
		}
		if got != filepath.Clean(absPrimary) {
			t.Fatalf("DataDir() = %q, want primary override %q", got, filepath.Clean(absPrimary))
		}
	})

	t.Run("not_a_directory", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "plain-file")
		if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv(dataDirOverrideEnv, file)
		t.Setenv(legacyDataDirOverrideEnv, "")
		abs, err := filepath.Abs(file)
		if err != nil {
			t.Fatal(err)
		}
		wantErr := fmt.Sprintf("navlock: data dir is not a directory: %s", filepath.Clean(abs))
		if _, err := DataDir(); err == nil || err.Error() != wantErr {
			t.Fatalf("DataDir() error = %v, want %q", err, wantErr)
		}
		if _, err := Acquire(context.Background(), testConfig("srv", "db"), ""); err == nil || err.Error() != wantErr {
			t.Fatalf("Acquire() error = %v, want %q", err, wantErr)
		}
	})
}

func TestAcquireSharedDatabaseAcrossDifferentDirectories(t *testing.T) {
	isolateDataDir(t)
	dirA := t.TempDir()
	dirB := t.TempDir()
	cfg := testConfig(".", "NAV_SHARED")

	helper := startNavlockHelper(t, cfg, dirA, dirA)
	_ = helper

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	release, err := Acquire(ctx, cfg, dirB)
	if release != nil {
		release()
		t.Fatal("Acquire() returned a release function on error")
	}
	wantErr := fmt.Sprintf("navlock: database lock %s: %v", DatabaseID(cfg), context.DeadlineExceeded)
	if err == nil || err.Error() != wantErr {
		t.Fatalf("Acquire() error = %v, want %q", err, wantErr)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Acquire() error must wrap context.DeadlineExceeded: %v", err)
	}

	helper.kill()
	ctx2, cancel2 := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel2()
	release, err = Acquire(ctx2, cfg, dirB)
	if err != nil {
		t.Fatalf("Acquire() after helper exit: %v", err)
	}
	release()
}

func TestAcquireDifferentDatabasesIndependent(t *testing.T) {
	isolateDataDir(t)
	dirA := t.TempDir()
	dirB := t.TempDir()
	cfgA := testConfig(".", "NAV_ONE")
	cfgB := testConfig(".", "NAV_TWO")
	if DatabaseID(cfgA) == DatabaseID(cfgB) {
		t.Fatal("test precondition: database IDs must differ")
	}

	helper := startNavlockHelper(t, cfgA, dirA, dirA)
	_ = helper

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	release, err := Acquire(ctx, cfgB, dirB)
	if err != nil {
		t.Fatalf("Acquire() for an independent database failed: %v", err)
	}
	release()
}

func TestAcquireSharedExportFolderDifferentDatabases(t *testing.T) {
	isolateDataDir(t)
	repo := t.TempDir()
	initGitRepo(t, repo)
	sub := filepath.Join(repo, "nested", "export")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	canonRoot := canonicalForTest(t, repo)
	cfgA := testConfig(".", "NAV_EXPORT_A")
	cfgB := testConfig(".", "NAV_EXPORT_B")

	helper := startNavlockHelper(t, cfgA, repo, repo)
	_ = helper

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	release, err := Acquire(ctx, cfgB, sub)
	if release != nil {
		release()
		t.Fatal("Acquire() returned a release function on error")
	}
	wantErr := fmt.Sprintf("navlock: worktree lock %s: %v", canonRoot, context.DeadlineExceeded)
	if err == nil || err.Error() != wantErr {
		t.Fatalf("Acquire() error = %v, want %q", err, wantErr)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Acquire() error must wrap context.DeadlineExceeded: %v", err)
	}

	// The failed worktree lock must release the database lock acquired first.
	ctx2, cancel2 := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel2()
	release, err = Acquire(ctx2, cfgB, "")
	if err != nil {
		t.Fatalf("database lock was not released after worktree lock failure: %v", err)
	}
	release()
}

func TestAcquireReleasedOnProcessCrash(t *testing.T) {
	isolateDataDir(t)
	dir := t.TempDir()
	cfg := testConfig(".", "NAV_CRASH")

	helper := startNavlockHelper(t, cfg, dir, dir)

	lockDir, err := DataDir()
	if err != nil {
		t.Fatal(err)
	}
	lockPath := filepath.Join(lockDir, "locks", "database-"+DatabaseID(cfg)+".lock")
	if _, err := os.Stat(lockPath); err != nil {
		t.Fatalf("lock file %s was not created: %v", lockPath, err)
	}

	helper.kill()
	if err := helper.waitErr(); err == nil {
		t.Fatal("killed helper process exited successfully, want non-nil wait error")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	release, err := Acquire(ctx, cfg, dir)
	if err != nil {
		t.Fatalf("Acquire() after helper crash: %v", err)
	}
	release()
}

func TestAcquireCancellationAndReacquire(t *testing.T) {
	isolateDataDir(t)
	dir := t.TempDir()
	cfg := testConfig(".", "NAV_CANCEL")

	helper := startNavlockHelper(t, cfg, dir, dir)

	ctx, cancel := context.WithCancel(context.Background())
	type result struct {
		release func()
		err     error
	}
	results := make(chan result, 1)
	go func() {
		release, err := Acquire(ctx, cfg, dir)
		results <- result{release: release, err: err}
	}()
	time.Sleep(100 * time.Millisecond)
	cancel()

	var res result
	select {
	case res = <-results:
	case <-time.After(3 * time.Second):
		t.Fatal("Acquire() did not return after context cancellation")
	}
	if res.release != nil {
		res.release()
		t.Fatal("Acquire() returned a release function on cancellation")
	}
	wantErr := fmt.Sprintf("navlock: database lock %s: %v", DatabaseID(cfg), context.Canceled)
	if res.err == nil || res.err.Error() != wantErr {
		t.Fatalf("Acquire() error = %v, want %q", res.err, wantErr)
	}
	if !errors.Is(res.err, context.Canceled) {
		t.Fatalf("Acquire() error must wrap context.Canceled: %v", res.err)
	}

	// An already cancelled context must fail even when the lock is free.
	helper.kill()
	canceledCtx, cancelCanceled := context.WithCancel(context.Background())
	cancelCanceled()
	release, err := Acquire(canceledCtx, cfg, dir)
	if release != nil {
		release()
		t.Fatal("Acquire() returned a release function for a cancelled context")
	}
	if err == nil || err.Error() != wantErr {
		t.Fatalf("Acquire(cancelled) error = %v, want %q", err, wantErr)
	}

	ctx2, cancel2 := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel2()
	release, err = Acquire(ctx2, cfg, dir)
	if err != nil {
		t.Fatalf("Acquire() after cancellation: %v", err)
	}
	release()
	release() // repeated release must be a no-op

	ctx3, cancel3 := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel3()
	release, err = Acquire(ctx3, cfg, dir)
	if err != nil {
		t.Fatalf("re-Acquire() after release: %v", err)
	}
	release()
}

func TestAcquireTimeout(t *testing.T) {
	isolateDataDir(t)
	dir := t.TempDir()
	cfg := testConfig(".", "NAV_TIMEOUT")
	cfg.TimeoutSeconds = 1

	helper := startNavlockHelper(t, cfg, dir, dir)
	_ = helper

	start := time.Now()
	release, err := Acquire(context.Background(), cfg, dir)
	elapsed := time.Since(start)
	if release != nil {
		release()
		t.Fatal("Acquire() returned a release function on timeout")
	}
	wantErr := fmt.Sprintf("navlock: database lock %s: %v", DatabaseID(cfg), ErrTimeout)
	if err == nil || err.Error() != wantErr {
		t.Fatalf("Acquire() error = %v, want %q", err, wantErr)
	}
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("Acquire() error must wrap ErrTimeout: %v", err)
	}
	if elapsed < 900*time.Millisecond || elapsed > 3*time.Second {
		t.Fatalf("Acquire() timeout elapsed = %v, want about 1s", elapsed)
	}
}
