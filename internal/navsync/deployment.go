package navsync

import (
	"context"
	"path/filepath"
	"strings"
	"time"

	"prereviewcal/internal/config"
	"prereviewcal/internal/finsql"
	"prereviewcal/internal/navlock"
)

// DeploymentBranch only inspects the journal and Git identity. Projects that
// have never used NAV Sync keep the original compile-on-save behavior.
func DeploymentBranch(workspace string, cfg *config.Config) (branch, dbBranch string, err error) {
	journal, err := deploymentStore(cfg)
	if err != nil {
		return "", "", err
	}
	st, err := journal.load()
	if err != nil {
		return "", "", err
	}
	if st.Active == "" && len(st.Objects) == 0 {
		return "", "unknown", nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := gitCommand(ctx, workspace, "rev-parse", "--path-format=absolute", "--git-common-dir")
	data, err := cmd.Output()
	if err != nil {
		return "", "mixed", err
	}
	common, err := filepath.EvalSymlinks(filepath.FromSlash(strings.TrimSpace(string(data))))
	if err != nil {
		return "", "mixed", err
	}
	// symbolic-ref exits 1 on a detached HEAD, which is reported as "" rather
	// than as the literal name "HEAD".
	name := ""
	if out, err := gitCommand(ctx, workspace, "symbolic-ref", "--quiet", "--short", "HEAD").Output(); err == nil {
		name = strings.TrimSpace(string(out))
	}
	return name, branchLabel(common, st, cfg.NavSync.EffectiveBaseRef()), nil
}

func deploymentStore(cfg *config.Config) (store, error) {
	dir, err := navlock.DataDir()
	if err != nil {
		return store{}, err
	}
	return store{filepath.Join(dir, navlock.DatabaseID(navlock.Profile(cfg.Finsql, cfg.NavSync)))}, nil
}

// Invalidate is called under the shared lock after a legacy write. Retain the
// actual deployment set for Switch but require a new comparison of this key.
func Invalidate(cfg *config.Config, k finsql.ObjectKey) error {
	journal, err := deploymentStore(cfg)
	if err != nil {
		return err
	}
	st, err := journal.load()
	if err != nil {
		return err
	}
	rec, ok := st.Objects[objectID(k)]
	if !ok {
		return nil
	}
	rec.RowVersion = ""
	rec.DBHash = ""
	rec.Source = "external"
	st.Objects[objectID(k)] = rec
	return journal.save(&st)
}
