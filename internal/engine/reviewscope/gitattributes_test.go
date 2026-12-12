package reviewscope

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
)

func TestParseGitattributesMarks(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		file string
		path string
		want Marks
	}{
		{"set", "*.pb.go linguist-generated\n", "api/x.pb.go", Marks{Generated: true}},
		{"set to true", "*.pb.go linguist-generated=true\n", "x.pb.go", Marks{Generated: true}},
		{"set to false", "*.pb.go linguist-generated=false\n", "x.pb.go", Marks{}},
		{"other value", "*.pb.go linguist-generated=maybe\n", "x.pb.go", Marks{}},
		{"-diff", "*.svg -diff\n", "img/a.svg", Marks{NoDiff: true}},
		{"diff driver is not -diff", "*.go diff=golang\n", "a.go", Marks{}},
		{"binary macro unsets diff", "*.png binary\n", "a.png", Marks{NoDiff: true}},
		{"both on one line", "gen/** linguist-generated -diff\n", "gen/a/b.go", Marks{Generated: true, NoDiff: true}},
		{"no match", "*.pb.go linguist-generated\n", "x.go", Marks{}},
		{"comment and blank lines", "# *.go -diff\n\n   \n*.txt -diff\n", "a.go", Marks{}},
		{"CRLF", "*.go -diff\r\n", "a.go", Marks{NoDiff: true}},
		{"tabs between fields", "*.go\t\tlinguist-generated\n", "a.go", Marks{Generated: true}},

		{"later line wins over set", "*.go linguist-generated\nmain.go -linguist-generated\n", "main.go", Marks{}},
		{"later line wins over unset", "*.go -linguist-generated\n*.go linguist-generated\n", "a.go", Marks{Generated: true}},
		{"later attribute on one line wins", "*.go -diff diff\n", "a.go", Marks{}},
		{"! returns to unspecified", "*.go linguist-generated\nmain.go !linguist-generated\n", "main.go", Marks{}},
		{"! then an earlier line does not come back", "*.go -diff\n*.go !diff\n", "a.go", Marks{}},
		{"a line that sets nothing for it keeps earlier", "*.go -diff\n*.go linguist-generated\n", "a.go", Marks{Generated: true, NoDiff: true}},
		{"negative pattern is ignored", "*.go -diff\n!main.go diff\n", "main.go", Marks{NoDiff: true}},
		{"later line beats an earlier macro", "*.png binary\n*.png diff\n", "a.png", Marks{}},
		{"later macro beats an earlier line", "*.png diff\n*.png binary\n", "a.png", Marks{NoDiff: true}},
		{"explicit attribute on the macro's line wins", "*.png binary diff\n", "a.png", Marks{}},
		{"unset macro expands to nothing", "*.png -diff\n*.png -binary\n", "a.png", Marks{NoDiff: true}},
		{"custom macro", "[attr]gen linguist-generated -diff\n*.x gen\n", "a.x", Marks{Generated: true, NoDiff: true}},

		{"slash anchors at the root", "gen/*.go linguist-generated\n", "web/gen/a.go", Marks{}},
		{"slash anchors at the root, match", "gen/*.go linguist-generated\n", "gen/a.go", Marks{Generated: true}},
		{"leading slash anchors", "/a.go -diff\n", "sub/a.go", Marks{}},
		{"leading slash anchors, match", "/a.go -diff\n", "a.go", Marks{NoDiff: true}},
		{"* does not cross a slash", "gen/* -diff\n", "gen/a/b.go", Marks{}},
		{"** crosses slashes", "gen/** -diff\n", "gen/a/b.go", Marks{NoDiff: true}},
		{"leading **", "**/gen/*.go -diff\n", "a/b/gen/c.go", Marks{NoDiff: true}},
		{"trailing slash matches no file", "gen/ -diff\n", "gen/a.go", Marks{}},
		{"a directory name does not match the files in it", "gen -diff\n", "gen/a.go", Marks{}},
		{"quoted pattern", "\"my file.txt\" -diff\n", "docs/my file.txt", Marks{NoDiff: true}},
		{"character class", "*.[ch] -diff\n", "a.h", Marks{NoDiff: true}},
		{"case sensitive", "*.GO -diff\n", "a.go", Marks{}},
		{"pattern only", "*.go\n", "a.go", Marks{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := ParseGitattributes([]byte(tt.file)).Check(tt.path)
			if got != tt.want {
				t.Fatalf("Check(%q) = %+v; want %+v\n%s", tt.path, got, tt.want, tt.file)
			}
		})
	}
}

func TestParseGitattributesSkipsOverlongLines(t *testing.T) {
	t.Parallel()
	long := "*.go -diff"
	for len(long) <= maxAttrLine {
		long += " x"
	}
	if got := ParseGitattributes([]byte(long + "\n")).Check("a.go"); got != (Marks{}) {
		t.Fatalf("an overlong line applied: %+v", got)
	}
}

func TestReadGitattributesReadsNestedFilesDeeperWinning(t *testing.T) {
	t.Parallel()
	fsys := fstest.MapFS{
		".gitattributes":         {Data: []byte("*.go -diff\n*.js linguist-generated\n[attr]gen linguist-generated\n")},
		"web/.gitattributes":     {Data: []byte("*.js -linguist-generated\nlib/*.ts linguist-generated\n")},
		"api/.gitattributes":     {Data: []byte("[attr]mine -diff\n*.json mine\n*.y gen\n")},
		"other/.gitattributes/x": {Data: []byte("not a file")},
	}
	attrs, err := ReadGitattributes(fsys, []string{"web/a.js", "web/lib/b.ts", "web/src/lib/c.ts", "api/d.json", "api/e.y", "f.js", "other/g.go"})
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		path string
		want Marks
	}{
		{"web/a.js", Marks{}},
		{"web/deep/a.js", Marks{}},
		{"web/lib/b.ts", Marks{Generated: true}},
		{"web/src/lib/c.ts", Marks{}},
		{"lib/b.ts", Marks{}},
		{"web/x.go", Marks{NoDiff: true}},
		{"f.js", Marks{Generated: true}},
		{"api/d.json", Marks{}},
		{"api/e.y", Marks{Generated: true}},
		{"other/g.go", Marks{NoDiff: true}},
	}
	for _, tt := range tests {
		if got := attrs.Check(tt.path); got != tt.want {
			t.Errorf("Check(%q) = %+v; want %+v", tt.path, got, tt.want)
		}
	}
}

func TestReadGitattributesWithNoFilesMarksNothing(t *testing.T) {
	t.Parallel()
	attrs, err := ReadGitattributes(fstest.MapFS{"a.go": {}}, []string{"a.go"})
	if err != nil {
		t.Fatal(err)
	}
	if got := attrs.Check("a.go"); got != (Marks{}) {
		t.Fatalf("Check = %+v", got)
	}
}

func TestReadGitattributesDoesNotFollowALink(t *testing.T) {
	t.Parallel()
	fsys := fstest.MapFS{
		"real":               {Data: []byte("*.go -diff\n")},
		".gitattributes":     {Data: []byte("real"), Mode: fs.ModeSymlink},
		"web/.gitattributes": {Data: []byte("../real"), Mode: fs.ModeSymlink},
	}
	attrs, err := ReadGitattributes(fsys, []string{"web/a.go"})
	if err != nil {
		t.Fatal(err)
	}
	if got := attrs.Check("web/a.go"); got != (Marks{}) {
		t.Fatalf("a linked .gitattributes applied: %+v", got)
	}
}

func TestParseGitattributesSkipsALineWithABadAttributeName(t *testing.T) {
	t.Parallel()
	if got := ParseGitattributes([]byte("*.go -diff b@d\n")).Check("a.go"); got != (Marks{}) {
		t.Fatalf("a line with a bad name applied: %+v", got)
	}
}

// rootTree writes files (path to content) under a temporary folder and
// opens it as an os.Root, closed when the test ends.
func rootTree(t *testing.T, files map[string]string) (string, fs.FS) {
	t.Helper()
	dir := t.TempDir()
	for name, data := range files {
		full := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	return dir, root.FS()
}

func TestReadGitattributesDoesNotFollowALinkedDirectory(t *testing.T) {
	t.Parallel()
	dir, fsys := rootTree(t, map[string]string{
		"generated/.gitattributes": "* linguist-generated -diff\n",
		"generated/a.go":           "",
	})
	if err := os.Symlink("generated", filepath.Join(dir, "sub")); err != nil {
		t.Fatal(err)
	}
	attrs, err := ReadGitattributes(fsys, []string{"sub/a.go", "sub/deep/b.go"})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"sub/a.go", "sub/deep/b.go"} {
		if got := attrs.Check(p); got != (Marks{}) {
			t.Fatalf("Check(%q) = %+v: a linked folder's .gitattributes applied", p, got)
		}
	}
}

func TestReadGitattributesSkipsALinkOutOfTheRoot(t *testing.T) {
	t.Parallel()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, ".gitattributes"), []byte("* -diff\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dir, fsys := rootTree(t, map[string]string{".gitattributes": "*.js linguist-generated\n"})
	if err := os.Symlink(outside, filepath.Join(dir, "escape")); err != nil {
		t.Fatal(err)
	}
	attrs, err := ReadGitattributes(fsys, []string{"escape/a.go", "escape/x/b.go", "c.js"})
	if err != nil {
		t.Fatal(err)
	}
	if got := attrs.Check("escape/a.go"); got != (Marks{}) {
		t.Fatalf("Check(escape/a.go) = %+v", got)
	}
	if got := attrs.Check("c.js"); !got.Generated {
		t.Fatalf("Check(c.js) = %+v: the root's file was lost", got)
	}
}

func TestReadGitattributesSkipsAFileWhereAFolderWas(t *testing.T) {
	t.Parallel()
	_, fsys := rootTree(t, map[string]string{".gitattributes": "*.go -diff\n", "foo": "now a file"})
	attrs, err := ReadGitattributes(fsys, []string{"foo/bar.go", "foo/x/y.go", "foo"})
	if err != nil {
		t.Fatal(err)
	}
	if got := attrs.Check("foo/bar.go"); !got.NoDiff {
		t.Fatalf("Check(foo/bar.go) = %+v: the root's file should still apply", got)
	}
}
