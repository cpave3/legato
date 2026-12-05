package obsidianvault_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/obsidianvault"
)

func mode(t *testing.T, path string) fs.FileMode {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}

func chmod(t *testing.T, path string, perm fs.FileMode) {
	t.Helper()
	if err := os.Chmod(path, perm); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestCreateWritesANewPage(t *testing.T) {
	t.Parallel()
	v, root := newVault(t, "Legato")
	w, err := v.Create("Ideas", []byte("# Ideas\n"))
	if err != nil {
		t.Fatal(err)
	}
	if w.Path != "Ideas.md" || w.Version != sha("# Ideas\n") {
		t.Fatalf("Create = %+v", w)
	}
	if got := readFile(t, filepath.Join(root, "Ideas.md")); got != "# Ideas\n" {
		t.Fatalf("on disk %q", got)
	}
	page, err := v.Read("Ideas.md")
	if err != nil || page.Key != w.Key || page.Version != w.Version {
		t.Fatalf("Read after Create = %+v, %v; Create gave %+v", page, err, w)
	}
	if got := tree(t, root); !slices.Equal(got, []string{"Ideas.md"}) {
		t.Fatalf("root holds %v", got)
	}
}

func TestCreateDerivesTheModeFromTheRoot(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ root, file fs.FileMode }{
		{0o755, 0o644},
		{0o700, 0o600},
		{0o777, 0o666}, // the umask does not apply
	} {
		v, root := newVault(t, "Legato")
		chmod(t, root, tc.root)
		w, err := v.Create("a/b/page.md", []byte("x"))
		if err != nil {
			t.Fatal(err)
		}
		if got := mode(t, filepath.Join(root, filepath.FromSlash(w.Path))); got != tc.file {
			t.Errorf("root %o: page mode %o, want %o", tc.root, got, tc.file)
		}
		for _, dir := range []string{"a", "a/b"} {
			if got := mode(t, filepath.Join(root, dir)); got != tc.root {
				t.Errorf("root %o: folder %s mode %o, want %o", tc.root, dir, got, tc.root)
			}
		}
	}
}

func TestCreateUsesTheExistingFolderSpelling(t *testing.T) {
	t.Parallel()
	v, root := newVault(t, "")
	mkdir(t, root, "Notes/Daily")
	mkdir(t, root, cafeNFD)
	for _, tc := range []struct{ in, want string }{
		{"notes/new.md", "Notes/new.md"},
		{"NOTES/daily/x", "Notes/Daily/x.md"},
		{cafeNFC + "/y", cafeNFD + "/y.md"},
		{"Fresh/" + cafeNFD, "Fresh/" + cafeNFC + ".md"}, // new names are written in NFC
	} {
		w, err := v.Create(tc.in, []byte(tc.in))
		if err != nil || w.Path != tc.want {
			t.Errorf("Create(%q) = %+v, %v; want path %q", tc.in, w, err, tc.want)
			continue
		}
		if got := readFile(t, filepath.Join(root, filepath.FromSlash(tc.want))); got != tc.in {
			t.Errorf("Create(%q) wrote %q", tc.in, got)
		}
	}
	want := []string{"Café", "Café", "Café/y.md", "Fresh", "Fresh/Café.md", "Notes", "Notes/Daily", "Notes/Daily/x.md", "Notes/new.md"}
	want = slices.DeleteFunc(want, func(s string) bool { return s == "Café" })
	slices.Sort(want)
	if got := tree(t, root); !slices.Equal(got, want) {
		t.Fatalf("tree %q, want %q", got, want)
	}
}

func TestCreateRefusesANameThatExists(t *testing.T) {
	t.Parallel()
	v, root := newVault(t, "")
	write(t, root, "Notes/Daily.md", "daily")
	write(t, root, cafeNFD+".md", "nfd")
	for _, tc := range []struct{ in, want, content string }{
		{"Notes/Daily.md", "Notes/Daily.md", "daily"},
		{"Notes/Daily", "Notes/Daily.md", "daily"},
		{"notes/DAILY.MD", "Notes/Daily.md", "daily"},
		{"NOTES/daily", "Notes/Daily.md", "daily"},
		{cafeNFC, cafeNFD + ".md", "nfd"},
		{"café.md", cafeNFD + ".md", "nfd"},
	} {
		before := tree(t, root)
		_, err := v.Create(tc.in, []byte("new"))
		var exists *obsidianvault.ExistsError
		if !errors.As(err, &exists) || exists.Path != tc.want || exists.Version != sha(tc.content) {
			t.Errorf("Create(%q) = %v, want ExistsError{%q, %s}", tc.in, err, tc.want, sha(tc.content))
		}
		if got := readFile(t, filepath.Join(root, filepath.FromSlash(tc.want))); got != tc.content {
			t.Errorf("Create(%q) changed the page to %q", tc.in, got)
		}
		if after := tree(t, root); !slices.Equal(before, after) {
			t.Errorf("Create(%q) changed the tree: %v -> %v", tc.in, before, after)
		}
	}
}

func TestCreateWithSeveralFoldingEqualNames(t *testing.T) {
	t.Parallel()
	v, root := newVault(t, "")
	write(t, root, "Foo.md", "Foo")
	write(t, root, "foo.md", "foo")
	write(t, root, "FOO.md", "FOO")
	for _, tc := range []struct{ in, want string }{
		{"foo", "foo.md"}, // the exact spelling
		{"fOO", "FOO.md"}, // none exact: the first in sorted order
	} {
		_, err := v.Create(tc.in, []byte("new"))
		var exists *obsidianvault.ExistsError
		if !errors.As(err, &exists) || exists.Path != tc.want || exists.Version != sha(strings.TrimSuffix(tc.want, ".md")) {
			t.Errorf("Create(%q) = %v, want ExistsError at %q", tc.in, err, tc.want)
		}
	}

	mkdir(t, root, "Dir")
	mkdir(t, root, "dir")
	if w, err := v.Create("Dir/a", []byte("x")); err != nil || w.Path != "Dir/a.md" {
		t.Errorf("Create in the exact folder = %+v, %v", w, err)
	}
	var amb *obsidianvault.AmbiguousError
	if _, err := v.Create("DIR/b", []byte("x")); !errors.As(err, &amb) || !slices.Equal(amb.Paths, []string{"Dir", "dir"}) {
		t.Errorf("Create in an ambiguous folder = %v", err)
	}
}

func TestCreateOverSomethingThatIsNotAPageHasNoVersion(t *testing.T) {
	t.Parallel()
	vault := t.TempDir()
	v := obsidianvault.New(vault, "", obsidianvault.Options{MaxBytes: 4})
	write(t, vault, "target.md", "x")
	symlink(t, filepath.Join(vault, "target.md"), filepath.Join(vault, "link.md"))
	symlink(t, filepath.Join(vault, "nowhere.md"), filepath.Join(vault, "dangling.md"))
	mkdir(t, vault, "folder.md")
	write(t, vault, "big.md", "12345")
	if err := syscall.Mkfifo(filepath.Join(vault, "fifo.md"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, in := range []string{"link", "Dangling", "folder", "big", "fifo"} {
		_, err := v.Create(in, []byte("new"))
		var exists *obsidianvault.ExistsError
		if !errors.As(err, &exists) || exists.Version != "" || !strings.EqualFold(exists.Path, in+".md") {
			t.Errorf("Create(%q) = %v, want ExistsError with no version", in, err)
		}
	}
	if got := readFile(t, filepath.Join(vault, "target.md")); got != "x" {
		t.Fatalf("the link's target became %q", got)
	}
	if _, err := os.Lstat(filepath.Join(vault, "nowhere.md")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("a create wrote through the dangling link: %v", err)
	}
}

func TestCreateAlongALinkOrAFile(t *testing.T) {
	t.Parallel()
	v, root := newVault(t, "Legato")
	outside := t.TempDir()
	symlink(t, outside, filepath.Join(root, "away"))
	mkdir(t, root, "real")
	symlink(t, filepath.Join(root, "real"), filepath.Join(root, "inside"))
	write(t, root, "foo", "a file")

	for _, in := range []string{"away/page", "inside/page", "Away/deeper/page"} {
		if _, err := v.Create(in, []byte("x")); !errors.Is(err, obsidianvault.ErrNotFound) {
			t.Errorf("Create(%q) = %v, want ErrNotFound", in, err)
		}
	}
	_, err := v.Create("foo/bar", []byte("x"))
	var name *obsidianvault.NameError
	if !errors.As(err, &name) || name.Rule != obsidianvault.RuleInvalidPath || name.Detail != "foo is a file" {
		t.Errorf("Create under a file = %v", err)
	}
	if got := tree(t, outside); len(got) != 0 {
		t.Fatalf("a create reached outside the root: %v", got)
	}
	if got := tree(t, filepath.Join(root, "real")); len(got) != 0 {
		t.Fatalf("a create followed a link: %v", got)
	}
}

func TestCreateRefusesBadNames(t *testing.T) {
	t.Parallel()
	v, root := newVault(t, "")
	for _, tc := range []struct{ in, rule, mention string }{
		{`a\b`, obsidianvault.RuleInvalidPath, `\`},
		{"a:b", obsidianvault.RuleInvalidPath, ":"},
		{"a*b", obsidianvault.RuleInvalidPath, "*"},
		{"a?b", obsidianvault.RuleInvalidPath, "?"},
		{`a"b`, obsidianvault.RuleInvalidPath, `"`},
		{"a<b", obsidianvault.RuleInvalidPath, "<"},
		{"a>b", obsidianvault.RuleInvalidPath, ">"},
		{"a|b", obsidianvault.RuleInvalidPath, "|"},
		{"a\x00b", obsidianvault.RuleInvalidPath, "U+0000"},
		{"a\x1fb", obsidianvault.RuleInvalidPath, "U+001F"},
		{"a\x7fb", obsidianvault.RuleInvalidPath, "U+007F"},
		{"fold:er/page", obsidianvault.RuleInvalidPath, "fold:er"},
		{" lead", obsidianvault.RuleInvalidPath, "space"},
		{"trail ", obsidianvault.RuleInvalidPath, "space"},
		{"trail ", obsidianvault.RuleInvalidPath, "space"},
		{"\u2003folder/page", obsidianvault.RuleInvalidPath, "space"},
		{"\tfolder/page", obsidianvault.RuleInvalidPath, "U+0009"},
		{"dot.", obsidianvault.RuleInvalidPath, "dot"},
		{"dot..md", obsidianvault.RuleInvalidPath, "dot"},
		{"folder./page", obsidianvault.RuleInvalidPath, "dot"},
		{".hidden", obsidianvault.RuleInvalidPath, ".hidden"},
		{"../up", obsidianvault.RuleInvalidPath, ".."},
		{"/abs", obsidianvault.RuleInvalidPath, "/abs"},
		{"a//b", obsidianvault.RuleInvalidPath, "a//b"},
		{strings.Repeat("é", 121), obsidianvault.RuleNameTooLong, "121"},
		{strings.Repeat("€", 84) + "a", obsidianvault.RuleNameTooLong, "256"}, // 85 runes, 256 bytes with .md
		{strings.Repeat("a", 256) + "/page", obsidianvault.RuleNameTooLong, "256"},
	} {
		_, err := v.Create(tc.in, []byte("x"))
		var name *obsidianvault.NameError
		if !errors.As(err, &name) || name.Rule != tc.rule || !strings.Contains(name.Detail, tc.mention) {
			t.Errorf("Create(%q) = %v, want %s naming %q", tc.in, err, tc.rule, tc.mention)
		}
	}
	if got := tree(t, root); len(got) != 0 {
		t.Fatalf("refused creates left %v", got)
	}
}

func TestCreateAcceptsNamesAtTheLimits(t *testing.T) {
	t.Parallel()
	v, _ := newVault(t, "")
	for _, in := range []string{
		strings.Repeat("é", 120),           // 120 runes
		strings.Repeat("€", 84),            // 84 runes, 255 bytes with .md
		strings.Repeat("a", 255) + "/page", // a 255-byte folder
		"spaced name/inner space",          // spaces inside are fine
	} {
		if _, err := v.Create(in, []byte("x")); err != nil {
			t.Errorf("Create(%q) = %v", in, err)
		}
	}
}

func TestCreateWritesIntoAnExistingFolderWhateverItsName(t *testing.T) {
	t.Parallel()
	v, root := newVault(t, "")
	mkdir(t, root, "a:b ")
	if w, err := v.Create("a:b /page", []byte("x")); err != nil || w.Path != "a:b /page.md" {
		t.Fatalf("Create = %+v, %v", w, err)
	}
}

func TestCreateRefusesContentOverTheCap(t *testing.T) {
	t.Parallel()
	vault := t.TempDir()
	v := obsidianvault.New(vault, "", obsidianvault.Options{MaxBytes: 4})
	_, err := v.Create("big", []byte("12345"))
	var tooLarge *obsidianvault.TooLargeError
	if !errors.As(err, &tooLarge) || tooLarge.Size != 5 || tooLarge.Limit != 4 {
		t.Fatalf("Create = %v", err)
	}
	if _, err := v.Create("fits", []byte("1234")); err != nil {
		t.Fatalf("Create at the cap = %v", err)
	}
	unlimited := obsidianvault.New(vault, "", obsidianvault.Options{})
	if _, err := unlimited.Create("huge", make([]byte, 2<<20)); err != nil {
		t.Fatalf("Create with no cap = %v", err)
	}
}

func TestCreateInARootItCannotWrite(t *testing.T) {
	t.Parallel()
	skipAsRoot(t)
	v, root := newVault(t, "Legato")
	chmod(t, root, 0o555)
	t.Cleanup(func() { _ = os.Chmod(root, 0o755) })
	_, err := v.Create("page", []byte("x"))
	var rootErr *obsidianvault.RootError
	if !errors.As(err, &rootErr) || rootErr.State != obsidianvault.StateNotWritable {
		t.Fatalf("Create = %v, want not_writable", err)
	}
}

func TestCreateInAFolderItCannotWriteIsAPlainError(t *testing.T) {
	t.Parallel()
	skipAsRoot(t)
	v, root := newVault(t, "Legato")
	locked := mkdir(t, root, "locked")
	chmod(t, locked, 0o555)
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
	_, err := v.Create("locked/page", []byte("x"))
	if err == nil || errors.Is(err, obsidianvault.ErrRootUnavailable) || !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("Create = %v, want a permission error that is not the root's", err)
	}
	if got := tree(t, locked); len(got) != 0 {
		t.Fatalf("left %v", got)
	}
}

func TestCreateOfAMissingRootIsRootUnavailable(t *testing.T) {
	t.Parallel()
	vault := t.TempDir()
	v := obsidianvault.New(vault, "Legato", obsidianvault.Options{})
	if _, err := v.Create("page", []byte("x")); !errors.Is(err, obsidianvault.ErrRootUnavailable) {
		t.Fatalf("Create = %v", err)
	}
	if got := tree(t, vault); len(got) != 0 {
		t.Fatalf("Create made %v", got)
	}
}

func TestCreateRemovesStaleTemporaryFiles(t *testing.T) {
	t.Parallel()
	v, root := newVault(t, "")
	stale := write(t, root, "Notes/.legato-tmp-0123456789abcdef", "crashed")
	fresh := write(t, root, "Notes/.legato-tmp-fedcba9876543210", "in flight")
	other := write(t, root, "Other/.legato-tmp-00000000000000aa", "elsewhere")
	old := time.Now().Add(-2 * time.Hour)
	for _, p := range []string{stale, other} {
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := v.Create("Notes/page", []byte("x")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(stale); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the stale temporary file is still there: %v", err)
	}
	for _, p := range []string{fresh, other} {
		if _, err := os.Lstat(p); err != nil {
			t.Errorf("%s was removed: %v", p, err)
		}
	}
}

func TestCreateWithoutHardLinksRenamesIntoPlace(t *testing.T) {
	t.Parallel()
	for _, errno := range []syscall.Errno{syscall.EPERM, syscall.ENOTSUP, syscall.EOPNOTSUPP, syscall.EXDEV} {
		v, root := newVault(t, "")
		obsidianvault.SetLink(v, func(*os.Root, string, string) error {
			return &os.LinkError{Op: "link", Err: errno}
		})
		w, err := v.Create("page", []byte("content"))
		if err != nil || w.Path != "page.md" {
			t.Errorf("%v: Create = %+v, %v", errno, w, err)
			continue
		}
		if got := tree(t, root); !slices.Equal(got, []string{"page.md"}) {
			t.Errorf("%v: tree %v", errno, got)
		}
		if got := readFile(t, filepath.Join(root, "page.md")); got != "content" {
			t.Errorf("%v: wrote %q", errno, got)
		}
	}
}

func TestCreateWhenTheFileSystemSaysTheNameExists(t *testing.T) {
	t.Parallel()
	v, root := newVault(t, "")
	obsidianvault.SetLink(v, func(*os.Root, string, string) error {
		return &os.LinkError{Op: "link", Err: syscall.EEXIST}
	})
	_, err := v.Create("Page", []byte("x"))
	var exists *obsidianvault.ExistsError
	if !errors.As(err, &exists) || exists.Path != "Page.md" || exists.Version != "" {
		t.Fatalf("Create = %v, want ExistsError{Page.md, \"\"}", err)
	}
	if got := tree(t, root); len(got) != 0 {
		t.Fatalf("left %v", got)
	}
}

func TestCreateLeavesNoTemporaryFileWhenLinkingFails(t *testing.T) {
	t.Parallel()
	v, root := newVault(t, "")
	obsidianvault.SetLink(v, func(*os.Root, string, string) error {
		return &os.LinkError{Op: "link", Err: syscall.EIO}
	})
	if _, err := v.Create("Notes/page", []byte("x")); !errors.Is(err, syscall.EIO) {
		t.Fatalf("Create = %v, want EIO", err)
	}
	if got := tree(t, root); !slices.Equal(got, []string{"Notes"}) {
		t.Fatalf("left %v", got)
	}
}
