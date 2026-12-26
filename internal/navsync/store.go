package navsync

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"prereviewcal/internal/finsql"
)

const format = 1

func digest(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }
func fingerprint(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return digest(string(b))
}
func id() string { var b [16]byte; rand.Read(b[:]); return hex.EncodeToString(b[:]) }
func validID(s string) bool {
	_, err := hex.DecodeString(s)
	return len(s) == 32 && err == nil && strings.ToLower(s) == s
}
func objectID(k finsql.ObjectKey) string { return fmt.Sprintf("%s-%d", k.Type, k.ID) }

// Hash pairs belong to a worktree/branch. The last deployment is global per DB.
type pair struct{ File, DB string }
type record struct {
	Key                                          finsql.ObjectKey
	Branch, Repository, Worktree, Commit, Source string
	DBHash, RowVersion                           string
	Modified, Compiled                           bool
}
type state struct {
	Partial  bool
	Version  int
	Revision uint64
	Active   string
	Objects  map[string]record
	Pairs    map[string]pair
	// Initial SQL versions for objects without a verified file/database pair.
	Baseline map[string]string `json:",omitempty"`
}
type savedPlan struct {
	Plan                         Plan
	Owner, ConfigHash, CommonDir string
}
type archive struct {
	Owner, Workspace string
	Result           Result
	// CommonDir identifies the repository that owned the operation's writes.
	// Archives written before this field existed leave it empty.
	CommonDir string `json:",omitempty"`
}
type store struct{ dir string }

func (s store) load() (state, error) {
	var st state
	err := loadJSON(filepath.Join(s.dir, "state.json"), &st)
	if errors.Is(err, fs.ErrNotExist) {
		return state{Version: format, Objects: map[string]record{}, Pairs: map[string]pair{}}, nil
	}
	if err != nil {
		return state{}, err
	}
	if st.Version != format || st.Objects == nil || st.Pairs == nil || (st.Active != "" && !validID(st.Active)) {
		return state{}, errors.New("invalid NAV Sync state")
	}
	return st, nil
}

func (s store) save(st *state) error {
	st.Revision++
	return saveJSON(filepath.Join(s.dir, "state.json"), st)
}

func (s store) path(kind, token string) string {
	// Invalid input must not even select an existing file.
	if !validID(token) {
		return ""
	}
	return filepath.Join(s.dir, kind, token+".json")
}
func (s store) snapshot(token string, key finsql.ObjectKey) string {
	if !validID(token) {
		return ""
	}
	return filepath.Join(s.dir, "copies", token, digest(objectID(key))+".txt")
}

func loadJSON(path string, target any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, target)
}
func saveJSON(path string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return privateWrite(path, data)
}
func privateWrite(path string, data []byte) error {
	if path == "" {
		return fs.ErrInvalid
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	return replace(path, data, 0600)
}

func replace(path string, data []byte, mode fs.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".navsync-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.Write(data); err == nil {
		err = tmp.Chmod(mode)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return renameWithRetry(tmp.Name(), path)
}

// renameWithRetry retries a rename that Windows refuses while another process
// holds the destination open (sharing violation) or while it is read-only. A
// short bounded backoff is enough for editors and indexers to release the file.
func renameWithRetry(from, to string) error {
	const attempts = 6
	var err error
	for i := 0; i < attempts; i++ {
		if err = os.Rename(from, to); err == nil {
			return nil
		}
		if !retryableRenameError(err) {
			return err
		}
		if info, statErr := os.Stat(to); statErr == nil && info.Mode().Perm()&0o200 == 0 {
			_ = os.Chmod(to, 0o600)
		}
		time.Sleep(time.Duration(i+1) * 15 * time.Millisecond)
	}
	return err
}

// Purge only known, expired artifacts, under the database lock.
func (s store) prune(now time.Time, active string) {
	for _, kind := range []string{"plans", "operations", "copies"} {
		dir := filepath.Join(s.dir, kind)
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			token := strings.TrimSuffix(e.Name(), ".json")
			if !validID(token) || token == active || e.Type()&fs.ModeSymlink != 0 {
				continue
			}
			info, err := e.Info()
			if err != nil || now.Sub(info.ModTime()) < 30*24*time.Hour {
				continue
			}
			if kind == "copies" && e.IsDir() && e.Name() == token {
				copies := filepath.Join(dir, token)
				files, _ := os.ReadDir(copies)
				for _, f := range files {
					name := strings.TrimSuffix(f.Name(), ".txt")
					if _, err := hex.DecodeString(name); err == nil && len(name) == 64 && f.Name() == name+".txt" {
						_ = os.Remove(filepath.Join(copies, f.Name()))
					}
				}
				_ = os.Remove(copies)
			} else if !e.IsDir() && e.Name() == token+".json" {
				_ = os.Remove(filepath.Join(dir, e.Name()))
			}
		}
	}
}

func (s store) history(owner, workspace string, limit int) ([]Result, error) {
	files, err := os.ReadDir(filepath.Join(s.dir, "operations"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	out := []Result{}
	for _, f := range files {
		token := strings.TrimSuffix(f.Name(), ".json")
		if !validID(token) || f.Name() != token+".json" {
			continue
		}
		var a archive
		// A vanished, corrupt or foreign entry must not hide the valid history.
		if err := loadJSON(s.path("operations", token), &a); err != nil {
			continue
		}
		if a.Workspace == workspace && a.Owner == owner {
			out = append(out, a.Result)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Started.After(out[j].Started) })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}
