package service

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// dirFiles are review files of pr at paths, classed review unless the
// path ends in .lock.
func dirFiles(pr int, paths ...string) []ReviewFile {
	out := make([]ReviewFile, 0, len(paths))
	for _, p := range paths {
		class := ReviewFileClassReview
		if strings.HasSuffix(p, ".lock") {
			class = ReviewFileClassSkim
		}
		out = append(out, ReviewFile{PR: pr, Path: p, Class: class})
	}
	return out
}

func directoryGroupsOf(t *testing.T, layers []int, files []ReviewFile, options map[string]any) []ReviewGroup {
	t.Helper()
	in := ReviewPartitionInput{ReviewStageInput: withLayers(ReviewStageInput{}, layers...), Files: files, Options: options}
	got, err := directoryGroupsPartition{}.Partition(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	return got.Groups
}

func TestSixDirectoriesWithFourGroupsGiveFourPartsInAFixedOrder(t *testing.T) {
	t.Parallel()
	files := append(dirFiles(12, "web/a.ts", "api/a.go", "README.md", "cli/main.go"), dirFiles(13, "docs/x.md", "api/b.go", "site/i.md")...)
	got := directoryGroupsOf(t, []int{12, 13}, files, map[string]any{"max_groups": 4})
	want := []ReviewGroup{
		{Name: "(root), api/", PRs: []int{12, 13}, Files: []string{"README.md", "api/a.go", "api/b.go"}},
		{Name: "cli/, docs/", PRs: []int{12, 13}, Files: []string{"cli/main.go", "docs/x.md"}},
		{Name: "site/", PRs: []int{13}, Files: []string{"site/i.md"}},
		{Name: "web/", PRs: []int{12}, Files: []string{"web/a.ts"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("groups = %+v\nwant %+v", got, want)
	}
	// The same files in any order give the same groups.
	reversed := slices.Clone(files)
	slices.Reverse(reversed)
	if again := directoryGroupsOf(t, []int{12, 13}, reversed, map[string]any{"max_groups": 4}); !reflect.DeepEqual(again, want) {
		t.Fatalf("reordered input gave %+v", again)
	}
	// Four groups by default.
	if def := directoryGroupsOf(t, []int{12, 13}, files, nil); !reflect.DeepEqual(def, want) {
		t.Fatalf("the default gave %+v", def)
	}
	if keys := reviewGroupKey(want[0]); !reflect.DeepEqual(keys, []string{".", "api"}) {
		t.Fatalf("key = %v", keys)
	}
}

func TestSkimmedFilesStayInTheGroupOfTheirDirectory(t *testing.T) {
	t.Parallel()
	files := dirFiles(12, "api/a.go", "api/go.lock", "vendor/x.lock", "web/a.ts", "aaa/z.lock")
	got := directoryGroupsOf(t, []int{12}, files, nil)
	want := []ReviewGroup{
		// A directory of skimmed files alone is no part of its own: it
		// joins the group before it, or the first when none is.
		{Name: "aaa/, api/, vendor/", PRs: []int{12}, Files: []string{"aaa/z.lock", "api/a.go", "api/go.lock", "vendor/x.lock"}},
		{Name: "web/", PRs: []int{12}, Files: []string{"web/a.ts"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("groups = %+v\nwant %+v", got, want)
	}
}

// When every directory is skimmed, none is a part of its own: the pass is
// one part.
func TestDirectoryGroupsOfOnlySkimmedFilesIsTheWholePass(t *testing.T) {
	t.Parallel()
	got := directoryGroupsOf(t, []int{12, 13}, append(dirFiles(12, "api/go.lock", "web/pnpm.lock"), dirFiles(13, "vendor/x.lock")...), nil)
	if len(got) != 1 || !reflect.DeepEqual(got[0].PRs, []int{12, 13}) {
		t.Fatalf("only skimmed files: %+v", got)
	}
}

func TestDirectoryGroupsOfOneDirectoryOrNoFilesIsTheWholePass(t *testing.T) {
	t.Parallel()
	if got := directoryGroupsOf(t, []int{12, 13}, nil, nil); len(got) != 1 || !reflect.DeepEqual(got[0].PRs, []int{12, 13}) {
		t.Fatalf("no files: %+v", got)
	}
	got := directoryGroupsOf(t, []int{12, 13}, dirFiles(13, "api/a.go"), nil)
	if len(got) != 1 || !reflect.DeepEqual(got[0].PRs, []int{12, 13}) {
		t.Fatalf("one directory: %+v", got)
	}
}

func TestAPullRequestWithNoFilesIsInTheFirstGroup(t *testing.T) {
	t.Parallel()
	got := directoryGroupsOf(t, []int{12, 13, 14}, append(dirFiles(14, "web/a.ts"), dirFiles(13, "api/a.go")...), nil)
	if len(got) != 2 || !reflect.DeepEqual(got[0].PRs, []int{12, 13}) || !reflect.DeepEqual(got[1].PRs, []int{14}) {
		t.Fatalf("groups = %+v", got)
	}
	if why := partitionProblem(got, withLayers(ReviewStageInput{}, 12, 13, 14).Layers); why != "" {
		t.Fatal(why)
	}
}

// realSlots are a real pass of several parts' reviewer slots.
func realSlots(n int) string { return reviewPartSlot(n, 2) }

func TestAPartResumesTheBaselinePartWithItsGroupKeyElseStartsFresh(t *testing.T) {
	t.Parallel()
	api := ReviewGroup{Name: "api/", PRs: []int{12}, Files: []string{"api/a.go"}}
	cli := ReviewGroup{Name: "cli/", PRs: []int{12}, Files: []string{"cli/m.go"}}
	web := ReviewGroup{Name: "web/", PRs: []int{12}, Files: []string{"web/a.ts", "web/b.ts"}}
	baseline := []baselinePart{{Part: 1, Slot: "reviewer-1", Group: api}, {Part: 2, Slot: "reviewer-2", Group: web}}

	// The same groups: each part resumes its own.
	got := carryParts([]ReviewGroup{api, web}, baseline, realSlots)
	want := []partCarry{{Slot: "reviewer-1", Key: []string{"api"}, From: 1}, {Slot: "reviewer-2", Key: []string{"web"}, From: 2}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("same groups: %+v", got)
	}
	// A new directory: its part starts fresh in a slot no resumed part
	// holds; the others keep theirs.
	got = carryParts([]ReviewGroup{api, cli, web}, baseline, realSlots)
	want = []partCarry{{Slot: "reviewer-1", Key: []string{"api"}, From: 1}, {Slot: "reviewer-3", Key: []string{"cli"}}, {Slot: "reviewer-2", Key: []string{"web"}, From: 2}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("a new directory: %+v", got)
	}
	// web/ gone: cli/'s fresh part does not take web/'s slot, whose
	// conversation stays web/'s for a later pass on the same baseline.
	got = carryParts([]ReviewGroup{api, cli}, baseline, realSlots)
	want = []partCarry{{Slot: "reviewer-1", Key: []string{"api"}, From: 1}, {Slot: "reviewer-3", Key: []string{"cli"}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("a directory gone: %+v", got)
	}
	// A group with no files has no key and never resumes; no baseline
	// parts, every part is fresh in its own number's slot.
	got = carryParts([]ReviewGroup{{Name: "a", PRs: []int{12}}, web}, nil, realSlots)
	want = []partCarry{{Slot: "reviewer-1"}, {Slot: "reviewer-2", Key: []string{"web"}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("no baseline: %+v", got)
	}
}

func TestAPartsBriefListsItsFilesAndSaysTheOthersCoverTheRest(t *testing.T) {
	t.Parallel()
	groups := []ReviewGroup{
		{Name: "api/", PRs: []int{12}, Files: []string{"api/a.go"}},
		{Name: "web/", PRs: []int{12, 13}, Files: []string{"web/a.ts", "web/`b`.ts"}},
	}
	got := partScopeSection(groups, 1)
	for _, want := range []string{"## Your part of this review", "part 2 of 2 (web/)", "- `web/a.ts`", "- ``web/`b`.ts``",
		"other parts cover the rest", "may still read any file"} {
		if !strings.Contains(got, want) {
			t.Errorf("lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "api/a.go") {
		t.Errorf("lists another part's file:\n%s", got)
	}
	// A group with no files covers its pull requests whole.
	if got := partScopeSection([]ReviewGroup{{Name: "#12", PRs: []int{12}}, {Name: "#13", PRs: []int{13}}}, 0); !strings.Contains(got, "every file of #12") {
		t.Errorf("a group of pull requests:\n%s", got)
	}
}

func TestDirectoryGroupsIsInNoBuiltInPreset(t *testing.T) {
	t.Parallel()
	m, ok := BuiltinReviewModules().Lookup(ReviewPartitionStage, "directory-groups")
	if !ok || !m.Deterministic || m.Version != 1 {
		t.Fatalf("directory-groups = %+v, %v", m, ok)
	}
	if slices.Contains(legatoV1Stages[ReviewPartitionStage], "directory-groups") {
		t.Fatal("legato-v1 holds directory-groups")
	}
}

func TestAPresetGivesDirectoryGroupsItsMaxGroups(t *testing.T) {
	t.Parallel()
	spec := LegatoV1ReviewPreset()
	spec.Name = "grouped"
	spec.Stages[ReviewPartitionStage] = []ReviewModuleChoice{{Module: ReviewPartitionDirectoryGroups, Options: map[string]any{"max_groups": 2}}}
	preset, err := BuiltinReviewModules().Resolve(spec)
	if err != nil {
		t.Fatal(err)
	}
	if n := reviewOptionInt(preset.Module(ReviewPartitionStage).Options, "max_groups", 0); n != 2 {
		t.Fatalf("max_groups = %d", n)
	}
	in := ReviewPartitionInput{ReviewStageInput: withLayers(ReviewStageInput{}, 12), Files: dirFiles(12, "a/1", "b/1", "c/1")}
	if groups, err := partitionPass(context.Background(), preset, in); err != nil || len(groups) != 2 {
		t.Fatalf("partitionPass = %+v, %v", groups, err)
	}
	if !presetReadsFiles(preset) {
		t.Fatal("a preset with directory-groups lists no files")
	}
	spec.Stages[ReviewPartitionStage][0].Options = map[string]any{"max_groups": 0}
	if _, err := BuiltinReviewModules().Resolve(spec); err == nil {
		t.Fatal("max_groups 0 was taken")
	}
}
