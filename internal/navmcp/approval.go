package navmcp

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"

	"prereviewcal/internal/finsql"
	"prereviewcal/internal/i18n"
	"prereviewcal/internal/navsync"
)

// approvalRecord binds a human decision to one exact plan. Digest covers the
// full serialized plan, so any change to its actions, flags or request voids it.
type approvalRecord struct {
	PlanID    string    `json:"planId"`
	Digest    string    `json:"digest"`
	Workspace string    `json:"workspace"`
	Mode      string    `json:"mode"`
	Created   time.Time `json:"created"`
	Expires   time.Time `json:"expires"`
}

// approvalStore keeps records in the private NAV Sync data directory, outside
// the repository. The agent never writes here through the protocol.
type approvalStore struct{ dir string }

func planDigest(p navsync.Plan) (string, error) {
	data, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

func (a approvalStore) grant(p navsync.Plan, now time.Time) error {
	digest, err := planDigest(p)
	if err != nil {
		return err
	}
	rec := approvalRecord{PlanID: p.PlanID, Digest: digest, Workspace: p.Workspace, Mode: p.Request.Mode, Created: now.UTC(), Expires: p.Expires}
	data, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(a.dir, 0o700); err != nil {
		return err
	}
	a.prune(now)
	return writePrivate(filepath.Join(a.dir, p.PlanID+".json"), data)
}

// prune deletes records that have expired or cannot be read. Such a record can
// never authorize a plan again, so keeping it would only accumulate files.
func (a approvalStore) prune(now time.Time) {
	entries, err := os.ReadDir(a.dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		path := filepath.Join(a.dir, e.Name())
		data, err := os.ReadFile(path)
		var rec approvalRecord
		if err == nil && json.Unmarshal(data, &rec) == nil && now.Before(rec.Expires) {
			continue
		}
		_ = os.Remove(path)
	}
}

// allows is the Authorize check. The plan's own approved fields are never
// consulted: only a matching record written by the interactive command counts.
func (a approvalStore) allows(p navsync.Plan, now time.Time) bool {
	if !validID(p.PlanID) {
		return false
	}
	a.prune(now)
	data, err := os.ReadFile(filepath.Join(a.dir, p.PlanID+".json"))
	if err != nil {
		return false
	}
	var rec approvalRecord
	if json.Unmarshal(data, &rec) != nil {
		return false
	}
	digest, err := planDigest(p)
	if err != nil {
		return false
	}
	return rec.PlanID == p.PlanID && rec.Digest == digest && rec.Workspace == p.Workspace &&
		rec.Mode == p.Request.Mode && now.Before(rec.Expires) && now.Before(p.Expires)
}

func writePrivate(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".approval-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.Write(data); err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// approve shows a saved plan on stderr and records approval only when the
// person types the exact phrase "APPROVE <planId>" on an interactive stdin.
func approve(c core, store approvalStore, planID string, in io.Reader, stderr io.Writer, lang string, interactive bool) error {
	p, err := c.GetPlan(planID)
	if err != nil {
		var ne *navsync.Error
		if errors.As(err, &ne) {
			return exitError{ExitUsage, ne.Message}
		}
		return fail(lang, ExitFailed, i18n.MsgNavMCPInternal)
	}
	printPlan(stderr, lang, p)
	ran, err := executed(c, planID)
	if err != nil {
		return fail(lang, ExitFailed, i18n.MsgNavMCPInternal)
	}
	now := time.Now()
	switch {
	case !p.CanApply:
		return fail(lang, ExitNotApproved, i18n.MsgNavMCPApproveNotApply)
	case ran:
		return fail(lang, ExitNotApproved, i18n.MsgNavMCPApproveExecuted)
	case !now.Before(p.Expires):
		return fail(lang, ExitNotApproved, i18n.MsgNavMCPApproveExpired)
	case !interactive:
		return fail(lang, ExitUsage, i18n.MsgNavMCPApproveTerminal)
	}
	fmt.Fprintln(stderr, i18n.Format(lang, i18n.MsgNavMCPApprovePrompt, planID))
	line, _ := bufio.NewReader(in).ReadString('\n')
	if strings.Trim(line, "\r\n") != "APPROVE "+planID {
		return fail(lang, ExitNotApproved, i18n.MsgNavMCPApproveRefused)
	}
	// The prompt may have waited past the deadline, so the clock is read again.
	now = time.Now()
	if !now.Before(p.Expires) {
		return fail(lang, ExitNotApproved, i18n.MsgNavMCPApproveExpired)
	}
	if err := store.grant(p, now); err != nil {
		return fail(lang, ExitFailed, i18n.MsgNavMCPInternal)
	}
	fmt.Fprintln(stderr, i18n.Format(lang, i18n.MsgNavMCPApproveSaved, planID, p.Expires.UTC().Format(time.RFC3339)))
	return nil
}

// executed reports whether an operation already exists for the plan. Such a
// plan has run, or is running, and must not be approved again.
func executed(c core, planID string) (bool, error) {
	_, err := c.Operation(planID)
	if err == nil {
		return true, nil
	}
	var ne *navsync.Error
	if errors.As(err, &ne) && ne.Code == i18n.NavSyncCodeNotFound {
		return false, nil
	}
	return false, err
}

// safeText escapes control and format characters, including ANSI escapes and
// bidirectional overrides, so that untrusted plan text cannot hide content or
// control the terminal.
func safeText(s string) string {
	var b strings.Builder
	for _, r := range s {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r) {
			fmt.Fprintf(&b, `\u%04X`, r)
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func printPlan(w io.Writer, lang string, p navsync.Plan) {
	expires := p.Expires.UTC().Format(time.RFC3339)
	fmt.Fprintln(w, i18n.Format(lang, i18n.MsgNavMCPApproveHeader, safeText(p.PlanID), safeText(p.Request.Mode), safeText(p.Database), safeText(p.Branch), safeText(p.Workspace), expires, strconv.FormatBool(p.CanApply)))
	fmt.Fprintf(w, "  server=%s HEAD=%s base=%s@%s backupId=%s resolve=%d\n", safeText(p.Server), safeText(p.HeadSHA), safeText(p.BaseRef), safeText(p.BaseTipSHA), safeText(p.Request.BackupID), len(p.Request.Resolve))
	forced := map[finsql.ObjectKey]bool{}
	for _, k := range p.Request.Resolve {
		forced[k] = true
	}
	for _, a := range p.Actions {
		modified := "-"
		if a.Modified != nil {
			modified = strconv.FormatBool(*a.Modified)
		}
		fmt.Fprintf(w, "  %s %d  %s  %s  selected=%t  path=%q  name=%q Modified=%s compile=%t schema=%s indexDiff=%t outsideBranch=%t resolveForced=%t\n",
			safeText(a.Key.Type), a.Key.ID, safeText(a.Action), safeText(a.Code), a.Selected, a.Path, a.Name, modified, a.Compile, safeText(a.SchemaSync), a.IndexDiff, a.OutsideBranch, forced[a.Key])
	}
}

// isTerminal is a heuristic: a character device on stdin. It stops a pipe fed
// by a process driving the agent from supplying the approval phrase.
func isTerminal(in io.Reader) bool {
	f, ok := in.(*os.File)
	if !ok {
		return false
	}
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}
