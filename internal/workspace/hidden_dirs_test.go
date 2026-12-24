package workspace

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

const holdingDivisionFile = "t50070 - Holding Division.txt"

func hiddenDirTable(id int, name, pkFields string) string {
	return fmt.Sprintf(`OBJECT Table %d %s
{
  FIELDS
  {
    { 1   ;   ;Code                ;Code20         }
    { 2   ;   ;Name                ;Text50         }
  }
  KEYS
  {
    {    ;%s ;Clustered=Yes }
  }
  CODE
  {
    BEGIN
    END.
  }
}
`, id, name, pkFields)
}

// writeHiddenDirLayout creates a temporary export under .cline (two-field
// primary key) next to the real object under Store (one-field primary key).
// ".cline" sorts before "Store", so only skipping hidden directories lets the
// real object win. It returns the path of the real object.
func writeHiddenDirLayout(t *testing.T, root string) string {
	t.Helper()
	writeFile(t, filepath.Join(root, ".cline", "temp", "123", "ref", "NAV", holdingDivisionFile),
		hiddenDirTable(50070, "Holding Division", "Code,Name"))
	winner := filepath.Join(root, "Store", "NAV", holdingDivisionFile)
	writeFile(t, winner, hiddenDirTable(50070, "Holding Division", "Code"))
	return winner
}

type storeLoader struct {
	name string
	load func(t *testing.T, st *Store, dirs ...string) (*Snapshot, error)
}

var storeLoaders = []storeLoader{
	{"LoadDirs", func(t *testing.T, st *Store, dirs ...string) (*Snapshot, error) {
		return st.LoadDirs(dirs...)
	}},
	{"LoadDirsCached", func(t *testing.T, st *Store, dirs ...string) (*Snapshot, error) {
		return st.LoadDirsCached(t.TempDir(), dirs...)
	}},
}

func assertHoldingDivisionWinner(t *testing.T, snap *Snapshot, winner string) {
	t.Helper()
	entry := snap.Entry("Table", 50070)
	if entry == nil || entry.Path != winner {
		t.Fatalf("winning entry = %+v, want path %s", entry, winner)
	}
	ts := snap.TableSchema(50070)
	if ts == nil || len(ts.PrimaryKey) != 1 || ts.PrimaryKey[0] != "Code" {
		t.Fatalf("TableSchema(50070).PrimaryKey = %+v, want [Code]", ts)
	}
	if snap.AmbiguousID("Table", 50070) {
		t.Fatal("Table 50070 must not be ambiguous")
	}
	for _, e := range snap.Entries() {
		if strings.Contains(filepath.ToSlash(e.Path), "/.cline/") {
			t.Fatalf("hidden export leaked into snapshot: %s", e.Path)
		}
	}
}

func TestHiddenDirectoriesDoNotShadowObjects(t *testing.T) {
	for _, l := range storeLoaders {
		t.Run(l.name, func(t *testing.T) {
			root := t.TempDir()
			winner := writeHiddenDirLayout(t, root)
			st := NewStore(txtFileNaming())
			snap, err := l.load(t, st, root)
			if err != nil {
				t.Fatal(err)
			}
			assertHoldingDivisionWinner(t, snap, winner)
		})
	}
}

func TestHiddenDirectoriesInsideSubfolderDoNotShadowObjects(t *testing.T) {
	for _, l := range storeLoaders {
		t.Run(l.name, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, filepath.Join(root, "Store", ".git", holdingDivisionFile),
				hiddenDirTable(50070, "Holding Division", "Code,Name"))
			writeFile(t, filepath.Join(root, "Store", ".prereviewcal", holdingDivisionFile),
				hiddenDirTable(50070, "Holding Division", "Code,Name"))
			winner := filepath.Join(root, "Store", "NAV", holdingDivisionFile)
			writeFile(t, winner, hiddenDirTable(50070, "Holding Division", "Code"))
			st := NewStore(txtFileNaming())
			snap, err := l.load(t, st, root)
			if err != nil {
				t.Fatal(err)
			}
			assertHoldingDivisionWinner(t, snap, winner)
		})
	}
}

func TestNotifyFileChangedIgnoresHiddenDirectories(t *testing.T) {
	root := t.TempDir()
	writeHiddenDirLayout(t, root)
	st := NewStore(txtFileNaming())
	if _, err := st.LoadDirs(root); err != nil {
		t.Fatal(err)
	}
	before := st.Snapshot()

	hidden := filepath.Join(root, ".cline", "temp", "t50071.txt")
	writeFile(t, hidden, hiddenDirTable(50071, "Hidden Export", "Code"))
	snap, changed := st.NotifyFileChanged(hidden)
	if snap.Version() != before.Version() || st.Snapshot() != before {
		t.Fatalf("hidden file republished snapshot: version %d, want %d", snap.Version(), before.Version())
	}
	if len(changed) != 0 {
		t.Fatalf("hidden file reported changed keys: %v", changed)
	}
	if snap.Entry("Table", 50071) != nil {
		t.Fatal("hidden file must not become an entry")
	}

	visible := filepath.Join(root, "Store", "NAV", "t50072 - Visible.txt")
	writeFile(t, visible, hiddenDirTable(50072, "Visible", "Code"))
	snap, changed = st.NotifyFileChanged(visible)
	if snap.Version() != before.Version()+1 {
		t.Fatalf("visible file version = %d, want %d", snap.Version(), before.Version()+1)
	}
	if e := snap.Entry("Table", 50072); e == nil || e.Path != visible {
		t.Fatalf("visible file entry = %+v, want path %s", e, visible)
	}
	if !hasObjectKey(changed, "Table", 50072) {
		t.Fatalf("visible file not reported changed: %v", changed)
	}
}

func TestStoreTracksPath(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "root")
	winner := writeHiddenDirLayout(t, root)
	sibling := filepath.Join(parent, "root2", "t50070.txt")
	writeFile(t, sibling, hiddenDirTable(50070, "Sibling", "Code"))

	st := NewStore(txtFileNaming())
	if _, err := st.LoadDirs(root); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		path string
		want bool
	}{
		{"visible object", winner, true},
		{"visible layout path", filepath.Join(root, "Store", "NAV", "t50070.txt"), true},
		{"hidden export", filepath.Join(root, ".cline", "temp", "t50070.txt"), false},
		{"file in hidden subfolder of visible dir", filepath.Join(root, "Store", ".git", "t50070.txt"), false},
		{"sibling sharing name prefix", sibling, false},
		{"empty path", "", false},
		{"blank path", "   ", false},
	}
	for _, tc := range cases {
		if got := st.TracksPath(tc.path); got != tc.want {
			t.Errorf("TracksPath(%s) [%s] = %v, want %v", tc.path, tc.name, got, tc.want)
		}
	}

	var nilStore *Store
	if nilStore.TracksPath(winner) {
		t.Error("nil Store must not track paths")
	}
	unloaded := NewStore(txtFileNaming())
	if unloaded.TracksPath(winner) {
		t.Error("Store without LoadDirs must not track paths")
	}
}

func TestHiddenNamedRootIsIndexed(t *testing.T) {
	root := filepath.Join(t.TempDir(), ".dot-root")
	visible := filepath.Join(root, "NAV", "t50070 - Holding Division.txt")
	writeFile(t, visible, hiddenDirTable(50070, "Holding Division", "Code"))
	hidden := filepath.Join(root, ".cline", "t50070 - Holding Division.txt")
	writeFile(t, hidden, hiddenDirTable(50070, "Holding Division", "Code,Name"))

	for _, l := range storeLoaders {
		t.Run(l.name, func(t *testing.T) {
			st := NewStore(txtFileNaming())
			snap, err := l.load(t, st, root)
			if err != nil {
				t.Fatal(err)
			}
			if e := snap.Entry("Table", 50070); e == nil || e.Path != visible {
				t.Fatalf("winning entry = %+v, want path %s", e, visible)
			}
			if snap.AmbiguousID("Table", 50070) {
				t.Fatal("Table 50070 must not be ambiguous")
			}
			if !st.TracksPath(visible) {
				t.Errorf("TracksPath(%s) = false, want true", visible)
			}
			if st.TracksPath(hidden) {
				t.Errorf("TracksPath(%s) = true, want false", hidden)
			}
		})
	}
}

func TestDottedFolderNamesAreIndexed(t *testing.T) {
	root := t.TempDir()
	yearDir := filepath.Join(root, "NAV.2017", "t50072 - Dotted Year.txt")
	versionDir := filepath.Join(root, "v1.0", "t50073 - Dotted Version.txt")
	writeFile(t, yearDir, hiddenDirTable(50072, "Dotted Year", "Code"))
	writeFile(t, versionDir, hiddenDirTable(50073, "Dotted Version", "Code"))

	for _, l := range storeLoaders {
		t.Run(l.name, func(t *testing.T) {
			st := NewStore(txtFileNaming())
			snap, err := l.load(t, st, root)
			if err != nil {
				t.Fatal(err)
			}
			if e := snap.Entry("Table", 50072); e == nil || e.Path != yearDir {
				t.Fatalf("NAV.2017 entry = %+v, want path %s", e, yearDir)
			}
			if e := snap.Entry("Table", 50073); e == nil || e.Path != versionDir {
				t.Fatalf("v1.0 entry = %+v, want path %s", e, versionDir)
			}
			if snap.AmbiguousID("Table", 50072) || snap.AmbiguousID("Table", 50073) {
				t.Fatal("dotted folder objects must not be ambiguous")
			}
			if !st.TracksPath(yearDir) || !st.TracksPath(versionDir) {
				t.Fatal("TracksPath must accept files in dotted (non-hidden) folders")
			}
		})
	}
}

func TestRelativeRootDotIsIndexed(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "t50074 - Top Level.txt"), hiddenDirTable(50074, "Top Level", "Code"))
	nested := filepath.Join(root, "NAV", "t50075 - Nested.txt")
	writeFile(t, nested, hiddenDirTable(50075, "Nested", "Code"))
	writeFile(t, filepath.Join(root, ".cline", "t50075 - Nested.txt"), hiddenDirTable(50075, "Nested", "Code,Name"))
	t.Chdir(root)

	for _, l := range storeLoaders {
		t.Run(l.name, func(t *testing.T) {
			st := NewStore(txtFileNaming())
			snap, err := l.load(t, st, ".")
			if err != nil {
				t.Fatal(err)
			}
			if e := snap.Entry("Table", 50074); e == nil || e.Path != "t50074 - Top Level.txt" {
				t.Fatalf("top-level entry = %+v, want path t50074 - Top Level.txt", e)
			}
			if e := snap.Entry("Table", 50075); e == nil || e.Path != filepath.Join("NAV", "t50075 - Nested.txt") {
				t.Fatalf("nested entry = %+v, want path NAV/t50075 - Nested.txt", e)
			}
			if snap.AmbiguousID("Table", 50075) {
				t.Fatal("Table 50075 must not be ambiguous")
			}
			if !st.TracksPath(nested) {
				t.Errorf("TracksPath(%s) = false, want true", nested)
			}
		})
	}
}
