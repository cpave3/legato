package service

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/reviewscope"
	"github.com/cpave3/legato/internal/engine/store"
)

// attrCheckout is a checkout whose .gitattributes is one root file; it
// reads nothing else.
type attrCheckout struct {
	ReviewCheckout
	root string
}

func (c attrCheckout) Gitattributes(context.Context, string, []string) (reviewscope.Attributes, error) {
	return reviewscope.ParseGitattributes([]byte(c.root)), nil
}

// annotate runs one built-in File annotator on files.
func annotate(t *testing.T, name string, in ReviewFileInput) []ReviewFileAnnotation {
	t.Helper()
	m, ok := BuiltinReviewModules().Lookup(ReviewFileAnnotatorsStage, name)
	if !ok {
		t.Fatalf("no file annotator %q", name)
	}
	got, err := m.Impl.(ReviewFileAnnotator).Annotate(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func filesOf(paths ...string) []ReviewFile {
	var out []ReviewFile
	for _, p := range paths {
		out = append(out, ReviewFile{PR: 7, Path: p, Status: ReviewFileModified, Added: 1})
	}
	return out
}

func TestSkimBuiltinSkimsTheBuiltInListAndBinaryFiles(t *testing.T) {
	t.Parallel()
	files := filesOf("go.sum", "web/dist/app.js", "main.go")
	files = append(files, ReviewFile{PR: 7, Path: "logo.png", Status: ReviewFileAdded, Binary: true})
	got := annotate(t, "skim-builtin", ReviewFileInput{Files: files})
	want := []ReviewFileAnnotation{
		{PR: 7, Path: "go.sum", Class: ReviewFileClassSkim, Tags: []string{"lockfile"}, Reasons: []string{"lockfile (go.sum)"}},
		{PR: 7, Path: "web/dist/app.js", Class: ReviewFileClassSkim, Tags: []string{"built"}, Reasons: []string{"built (**/dist/**)"}},
		{PR: 7, Path: "logo.png", Class: ReviewFileClassSkim, Tags: []string{"binary"}, Reasons: []string{"binary file"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestGitattributesSkimsLinguistGeneratedAndNoDiffFiles(t *testing.T) {
	t.Parallel()
	in := ReviewFileInput{Files: filesOf("gen/a.go", "data.bin", "main.go")}
	in.Checkout = attrCheckout{root: "gen/** linguist-generated\n*.bin -diff\n"}
	got := annotate(t, "gitattributes", in)
	want := []ReviewFileAnnotation{
		{PR: 7, Path: "gen/a.go", Class: ReviewFileClassSkim, Tags: []string{"linguist-generated"}, Reasons: []string{".gitattributes marks it linguist-generated"}},
		{PR: 7, Path: "data.bin", Class: ReviewFileClassSkim, Tags: []string{"no-diff"}, Reasons: []string{".gitattributes marks it -diff"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestGitattributesNeedsACheckoutThatReadsThem(t *testing.T) {
	t.Parallel()
	m, _ := BuiltinReviewModules().Lookup(ReviewFileAnnotatorsStage, "gitattributes")
	_, err := m.Impl.(ReviewFileAnnotator).Annotate(context.Background(), ReviewFileInput{Files: filesOf("a.go")})
	if err == nil || !strings.Contains(err.Error(), ".gitattributes") {
		t.Fatalf("err = %v", err)
	}
}

func TestPathRiskTagsFilesWithTheReviewBriefsPathRules(t *testing.T) {
	t.Parallel()
	in := ReviewFileInput{Files: filesOf("internal/engine/store/migrations/1_a.sql", "docs/x.md", "main.go")}
	in.Loop.Repo = "cpave3/legato"
	got := annotate(t, "path-risk", in)
	want := []ReviewFileAnnotation{
		{PR: 7, Path: "internal/engine/store/migrations/1_a.sql", Class: ReviewFileClassReview, Tags: []string{BriefKindIrreversible},
			Reasons: []string{"migration (internal/engine/store/migrations/**)"}},
		{PR: 7, Path: "docs/x.md", Class: ReviewFileClassReview, Tags: []string{BriefKindUnverified}, Reasons: []string{"docs claims (docs/**)"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
	in.Loop.Repo = "acme/widgets"
	if got := annotate(t, "path-risk", in); len(got) != 2 || got[1].Reasons[0] != "docs claims (**/*.md)" {
		t.Fatalf("another repository's rules: %+v", got)
	}
}

func TestSizeTagsAFileOverMaxLines(t *testing.T) {
	t.Parallel()
	files := []ReviewFile{
		{PR: 7, Path: "big.go", Added: 300, Deleted: 101},
		{PR: 7, Path: "edge.go", Added: 400},
		{PR: 7, Path: "blob", Binary: true},
	}
	got := annotate(t, "size", ReviewFileInput{Files: files})
	want := []ReviewFileAnnotation{{PR: 7, Path: "big.go", Tags: []string{"large"}, Reasons: []string{"401 changed lines, over max_lines 400"}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("default max_lines: got %+v", got)
	}
	got = annotate(t, "size", ReviewFileInput{Files: files, Options: map[string]any{"max_lines": float64(100)}})
	if len(got) != 2 || got[1].Reasons[0] != "400 changed lines, over max_lines 100" {
		t.Fatalf("max_lines 100 (as a frozen preset reads it): got %+v", got)
	}
}

func TestFileAnnotationsStackAndReviewBeatsSkim(t *testing.T) {
	t.Parallel()
	files := []ReviewFile{{PR: 7, Path: "a.go"}, {PR: 7, Path: "b.go"}, {PR: 7, Path: "c.go"}, {PR: 8, Path: "a.go"}}
	got := combineReviewFiles(files, []string{"one", "two"}, [][]ReviewFileAnnotation{
		{{PR: 7, Path: "a.go", Class: ReviewFileClassSkim, Tags: []string{"generated"}, Reasons: []string{"g"}},
			{PR: 7, Path: "b.go", Class: ReviewFileClassSkim, Tags: []string{"lockfile"}},
			{PR: 9, Path: "gone.go", Class: ReviewFileClassSkim}},
		{{PR: 7, Path: "a.go", Class: ReviewFileClassReview, Tags: []string{"irreversible", "generated"}, Reasons: []string{"r"}},
			{PR: 7, Path: "c.go", Tags: []string{"large"}}},
	})
	want := []ReviewFile{
		{PR: 7, Path: "a.go", Class: ReviewFileClassReview, Tags: []string{"generated", "irreversible"}, Reasons: []string{"one: g", "two: r"}},
		{PR: 7, Path: "b.go", Class: ReviewFileClassSkim, Tags: []string{"lockfile"}, Reasons: []string{}},
		{PR: 7, Path: "c.go", Class: ReviewFileClassReview, Tags: []string{"large"}, Reasons: []string{}},
		{PR: 8, Path: "a.go", Class: ReviewFileClassReview, Tags: []string{}, Reasons: []string{}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestATestOrAMigrationIsNeverSkimmed(t *testing.T) {
	t.Parallel()
	files := []ReviewFile{{PR: 7, Path: "dist/x_test.go"}, {PR: 7, Path: "db/migrations/1.sql"}, {PR: 7, Path: "schema.sql"}}
	var skim []ReviewFileAnnotation
	for _, f := range files {
		skim = append(skim, ReviewFileAnnotation{PR: 7, Path: f.Path, Class: ReviewFileClassSkim, Tags: []string{"built"}})
	}
	got := combineReviewFiles(files, []string{"m"}, [][]ReviewFileAnnotation{skim})
	for i, why := range []string{"never skimmed: a test", "never skimmed: a migration", "never skimmed: a migration"} {
		if got[i].Class != ReviewFileClassReview || !reflect.DeepEqual(got[i].Reasons, []string{why}) {
			t.Errorf("%s: %+v", got[i].Path, got[i])
		}
	}
}

// annotatorRepo is a checkout with a pull request #12 off main in two
// commits: the first adds a lockfile, a generated file, a file
// .gitattributes marks generated, a migration and a binary file and
// deletes a test; the second grows pkg/a.go by 500 lines. Pass 1 pinned
// the first commit.
type annotatorRepo struct {
	dir        string
	first, top string
}

func newAnnotatorRepo(t *testing.T) annotatorRepo {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir, home := t.TempDir(), t.TempDir()
	git := func(args ...string) string {
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=a", "-c", "user.email=a@b"}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "HOME="+home)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	write := func(name, content string) {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q", "-b", "main")
	write(".gitattributes", "gen/** linguist-generated\n*.sql linguist-generated\n")
	write("internal/old_test.go", "package internal\n")
	write("pkg/a.go", "package pkg\n")
	git("add", ".")
	git("commit", "-q", "-m", "base")
	git("checkout", "-q", "-b", "work")
	write("go.sum", "a v1 h1:x\n")
	write("api.pb.go", "package api\n")
	write("gen/schema.go", "package gen\n")
	write("migrations/0001_init.sql", "CREATE TABLE a (id INTEGER);\n")
	write("logo.png", "\x89PNG\x00\x01\x02")
	git("rm", "-q", "internal/old_test.go")
	git("add", ".")
	git("commit", "-q", "-m", "first")
	r := annotatorRepo{dir: dir, first: git("rev-parse", "HEAD")}
	write("pkg/a.go", "package pkg\n"+strings.Repeat("// line\n", 500))
	git("commit", "-q", "-am", "grow")
	r.top = git("rev-parse", "HEAD")
	return r
}

// annotatedPreset is legato-v1 with the four built-in File annotators.
func annotatedPreset(t *testing.T) ResolvedReviewPreset {
	t.Helper()
	p := LegatoV1ReviewPreset()
	p.Name = "annotated"
	p.Stages[ReviewFileAnnotatorsStage] = []ReviewModuleChoice{{Module: "skim-builtin"}, {Module: "gitattributes"}, {Module: "path-risk"}, {Module: "size"}}
	resolved, err := BuiltinReviewModules().Resolve(p)
	if err != nil {
		t.Fatal(err)
	}
	return resolved
}

func (r annotatorRepo) input() ReviewFileInput {
	in := ReviewFileInput{
		ReviewStageInput: ReviewStageInput{Loop: ReviewLoop{TaskID: "loop-1", Repo: "acme/widgets"}, Pass: 2, Checkout: GitReviewCheckout{}, Dir: r.dir,
			Layers: []store.HandoffReviewPR{{Number: 12, Branch: "work", Base: "main", HeadSHA: r.top}}},
		Baseline:       ReviewBaseline{Pass: 1},
		BaselineLayers: []store.HandoffReviewPR{{Number: 12, HeadSHA: r.first}},
	}
	return in
}

func TestTheFileAnnotatorsClassifyEveryFileOfAPullRequest(t *testing.T) {
	t.Parallel()
	r := newAnnotatorRepo(t)
	got, err := annotatePass(context.Background(), annotatedPreset(t), r.input())
	if err != nil {
		t.Fatal(err)
	}
	none := []string{}
	want := []ReviewFile{
		{PR: 12, Path: "api.pb.go", Status: ReviewFileAdded, Added: 1, Class: ReviewFileClassSkim, Tags: []string{"generated"},
			Reasons: []string{"skim-builtin: generated (*.pb.go)"}},
		{PR: 12, Path: "gen/schema.go", Status: ReviewFileAdded, Added: 1, Class: ReviewFileClassSkim, Tags: []string{"linguist-generated"},
			Reasons: []string{"gitattributes: .gitattributes marks it linguist-generated"}},
		{PR: 12, Path: "go.sum", Status: ReviewFileAdded, Added: 1, Class: ReviewFileClassSkim, Tags: []string{"lockfile"},
			Reasons: []string{"skim-builtin: lockfile (go.sum)"}},
		{PR: 12, Path: "internal/old_test.go", Status: ReviewFileDeleted, Deleted: 1, Class: ReviewFileClassReview, Tags: none, Reasons: none},
		{PR: 12, Path: "logo.png", Status: ReviewFileAdded, Binary: true, Class: ReviewFileClassSkim, Tags: []string{"binary"},
			Reasons: []string{"skim-builtin: binary file"}},
		{PR: 12, Path: "migrations/0001_init.sql", Status: ReviewFileAdded, Added: 1, Class: ReviewFileClassReview,
			Tags:    []string{BriefKindIrreversible, "linguist-generated"},
			Reasons: []string{"gitattributes: .gitattributes marks it linguist-generated", "path-risk: migration (**/migrations/**)"}},
		{PR: 12, Path: "pkg/a.go", Status: ReviewFileModified, Added: 500, ChangedSinceBaseline: true, Class: ReviewFileClassReview,
			Tags: []string{"large"}, Reasons: []string{"size: 500 changed lines, over max_lines 400"}},
	}
	if !reflect.DeepEqual(got, want) {
		a, _ := json.MarshalIndent(got, "", "  ")
		t.Fatalf("got %s", a)
	}

	// The same pins give the same bytes, and the manifest records them all.
	again, err := annotatePass(context.Background(), annotatedPreset(t), r.input())
	if err != nil {
		t.Fatal(err)
	}
	first, _ := json.Marshal(got)
	second, _ := json.Marshal(again)
	if string(first) != string(second) {
		t.Fatalf("two runs differ:\n%s\n%s", first, second)
	}
	m := newPassManifest(annotatedPreset(t))
	m.Files = manifestFiles(got)
	if len(m.Files) != len(want) || m.Files[6].Path != "pkg/a.go" || !m.Files[6].ChangedSinceBaseline || m.Files[6].Class != "review" {
		t.Fatalf("manifest files %+v", m.Files)
	}
}

func TestEveryFileChangedSinceAPassWithNoBaseline(t *testing.T) {
	t.Parallel()
	r := newAnnotatorRepo(t)
	in := r.input()
	in.Baseline, in.BaselineLayers = ReviewBaseline{}, nil
	got, err := listReviewFiles(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range got {
		if !f.ChangedSinceBaseline {
			t.Errorf("%s: not changed since no baseline", f.Path)
		}
	}
	// A layer at the baseline's head changed nothing since.
	in = r.input()
	in.BaselineLayers[0].HeadSHA = r.top
	got, err = listReviewFiles(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range got {
		if f.ChangedSinceBaseline {
			t.Errorf("%s: changed since the same head", f.Path)
		}
	}
}

func TestABaselineHeadThatCannotBeReadCountsEveryFileAsChanged(t *testing.T) {
	t.Parallel()
	// As D3 does: a baseline head the clone lacks (a replaced job clone)
	// is unknown, so every file of the layer counts as changed.
	r := newAnnotatorRepo(t)
	in := r.input()
	in.BaselineLayers[0].HeadSHA = strings.Repeat("0", 40)
	got, err := listReviewFiles(context.Background(), in)
	if err != nil {
		t.Fatalf("an unreadable baseline head stopped the stage: %v", err)
	}
	if len(got) == 0 {
		t.Fatal("no files")
	}
	for _, f := range got {
		if !f.ChangedSinceBaseline {
			t.Errorf("%s: not changed since an unreadable baseline", f.Path)
		}
	}
}

func TestAPresetWithNoFileAnnotatorsListsNoFiles(t *testing.T) {
	t.Parallel()
	got, err := annotatePass(context.Background(), legatoV1(t), ReviewFileInput{})
	if err != nil || got != nil {
		t.Fatalf("legato-v1: %v, %v", got, err)
	}
}

func TestALayerWhoseDiffCannotBeReadStopsTheStage(t *testing.T) {
	t.Parallel()
	r := newAnnotatorRepo(t)
	in := r.input()
	in.Layers[0].Base = "nowhere"
	_, err := annotatePass(context.Background(), annotatedPreset(t), in)
	if err == nil || !strings.Contains(err.Error(), "#12") {
		t.Fatalf("err = %v", err)
	}
}

func TestTheSizeModuleTakesAWholeNumberMaxLines(t *testing.T) {
	t.Parallel()
	resolve := func(options map[string]any) (ResolvedReviewPreset, error) {
		p := LegatoV1ReviewPreset()
		p.Name = "sized"
		p.Stages[ReviewFileAnnotatorsStage] = []ReviewModuleChoice{{Module: "size", Options: options}}
		return BuiltinReviewModules().Resolve(p)
	}
	p, err := resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(p.Canonical()), `{"module":"size","options":{"max_lines":400},"version":1}`) {
		t.Fatalf("the default is not in the canonical form: %s", p.Canonical())
	}
	set, err := resolve(map[string]any{"max_lines": 50})
	if err != nil || set.Modules(ReviewFileAnnotatorsStage)[0].Options["max_lines"] != 50 || set.Digest() == p.Digest() {
		t.Fatalf("max_lines 50: %v", err)
	}
	for _, tc := range []struct {
		options map[string]any
		want    string
	}{
		{map[string]any{"max_lines": 0}, `option "max_lines" must be a whole number from 1`},
		{map[string]any{"max_lines": "many"}, `option "max_lines" must be a whole number from 1`},
		{map[string]any{"max_lines": 1.5}, `option "max_lines" must be a whole number from 1`},
		{map[string]any{"lines": 5}, `unknown option "lines"`},
	} {
		_, err := resolve(tc.options)
		var refused *ReviewPresetError
		if !errors.As(err, &refused) || refused.Reason != ReviewPresetOptions || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%v: err = %v", tc.options, err)
		}
	}
}

func TestTheNewFileAnnotatorsAreBuiltInButNotInLegatoV1(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"skim-builtin", "gitattributes", "path-risk", "size"} {
		m, ok := BuiltinReviewModules().Lookup(ReviewFileAnnotatorsStage, name)
		if !ok || m.Version != 1 || !m.Deterministic || m.Impl == nil {
			t.Errorf("%s: %+v", name, m)
		}
	}
	if got := legatoV1(t).Modules(ReviewFileAnnotatorsStage); len(got) != 0 {
		t.Fatalf("legato-v1 annotates: %+v", got)
	}
}
