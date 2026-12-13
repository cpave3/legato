package service

import (
	"context"
	"reflect"
	"testing"
)

// coverageFiles is a manifest's file list: a lockfile and a generated
// file skimmed, a test and four files read, two layers.
func coverageFiles() []ReviewManifestFile {
	return []ReviewManifestFile{
		{PR: 12, Path: "go.sum", ChangedSinceBaseline: false, Class: ReviewFileClassSkim, Tags: []string{"lockfile"}},
		{PR: 12, Path: "api.pb.go", ChangedSinceBaseline: true, Class: ReviewFileClassSkim, Tags: []string{"generated"}},
		{PR: 12, Path: "a.go", ChangedSinceBaseline: true, Class: ReviewFileClassReview, Tags: []string{"large"}},
		{PR: 12, Path: "a_test.go", ChangedSinceBaseline: true, Class: ReviewFileClassReview, Tags: []string{}},
		{PR: 12, Path: "b.go", ChangedSinceBaseline: false, Class: ReviewFileClassReview, Tags: []string{}},
		{PR: 13, Path: "c.go", ChangedSinceBaseline: true, Class: ReviewFileClassReview, Tags: []string{}},
		{PR: 13, Path: "d.go", ChangedSinceBaseline: true, Class: ReviewFileClassReview, Tags: []string{}},
	}
}

func coverageLines(t *testing.T, m *ReviewPassManifest) []ReviewBodyLine {
	t.Helper()
	findings := []SubmittedFinding{{PR: 12, Title: "kept"}}
	out, err := coverageLine{}.Process(context.Background(), ReviewFindingsInput{Findings: findings, Manifest: m})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(out.Findings, findings) {
		t.Fatalf("coverage-line changed the findings: %+v", out.Findings)
	}
	return out.BodyLines
}

func TestCoverageLineSaysOneLinePerPullRequestFromTheManifest(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		m    ReviewPassManifest
		want []ReviewBodyLine
	}{
		{"since a pass", ReviewPassManifest{Baseline: ReviewManifestBaseline{Pass: 2}, Files: coverageFiles()}, []ReviewBodyLine{
			{PR: 12, Text: "5 files in this pull request: 3 changed since pass 2, 2 read; 2 skimmed (generated, lockfile)."},
			{PR: 13, Text: "2 files in this pull request: 2 changed since pass 2, all read."},
		}},
		{"a first pass", ReviewPassManifest{Files: coverageFiles()}, []ReviewBodyLine{
			{PR: 12, Text: "5 files in this pull request: 3 read; 2 skimmed (generated, lockfile)."},
			{PR: 13, Text: "2 files in this pull request: all read."},
		}},
		{"a widened pass", ReviewPassManifest{Baseline: ReviewManifestBaseline{Pass: 2}, Widening: ReviewManifestWidening{Full: true}, Files: coverageFiles()}, []ReviewBodyLine{
			{PR: 12, Text: "5 files in this pull request, reviewed in full: 3 read; 2 skimmed (generated, lockfile)."},
			{PR: 13, Text: "2 files in this pull request, reviewed in full: all read."},
		}},
		{"nothing changed", ReviewPassManifest{Baseline: ReviewManifestBaseline{Pass: 3}, Files: []ReviewManifestFile{
			{PR: 7, Path: "a.go", Class: ReviewFileClassReview},
		}}, []ReviewBodyLine{{PR: 7, Text: "1 file in this pull request: none changed since pass 3."}}},
		{"a pull request not compared", ReviewPassManifest{Baseline: ReviewManifestBaseline{Pass: 2, Uncompared: []int{13}}, Files: coverageFiles()}, []ReviewBodyLine{
			{PR: 12, Text: "5 files in this pull request: 3 changed since pass 2, 2 read; 2 skimmed (generated, lockfile)."},
			{PR: 13, Text: "2 files in this pull request, not compared with pass 2: all read."},
		}},
		{"no files listed", ReviewPassManifest{Baseline: ReviewManifestBaseline{Pass: 2}}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if got := coverageLines(t, &c.m); !reflect.DeepEqual(got, c.want) {
				t.Fatalf("got %+v\nwant %+v", got, c.want)
			}
		})
	}
}

func TestCoverageLineSaysNothingOfAPassWithNoManifest(t *testing.T) {
	t.Parallel()
	if got := coverageLines(t, nil); got != nil {
		t.Fatalf("got %+v", got)
	}
}

func TestCoverageLineIsABuiltinPostProcessorNotInLegatoV1(t *testing.T) {
	t.Parallel()
	m, ok := BuiltinReviewModules().Lookup(ReviewFindingPostProcessorsStage, "coverage-line")
	if !ok || m.Version != 1 || !m.Deterministic || m.Impl == nil {
		t.Fatalf("coverage-line = %+v, %v", m, ok)
	}
	if got := LegatoV1ReviewPreset().Stages[ReviewFindingPostProcessorsStage]; len(got) != 0 {
		t.Fatalf("legato-v1's post-processors = %+v", got)
	}
}

// coverage-line counts the repeated nits the modules before it left out
// (LEG-1101): on its line for the pull request, or on a line of their own
// for one whose files the manifest does not list.
func TestCoverageLineCountsRepeatedNits(t *testing.T) {
	t.Parallel()
	nit := func(pr int) ReviewRepeatedFinding {
		return ReviewRepeatedFinding{Finding: SubmittedFinding{PR: pr, Severity: SeverityNit, Title: "n"}, Repeats: "f-1"}
	}
	repeated := []ReviewRepeatedFinding{nit(13), nit(12), nit(13), nit(20)}
	in := ReviewFindingsInput{Manifest: &ReviewPassManifest{Files: coverageFiles()}, Repeated: repeated}
	out, err := coverageLine{}.Process(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	want := []ReviewBodyLine{
		{PR: 12, Text: "5 files in this pull request: 3 read; 2 skimmed (generated, lockfile); 1 repeated nit left out."},
		{PR: 13, Text: "2 files in this pull request: all read; 2 repeated nits left out."},
		{PR: 20, Text: "1 repeated nit left out."},
	}
	if !reflect.DeepEqual(out.BodyLines, want) {
		t.Fatalf("got %+v\nwant %+v", out.BodyLines, want)
	}
	in.Manifest = nil
	out, _ = coverageLine{}.Process(context.Background(), in)
	if want := []ReviewBodyLine{{PR: 12, Text: "1 repeated nit left out."}, {PR: 13, Text: "2 repeated nits left out."}, {PR: 20, Text: "1 repeated nit left out."}}; !reflect.DeepEqual(out.BodyLines, want) {
		t.Fatalf("with no manifest: got %+v", out.BodyLines)
	}
}
