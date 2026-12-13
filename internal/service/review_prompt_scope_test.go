package service

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
)

// LEG-1083: the scope-manifest and size-tier Prompt sections.
// go test ./internal/service -run TestTheScopePromptSectionsAreAsGolden -update
// writes their goldens (prompt-scope-*.golden).

// promptSection writes one built-in Prompt section on in, with options.
func promptSection(t *testing.T, name string, in ReviewPromptInput, options map[string]any) string {
	t.Helper()
	m, ok := BuiltinReviewModules().Lookup(ReviewPromptSectionsStage, name)
	if !ok {
		t.Fatalf("no prompt section %q", name)
	}
	in.Options = options
	got, err := m.Impl.(ReviewPromptSection).Section(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// scopeInput is a pass's Prompt input with these layers and files, on a
// pass whose baseline is since (0 for none).
func scopeInput(since int, files []ReviewFile, numbers ...int) ReviewPromptInput {
	in := ReviewPromptInput{ReviewStageInput: ReviewStageInput{Loop: ReviewLoop{TaskID: "loop-1", Repo: "acme/widgets"}, Pass: since + 1},
		Baseline: ReviewBaseline{Pass: since}, Files: files, Group: ReviewGroup{Name: "all"}}
	for _, n := range numbers {
		in.Layers = append(in.Layers, store.HandoffReviewPR{Number: n, HeadSHA: fmt.Sprintf("sha%d", n)})
	}
	return in
}

func reviewFileOf(pr int, path string, added, deleted int, class string) ReviewFile {
	return ReviewFile{PR: pr, Path: path, Status: ReviewFileModified, Added: added, Deleted: deleted, ChangedSinceBaseline: true,
		Class: class, Tags: []string{}, Reasons: []string{}}
}

// normalScope is a stack of two on pass 2: a skimmed lockfile, a tagged
// migration, a file unchanged since pass 1 and a binary.
func normalScope() ReviewPromptInput {
	lock := reviewFileOf(7, "go.sum", 30, 2, ReviewFileClassSkim)
	lock.Tags, lock.Reasons = []string{"lockfile"}, []string{"skim-builtin: lockfile (go.sum)"}
	migration := reviewFileOf(7, "migrations/2_b.sql", 9, 0, ReviewFileClassReview)
	migration.Status, migration.Tags, migration.Reasons = ReviewFileAdded, []string{BriefKindIrreversible}, []string{"path-risk: migration (**/migrations/**)"}
	same := reviewFileOf(7, "pkg/a.go", 12, 3, ReviewFileClassReview)
	same.ChangedSinceBaseline = false
	logo := reviewFileOf(8, "logo.png", 0, 0, ReviewFileClassSkim)
	logo.Status, logo.Binary, logo.Tags, logo.Reasons = ReviewFileAdded, true, []string{"binary"}, []string{"skim-builtin: binary file"}
	gone := reviewFileOf(8, "pkg/old.go", 0, 40, ReviewFileClassReview)
	gone.Status = ReviewFileDeleted
	return scopeInput(1, []ReviewFile{lock, migration, same, logo, gone}, 7, 8)
}

// manyFiles are n review files of pr spread over dirs, each with lines
// added, and one skimmed lockfile.
func manyFiles(pr, n, lines int, dirs ...string) []ReviewFile {
	var out []ReviewFile
	for i := 0; i < n; i++ {
		out = append(out, reviewFileOf(pr, fmt.Sprintf("%s/f%03d.go", dirs[i%len(dirs)], i), lines, 0, ReviewFileClassReview))
	}
	lock := reviewFileOf(pr, "pnpm-lock.yaml", 5000, 4000, ReviewFileClassSkim)
	lock.Tags = []string{"lockfile"}
	out = append(out, lock)
	// As the pass lists them: paths sorted within a layer.
	slices.SortFunc(out, func(a, b ReviewFile) int { return strings.Compare(a.Path, b.Path) })
	return out
}

// largeScope is 60 files in three directories, 1200 lines: large.
func largeScope() ReviewPromptInput {
	return scopeInput(0, manyFiles(12, 60, 20, "cmd", "internal", "web"), 12)
}

// hugeScope is 6 files of 700 lines at the root and under docs: huge.
func hugeScope() ReviewPromptInput {
	files := manyFiles(12, 6, 700, "docs")
	files = append(files, reviewFileOf(12, "main.go", 10, 0, ReviewFileClassReview))
	return scopeInput(0, files, 12)
}

// manyScope is 230 files in two layers, more than max_files lists.
func manyScope() ReviewPromptInput {
	files := manyFiles(7, 150, 2, "api", "internal", "web")
	files = append(files, manyFiles(8, 80, 1, "internal", "web")...)
	return scopeInput(0, files, 7, 8)
}

func TestTheScopePromptSectionsAreAsGolden(t *testing.T) {
	t.Parallel()
	for name, in := range map[string]ReviewPromptInput{
		"prompt-scope-normal": normalScope(),
		"prompt-scope-large":  largeScope(),
		"prompt-scope-huge":   hugeScope(),
		"prompt-scope-many":   manyScope(),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got := "=== scope-manifest\n" + promptSection(t, "scope-manifest", in, nil) + "=== size-tier\n" + promptSection(t, "size-tier", in, nil)
			assertComposeGolden(t, name, got)
		})
	}
}

func TestTheSizeTierPutsAChangeInItsTier(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		in   ReviewPromptInput
		want string
	}{
		{normalScope(), "This change is normal in size"},
		{largeScope(), "This change is large"},
		{hugeScope(), "This change is huge"},
	} {
		got := promptSection(t, "size-tier", tc.in, nil)
		if !strings.Contains(got, tc.want) {
			t.Errorf("want %q in:\n%s", tc.want, got)
		}
	}
	// Only a huge change is told to report unable rather than skim; a
	// large one is asked to work through its directory groups in turn.
	large, huge := promptSection(t, "size-tier", largeScope(), nil), promptSection(t, "size-tier", hugeScope(), nil)
	if strings.Contains(large, "`unable`") || !strings.Contains(huge, "`unable`") {
		t.Errorf("unable: large %q, huge %q", large, huge)
	}
	for _, text := range []string{large, huge} {
		if !strings.Contains(text, "in turn") || !strings.Contains(text, "1. #12 ") {
			t.Errorf("no directory groups:\n%s", text)
		}
	}
}

func TestTheSizeTierThresholds(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		lines, files int
		options      map[string]any
		want         string
	}{
		{799, 39, nil, ReviewSizeNormal},
		{800, 1, nil, ReviewSizeLarge},
		{1, 40, nil, ReviewSizeLarge},
		{3000, 150, nil, ReviewSizeLarge},
		{3001, 1, nil, ReviewSizeHuge},
		{1, 151, nil, ReviewSizeHuge},
		{99, 1, map[string]any{"large_lines": 100}, ReviewSizeNormal},
		{100, 1, map[string]any{"large_lines": 100}, ReviewSizeLarge},
		{11, 1, map[string]any{"huge_lines": float64(10)}, ReviewSizeHuge},
	} {
		if got := reviewSizeTier(tc.lines, tc.files, tc.options); got != tc.want {
			t.Errorf("%d lines, %d files, %v: %s, want %s", tc.lines, tc.files, tc.options, got, tc.want)
		}
	}
}

func TestTheSizeTierLeavesOutSkimmedFiles(t *testing.T) {
	t.Parallel()
	// The lockfiles' 9000 lines would make it huge.
	size := reviewSizeOf(largeScope().Files, nil)
	if size.Lines != 1200 || size.Files != 60 || size.Skimmed != 1 || size.Tier != ReviewSizeLarge {
		t.Fatalf("size = %+v", size)
	}
}

func TestAScopeOverMaxFilesSumsTheRestByDirectory(t *testing.T) {
	t.Parallel()
	got := promptSection(t, "scope-manifest", manyScope(), nil)
	if n := strings.Count(got, "\n- `"); n < 200 {
		t.Fatalf("listed %d files, want 200 and the directories", n)
	}
	for _, want := range []string{"Legato listed 200 of the 232 files", "- the root: 1 file, +5000/-4000, 1 to skim\n", "- `web/`: 31 files"} {
		if !strings.Contains(got, want) {
			t.Errorf("want %q in:\n%s", want, got)
		}
	}
	// max_files cuts where it says, review files first.
	small := promptSection(t, "scope-manifest", normalScope(), map[string]any{"max_files": 2})
	for _, want := range []string{"- `migrations/2_b.sql`", "- `pkg/a.go`", "Legato listed 2 of the 5 files", "- the root: 1 file"} {
		if !strings.Contains(small, want) {
			t.Errorf("want %q in:\n%s", want, small)
		}
	}
	if strings.Contains(small, "- `go.sum`") {
		t.Errorf("listed a skimmed file past max_files:\n%s", small)
	}
}

func TestTheScopeSaysTheReviewerMayOpenAnyFile(t *testing.T) {
	t.Parallel()
	got := promptSection(t, "scope-manifest", normalScope(), nil)
	for _, want := range []string{"You may open any file", "may choose not to read closely", "unchanged since pass 1", "changed since pass 1"} {
		if !strings.Contains(got, want) {
			t.Errorf("want %q in:\n%s", want, got)
		}
	}
	// On a pass with no baseline there is nothing to have changed since.
	first := promptSection(t, "scope-manifest", largeScope(), nil)
	if strings.Contains(first, "since pass") {
		t.Errorf("a first pass says since:\n%s", first)
	}
}

// sectionsPreset is legato-v1 with the two sections at the end of its
// Prompt sections, and no File annotators.
func sectionsPreset(t *testing.T) ResolvedReviewPreset {
	t.Helper()
	p := LegatoV1ReviewPreset()
	p.Name = "scope-sections"
	p.Stages[ReviewPromptSectionsStage] = append(p.Stages[ReviewPromptSectionsStage], ReviewModuleChoice{Module: "scope-manifest"},
		ReviewModuleChoice{Module: "size-tier", Options: map[string]any{"large_lines": 100}})
	resolved, err := BuiltinReviewModules().Resolve(p)
	if err != nil {
		t.Fatal(err)
	}
	return resolved
}

func TestTheScopeSectionsListFilesWithNoFileAnnotators(t *testing.T) {
	t.Parallel()
	r := newAnnotatorRepo(t)
	got, err := annotatePass(context.Background(), sectionsPreset(t), r.input())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 7 {
		t.Fatalf("listed %d files: %+v", len(got), got)
	}
	for _, f := range got {
		if f.Class != ReviewFileClassReview {
			t.Errorf("%s: class %q with no annotator", f.Path, f.Class)
		}
	}
}

func TestTheManifestRecordsTheSizeTier(t *testing.T) {
	t.Parallel()
	if got := manifestSizeTier(legatoV1(t), largeScope().Files); got != nil {
		t.Fatalf("legato-v1 records a size tier: %+v", got)
	}
	// size-tier's own options decide: large_lines 100.
	got := manifestSizeTier(sectionsPreset(t), normalScope().Files)
	if got == nil || got.Tier != ReviewSizeNormal || got.Lines != 64 || got.Files != 3 || got.Skimmed != 2 {
		t.Fatalf("size tier = %+v", got)
	}
	got = manifestSizeTier(sectionsPreset(t), largeScope().Files)
	if got == nil || got.Tier != ReviewSizeLarge {
		t.Fatalf("size tier = %+v", got)
	}
	raw, _ := json.Marshal(newPassManifest(legatoV1(t)))
	if strings.Contains(string(raw), "size_tier") {
		t.Fatalf("legato-v1's manifest names a size tier: %s", raw)
	}
}

// The manifest's tier is the one the reviewer is told: of its group's
// files, not of every file the pass listed.
func TestTheManifestsSizeTierIsOfTheGroupsFiles(t *testing.T) {
	t.Parallel()
	in := largeScope()
	plan := reviewPassPlan{Files: in.Files, Groups: []ReviewGroup{in.Group}}
	want := manifestSizeTier(sectionsPreset(t), groupFiles(in))
	if got := planSizeTier(sectionsPreset(t), plan); got == nil || want == nil || *got != *want {
		t.Fatalf("whole group: size tier = %+v, want %+v", got, want)
	}
	one := ReviewGroup{Name: "one", PRs: []int{in.Files[0].PR}, Files: []string{in.Files[0].Path}}
	plan.Groups = []ReviewGroup{one}
	if got := planSizeTier(sectionsPreset(t), plan); got == nil || got.Files+got.Skimmed != 1 {
		t.Fatalf("a group of one file: size tier = %+v", got)
	}
	// With several review parts the manifest's tier is the whole pass's,
	// and each part's is its own group's.
	plan.Groups = []ReviewGroup{one, {Name: "rest"}}
	if got := planSizeTier(sectionsPreset(t), plan); got == nil || got.Files+got.Skimmed != len(in.Files) {
		t.Fatalf("several parts: size tier = %+v, want every file", got)
	}
	if got := partSizeTier(sectionsPreset(t), in.Files, one); got == nil || got.Files+got.Skimmed != 1 {
		t.Fatalf("a part of one file: size tier = %+v", got)
	}
}

// A path is a code span it cannot end early, whatever backticks it holds.
func TestAScopePathIsACodeSpanItCannotEnd(t *testing.T) {
	t.Parallel()
	cases := []struct{ path, want string }{
		{"a/b.go", "`a/b.go`"},
		{"a`b.go", "``a`b.go``"},
		{"``x", "``` ``x ```"},
		{"tab\tx", "`tab?x`"},
	}
	for _, c := range cases {
		if got := scopeCode(c.path); got != c.want {
			t.Errorf("scopeCode(%q) = %q, want %q", c.path, got, c.want)
		}
	}
}

func TestTheRunPageShowsEachPassesSizeTier(t *testing.T) {
	t.Parallel()
	m := newPassManifest(sectionsPreset(t))
	m.SizeTier = &ReviewManifestSizeTier{Tier: ReviewSizeHuge, Lines: 4000, Files: 7}
	raw, _ := encodeManifest(m)
	rows := []ShippingPass{{Pass: 1}, {Pass: 2}}
	givenPasses(rows, []store.ReviewLoopPass{{Pass: 1, Manifest: raw}, {Pass: 2}})
	if rows[0].SizeTier != ReviewSizeHuge || rows[1].SizeTier != "" {
		t.Fatalf("rows = %+v", rows)
	}
}

func TestTheScopeSectionsAreBuiltInButNotInLegatoV1(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"scope-manifest", "size-tier"} {
		m, ok := BuiltinReviewModules().Lookup(ReviewPromptSectionsStage, name)
		if !ok || m.Version != 1 || !m.Deterministic || m.Impl == nil {
			t.Errorf("%s: %+v", name, m)
		}
		for _, held := range legatoV1(t).Modules(ReviewPromptSectionsStage) {
			if held.Name == name {
				t.Errorf("legato-v1 holds %s", name)
			}
		}
	}
	ran := checkReviewModulesDeterministic(t, BuiltinReviewModules().Modules(), reviewDeterminismFixture())
	for _, name := range []string{"scope-manifest", "size-tier"} {
		found := false
		for _, ref := range ran {
			found = found || ref == ReviewModuleRef{Stage: ReviewPromptSectionsStage, Name: name}
		}
		if !found {
			t.Errorf("the determinism harness did not run %s", name)
		}
	}
}
