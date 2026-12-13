package service

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// composeGoldenDir is where the review-pass goldens live, beside the
// handofftest ones of the brief, the refusals and the rebase carry
// (LEG-1064). composeReview is unexported, so its golden test is here.
const composeGoldenDir = "../handofftest/testdata/reviews"

// TestTheComposedReviewIsAsGolden holds composeReview's output byte for byte:
// the body (summary, findings outside the diff, earlier findings, footer,
// marker), the inline comments and which findings went inline.
// go test ./internal/service -run TestTheComposedReviewIsAsGolden -update
// rewrites the files.
func TestTheComposedReviewIsAsGolden(t *testing.T) {
	t.Parallel()
	diff := map[string]diffSides{
		"greet.go": parsePatchLines("@@ -1,6 +1,8 @@\n package greet\n \n-func Greet() string {\n+func Greet(name string) string {\n+\tif name == \"\" {\n+\t\treturn \"Hello\"\n+\t}\n \treturn \"Hello, \" + name\n }\n@@ -20,3 +22,4 @@\n func Bye() {\n+\tlog.Print(\"bye\")\n }\n"),
	}
	full := ReviewPost{
		Repo: "acme/widget", Number: 12, CommitID: "bbb222", Event: ReviewComment, Marker: "rl-golden/pass-2/pr-12",
		Summary: "  Two problems and a nit.\n",
		Findings: []ReviewPostFinding{
			{Title: "An empty name is not checked", Body: "Greet(\"\") greets nobody.\n\n**Failure scenario:** a bare comma.", Place: &ReviewPlace{Path: "greet.go", Line: 4}},
			{Title: " The guard spans the block ", Body: "Say why.", Place: &ReviewPlace{Path: "greet.go", StartLine: 4, Line: 7, Side: "RIGHT"}},
			{Title: "The old signature is gone", Body: "Callers break.", Place: &ReviewPlace{Path: "greet.go", Line: 3, Side: "LEFT"}},
			{Title: "Bye logs", Body: "Use the logger.\nIt has levels.", Place: &ReviewPlace{Path: "greet.go", Line: 23}},
			{Title: "Off the diff", Body: "The README is stale.\nIt still says Hi.", Place: &ReviewPlace{Path: "README.md", Line: 9}},
			{Title: "A span off the diff", Body: "Two lines.", Place: &ReviewPlace{Path: "greet.go", StartLine: 12, Line: 14}},
			{Title: "A span across hunks", Body: "Not one hunk.", Place: &ReviewPlace{Path: "greet.go", StartLine: 5, Line: 23}},
			{Title: "A file", Body: "The whole file.", Place: &ReviewPlace{Path: "docs/greet.md"}},
			{Title: "No place", Body: "In general."},
		},
		Rulings: []string{"`f-1111` resolved: the guard is there.", "`f-2222` still open: the test is missing."},
		Footer:  "\nReviewed by codex (gpt-5.5) with 3-tier-review.\n",
	}
	bare := ReviewPost{Repo: "acme/widget", Number: 12, CommitID: "bbb222", Event: ReviewApprove, Marker: "rl-golden/pass-1/pr-12", Summary: "Looks right."}
	// A Finding post-processor's body lines go just above the footer
	// (LEG-1084); legato-v1 has none, so the two above have none.
	lines := full
	lines.Marker = "rl-golden/pass-3/pr-12"
	lines.BodyLines = []string{" 9 files in this pull request: 4 changed since pass 2, all read; 2 skimmed (generated, lockfile).\n", "A second line."}
	for name, post := range map[string]ReviewPost{"compose-review-full": full, "compose-review-bare": bare, "compose-review-body-lines": lines} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			body, comments, inline := composeReview(post, diff)
			encoded, err := json.MarshalIndent(comments, "", "  ")
			if err != nil {
				t.Fatal(err)
			}
			got := fmt.Sprintf("=== body\n%s\n=== comments\n%s\n=== inline\n%v\n", body, encoded, inline)
			assertComposeGolden(t, name, got)
		})
	}
}

func assertComposeGolden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join(composeGoldenDir, name+".golden")
	want, err := os.ReadFile(path)
	if *updateBriefs {
		if err == nil && bytes.Equal(want, []byte(got)) {
			return
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	if err != nil {
		t.Fatalf("%s: %v (-update writes it)", path, err)
	}
	if !bytes.Equal(want, []byte(got)) {
		t.Errorf("%s differs from what composeReview says now (-update rewrites it):\n--- want\n%s\n--- got\n%s", path, want, strings.TrimSpace(got))
	}
}
