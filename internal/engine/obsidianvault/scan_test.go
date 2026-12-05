package obsidianvault_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/obsidianvault"
)

func paths(files []obsidianvault.File) []string {
	var out []string
	for _, f := range files {
		out = append(out, f.Path)
	}
	return out
}

func scan(t *testing.T, v *obsidianvault.Vault, known map[string]obsidianvault.ChangeKey) obsidianvault.ScanResult {
	t.Helper()
	res, err := v.Scan(known)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// keys is what a caller would remember from a scan.
func keys(res obsidianvault.ScanResult) map[string]obsidianvault.ChangeKey {
	out := map[string]obsidianvault.ChangeKey{}
	for _, f := range append(slices.Clone(res.New), res.Changed...) {
		out[f.Path] = f.Key
	}
	return out
}

func TestScanListsPagesAndSkipsWhatIsNotOne(t *testing.T) {
	t.Parallel()
	vault := t.TempDir()
	outside := t.TempDir()
	root := mkdir(t, vault, "Legato")
	v := obsidianvault.New(vault, "Legato", obsidianvault.Options{MaxBytes: 4})
	write(t, root, "a.md", "a")
	write(t, root, "Notes/Daily/b.md", "b")
	write(t, root, "Upper.MD", "u")
	write(t, root, "big.md", "12345")
	write(t, root, "image.png", "")
	write(t, root, "notes.txt", "")
	write(t, root, ".hidden.md", "")
	write(t, root, ".obsidian/workspace.md", "")
	write(t, root, ".trash/old.md", "")
	write(t, outside, "out.md", "o")
	mkdir(t, root, "folder.md")
	symlink(t, filepath.Join(root, "a.md"), filepath.Join(root, "inside.md"))
	symlink(t, filepath.Join(outside, "out.md"), filepath.Join(root, "Notes/outside.md"))
	symlink(t, outside, filepath.Join(root, "away"))
	symlink(t, root, filepath.Join(root, "Notes/loop"))
	symlink(t, filepath.Join(outside, "out.md"), filepath.Join(root, "link.txt"))
	if err := syscall.Mkfifo(filepath.Join(root, "fifo.md"), 0o644); err != nil {
		t.Fatal(err)
	}

	res := scan(t, v, nil)
	if got, want := paths(res.New), []string{"Notes/Daily/b.md", "Upper.MD", "a.md"}; !slices.Equal(got, want) {
		t.Errorf("New = %v, want %v", got, want)
	}
	want := []obsidianvault.Skip{
		{Path: "Notes/loop", Reason: obsidianvault.SkipSymlink},
		{Path: "Notes/outside.md", Reason: obsidianvault.SkipSymlink},
		{Path: "away", Reason: obsidianvault.SkipSymlink},
		{Path: "big.md", Reason: obsidianvault.SkipTooLarge},
		{Path: "inside.md", Reason: obsidianvault.SkipSymlink},
	}
	if !slices.Equal(res.Skipped, want) {
		t.Errorf("Skipped = %v, want %v", res.Skipped, want)
	}
	if len(res.Changed) != 0 || len(res.Gone) != 0 {
		t.Errorf("Changed %v, Gone %v on a first scan", res.Changed, res.Gone)
	}
	page, err := v.Read("a.md")
	if err != nil || res.New[2].Key != page.Key {
		t.Errorf("a.md's scan key %+v, its read key %+v (%v)", res.New[2].Key, page.Key, err)
	}
}

func TestScanReportsChangedAndGonePages(t *testing.T) {
	t.Parallel()
	v, root := newVault(t, "")
	same := write(t, root, "same.md", "same")
	older := write(t, root, "older.md", "one")
	gone := write(t, root, "gone.md", "x")
	known := keys(scan(t, v, nil))

	info, err := os.Stat(older)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(older, []byte("two"), 0o644); err != nil {
		t.Fatal(err)
	}
	past := info.ModTime().Add(-time.Hour)
	if err := os.Chtimes(older, past, past); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	write(t, root, "new.md", "n")
	_ = same

	res := scan(t, v, known)
	if got := paths(res.New); !slices.Equal(got, []string{"new.md"}) {
		t.Errorf("New = %v", got)
	}
	if got := paths(res.Changed); !slices.Equal(got, []string{"older.md"}) {
		t.Errorf("Changed = %v, want the page re-written with an older time", got)
	}
	if !slices.Equal(res.Gone, []string{"gone.md"}) {
		t.Errorf("Gone = %v", res.Gone)
	}
}

func TestScanCountsAKnownPageThatIsSkippedNowAsGone(t *testing.T) {
	t.Parallel()
	vault := t.TempDir()
	v := obsidianvault.New(vault, "", obsidianvault.Options{MaxBytes: 4})
	grows := write(t, vault, "grows.md", "1")
	linked := write(t, vault, "linked.md", "1")
	write(t, vault, "target.md", "t")
	known := keys(scan(t, v, nil))

	if err := os.WriteFile(grows, []byte("12345"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(linked); err != nil {
		t.Fatal(err)
	}
	symlink(t, filepath.Join(vault, "target.md"), linked)

	res := scan(t, v, known)
	if !slices.Equal(res.Gone, []string{"grows.md", "linked.md"}) {
		t.Errorf("Gone = %v", res.Gone)
	}
	want := []obsidianvault.Skip{{Path: "grows.md", Reason: obsidianvault.SkipTooLarge}, {Path: "linked.md", Reason: obsidianvault.SkipSymlink}}
	if !slices.Equal(res.Skipped, want) {
		t.Errorf("Skipped = %v, want %v", res.Skipped, want)
	}
}

func TestScanKeepsPagesInAFolderItCannotRead(t *testing.T) {
	t.Parallel()
	skipAsRoot(t)
	v, root := newVault(t, "")
	write(t, root, "Private/secret.md", "s")
	write(t, root, "open.md", "o")
	known := keys(scan(t, v, nil))
	private := filepath.Join(root, "Private")
	chmod(t, private, 0o000)
	t.Cleanup(func() { _ = os.Chmod(private, 0o755) })

	res := scan(t, v, known)
	if len(res.Gone) != 0 {
		t.Errorf("Gone = %v, want the unreadable folder's pages kept", res.Gone)
	}
	if want := []obsidianvault.Skip{{Path: "Private", Reason: obsidianvault.SkipUnreadable}}; !slices.Equal(res.Skipped, want) {
		t.Errorf("Skipped = %v, want %v", res.Skipped, want)
	}
}

func TestScanOfARootThatIsMissingOrUnreadable(t *testing.T) {
	t.Parallel()
	v, root := newVault(t, "Legato")
	if err := os.Remove(root); err != nil {
		t.Fatal(err)
	}
	if _, err := v.Scan(nil); !errors.Is(err, obsidianvault.ErrRootUnavailable) {
		t.Errorf("Scan of a missing root = %v", err)
	}
	gone := obsidianvault.New(filepath.Join(t.TempDir(), "unmounted"), "", obsidianvault.Options{})
	if _, err := gone.Scan(map[string]obsidianvault.ChangeKey{"a.md": {}}); !errors.Is(err, obsidianvault.ErrRootUnavailable) {
		t.Errorf("Scan of a missing vault = %v", err)
	}
}

func TestScanOfARootItCannotRead(t *testing.T) {
	t.Parallel()
	skipAsRoot(t)
	v, root := newVault(t, "Legato")
	chmod(t, root, 0o000)
	t.Cleanup(func() { _ = os.Chmod(root, 0o755) })
	_, err := v.Scan(nil)
	var rootErr *obsidianvault.RootError
	if !errors.As(err, &rootErr) || rootErr.State != obsidianvault.StateNotReadable {
		t.Fatalf("Scan = %v, want not_readable", err)
	}
}

func TestScanRemovesStaleTemporaryFiles(t *testing.T) {
	t.Parallel()
	v, root := newVault(t, "")
	stale := write(t, root, "Deep/Er/.legato-tmp-0123456789abcdef", "crashed")
	fresh := write(t, root, ".legato-tmp-fedcba9876543210", "in flight")
	old := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(stale, old, old); err != nil {
		t.Fatal(err)
	}
	scan(t, v, nil)
	if _, err := os.Lstat(stale); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("stale temporary file kept: %v", err)
	}
	if _, err := os.Lstat(fresh); err != nil {
		t.Errorf("fresh temporary file removed: %v", err)
	}
}
