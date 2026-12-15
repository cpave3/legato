package codeevalrelease

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// placeVersion puts a fake release of version into f, as Fetch and Place do.
func placeVersion(t *testing.T, f Folder, version string) string {
	t.Helper()
	if err := os.MkdirAll(f.Root, 0o755); err != nil {
		t.Fatal(err)
	}
	work, err := os.MkdirTemp(f.Root, ".fetch-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(work)
	dir := filepath.Join(work, "release")
	for name, body := range map[string]string{
		"codeeval":                  "binary " + version,
		"legato-hook/HOOK.yaml":     "hook " + version,
		"legato-plugin/PLUGIN.yaml": "plugin " + version,
	} {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	path, err := f.Place(Fetched{Dir: dir, Asset: "a.tar.gz", SHA256: "abc"}, version)
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func TestPlaceMarksTheVersionAsLegatosOwn(t *testing.T) {
	t.Parallel()
	f := Folder{Root: filepath.Join(t.TempDir(), "codeeval")}
	path := placeVersion(t, f, "0.11.0")
	if path != filepath.Join(f.Root, "0.11.0") {
		t.Fatalf("placed at %s", path)
	}
	if !f.Owned("0.11.0") {
		t.Fatal("a placed version is not marked as Legato's")
	}
	if got := f.Versions(); len(got) != 1 || got[0] != "0.11.0" {
		t.Fatalf("Versions = %v", got)
	}
}

func TestPlaceRefusesAFolderLegatoDidNotInstall(t *testing.T) {
	t.Parallel()
	f := Folder{Root: filepath.Join(t.TempDir(), "codeeval")}
	if err := os.MkdirAll(filepath.Join(f.Root, "0.11.0"), 0o755); err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(f.Root, ".fetch-x", "release")
	_ = os.MkdirAll(work, 0o755)
	if _, err := f.Place(Fetched{Dir: work}, "0.11.0"); !errors.Is(err, ErrNotOurs) {
		t.Fatalf("Place over a hand-made folder: %v", err)
	}
	if f.Owned("0.11.0") || len(f.Versions()) != 0 {
		t.Fatal("a hand-made folder counted as Legato's")
	}
}

func TestInspectTellsLegatosInstallFromAHandMadeOne(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	f := Folder{Root: filepath.Join(root, "codeeval")}
	if c, err := f.Inspect(); err != nil || c.Exists {
		t.Fatalf("Inspect of nothing = %+v, %v", c, err)
	}
	path := placeVersion(t, f, "0.11.0")
	if err := f.Switch(path); err != nil {
		t.Fatal(err)
	}
	c, err := f.Inspect()
	if err != nil || !c.Exists || !c.Link || !c.Managed || c.Version != "0.11.0" || c.Resolved != path {
		t.Fatalf("Inspect of Legato's = %+v, %v", c, err)
	}
	if target, _ := os.Readlink(f.Current()); target != "0.11.0" {
		t.Fatalf("the link is %q, want the relative 0.11.0", target)
	}

	checkout := filepath.Join(root, "Projects", "code-evaluator", "bin")
	_ = os.MkdirAll(checkout, 0o755)
	if err := os.Remove(f.Current()); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(checkout, f.Current()); err != nil {
		t.Fatal(err)
	}
	c, err = f.Inspect()
	if err != nil || !c.Exists || c.Managed || c.Resolved != checkout {
		t.Fatalf("Inspect of a link to a checkout = %+v, %v", c, err)
	}

	hashDir := filepath.Join(f.Root, "06e7107")
	_ = os.MkdirAll(hashDir, 0o755)
	_ = os.Remove(f.Current())
	_ = os.Symlink("06e7107", f.Current())
	if c, _ := f.Inspect(); c.Managed || c.Version != "" {
		t.Fatalf("a hash-named hand install counted as Legato's: %+v", c)
	}
}

func TestSwitchRefusesToReplaceARealFolder(t *testing.T) {
	t.Parallel()
	f := Folder{Root: filepath.Join(t.TempDir(), "codeeval")}
	path := placeVersion(t, f, "0.11.0")
	if err := os.Mkdir(f.Current(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := f.Switch(path); !errors.Is(err, ErrCurrentIsFolder) {
		t.Fatalf("Switch over a folder: %v", err)
	}
}

// A hook that starts while current is switched reads every file from one
// version: it resolves current once, and each version's folder is whole
// before the switch and is never changed after.
func TestAHookDuringTheSwitchSeesOneVersionInFull(t *testing.T) {
	t.Parallel()
	f := Folder{Root: filepath.Join(t.TempDir(), "codeeval")}
	a, b := placeVersion(t, f, "0.10.0"), placeVersion(t, f, "0.11.0")
	if err := f.Switch(a); err != nil {
		t.Fatal(err)
	}
	var stop atomic.Bool
	var mixed, gone, reads atomic.Int64
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for !stop.Load() {
				// What a hook does: resolve the path once, then read.
				dir, err := filepath.EvalSymlinks(f.Current())
				if err != nil {
					gone.Add(1)
					continue
				}
				bin, err1 := os.ReadFile(filepath.Join(dir, "codeeval"))
				hook, err2 := os.ReadFile(filepath.Join(dir, "legato-hook", "HOOK.yaml"))
				if err1 != nil || err2 != nil {
					gone.Add(1)
					continue
				}
				reads.Add(1)
				if string(bin)[len("binary "):] != string(hook)[len("hook "):] {
					mixed.Add(1)
				}
			}
		}()
	}
	deadline := time.Now().Add(300 * time.Millisecond)
	for i := 0; time.Now().Before(deadline); i++ {
		target := a
		if i%2 == 0 {
			target = b
		}
		if err := f.Switch(target); err != nil {
			t.Fatal(err)
		}
	}
	stop.Store(true)
	wg.Wait()
	if reads.Load() == 0 {
		t.Fatal("no reads happened")
	}
	if mixed.Load() != 0 || gone.Load() != 0 {
		t.Fatalf("of %d reads, %d mixed two versions and %d found no current", reads.Load(), mixed.Load(), gone.Load())
	}
}

func TestPruneRemovesOnlyLegatosVersionsOutsideKeep(t *testing.T) {
	t.Parallel()
	f := Folder{Root: filepath.Join(t.TempDir(), "codeeval")}
	for _, v := range []string{"0.9.0", "0.10.0", "0.11.0", "0.12.0"} {
		placeVersion(t, f, v)
	}
	manual := filepath.Join(f.Root, "06e7107")
	_ = os.MkdirAll(manual, 0o755)
	removed, err := f.Prune(map[string]bool{"0.12.0": true, "0.11.0": true, "0.9.0": true})
	if err != nil {
		t.Fatal(err)
	}
	if len(removed) != 1 || removed[0] != "0.10.0" {
		t.Fatalf("removed %v", removed)
	}
	if got := f.Versions(); len(got) != 3 || got[0] != "0.12.0" || got[2] != "0.9.0" {
		t.Fatalf("Versions after prune = %v (newest first)", got)
	}
	if _, err := os.Stat(manual); err != nil {
		t.Fatal("prune removed a folder Legato did not install")
	}
	entries, _ := os.ReadDir(f.Root)
	for _, e := range entries {
		if len(e.Name()) > 6 && e.Name()[:7] == ".trash-" {
			t.Fatalf("prune left %s", e.Name())
		}
	}
}

func TestStateRoundTripsAndStartsEmpty(t *testing.T) {
	t.Parallel()
	f := Folder{Root: filepath.Join(t.TempDir(), "codeeval")}
	st, err := f.ReadState()
	if err != nil || st.Previous != "" {
		t.Fatalf("ReadState of nothing = %+v, %v", st, err)
	}
	want := State{Previous: "0.10.0", Held: "0.12.0", Pinned: "/x", LastCheck: time.Unix(100, 0).UTC(), Latest: "0.12.0", Error: "boom", ErrorVersion: "0.12.0"}
	if err := f.WriteState(want); err != nil {
		t.Fatal(err)
	}
	got, err := f.ReadState()
	if err != nil || got != want {
		t.Fatalf("ReadState = %+v, %v; want %+v", got, err, want)
	}
}

func TestReplaceLinkSwapsALinkInPlace(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	link := filepath.Join(dir, "hooks", "codeeval")
	if err := ReplaceLink(link, "/a"); err != nil {
		t.Fatal(err)
	}
	if err := ReplaceLink(link, "/b"); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.Readlink(link); got != "/b" {
		t.Fatalf("link = %q", got)
	}
	if entries, _ := os.ReadDir(filepath.Dir(link)); len(entries) != 1 {
		t.Fatalf("left %v", entries)
	}
}

func TestLockIsHeldByOneAtATime(t *testing.T) {
	t.Parallel()
	f := Folder{Root: filepath.Join(t.TempDir(), "codeeval")}
	unlock, err := f.Lock()
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan struct{})
	go func() {
		u, err := f.Lock()
		if err == nil {
			u()
		}
		close(got)
	}()
	select {
	case <-got:
		t.Fatal("a second Lock did not wait")
	case <-time.After(50 * time.Millisecond):
	}
	unlock()
	<-got
}

// A link named as a version is not a version Legato placed, even when it
// leads to one.
func TestOwnedRefusesALinkNamedAsAVersion(t *testing.T) {
	t.Parallel()
	elsewhere := Folder{Root: t.TempDir()}
	placeVersion(t, elsewhere, "0.11.0")
	f := Folder{Root: t.TempDir()}
	if err := os.Symlink(elsewhere.VersionDir("0.11.0"), f.VersionDir("0.11.0")); err != nil {
		t.Fatal(err)
	}
	if f.Owned("0.11.0") {
		t.Fatal("a link to another folder's version counted as Legato's own")
	}
}

// Leftovers clears what an interrupted fetch or prune left, and nothing
// else.
func TestLeftoversClearsOnlyFetchesAndTrash(t *testing.T) {
	t.Parallel()
	f := Folder{Root: t.TempDir()}
	for _, name := range []string{".fetch-1", ".trash-0.9.0-x", ".current.replaced-1", "06e7107"} {
		_ = os.MkdirAll(filepath.Join(f.Root, name), 0o755)
	}
	f.Leftovers()
	entries, _ := os.ReadDir(f.Root)
	var left []string
	for _, e := range entries {
		left = append(left, e.Name())
	}
	if strings.Join(left, " ") != ".current.replaced-1 06e7107" {
		t.Fatalf("left %v", left)
	}
}
