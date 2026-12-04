package workflow_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/workflow"
)

func pageFile(top string) []byte {
	return []byte("schema_version: 2\nname: pages\ntitle: Pages\n" + top +
		"inputs:\n  repo: {type: string, required: true}\n" +
		"steps:\n  - id: note\n    title: Note\n    type: task.note\n    with:\n      task: LEG-1\n      body: hi\n")
}

func TestAWorkflowSaysWhichPagesOfferIt(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		top    string
		offers map[string]bool
	}{
		"any page":      {"", map[string]bool{"github.pr": true, "jira.issue": true, "site:localhost:5173": true}},
		"pull requests": {"page: {kinds: [github.pr, github.issue]}\n", map[string]bool{"github.pr": true, "github.issue": true, "github.repo": false}},
		"none":          {"page: {off: true}\n", map[string]bool{"github.pr": false, "jira.issue": false}},
	} {
		d, err := workflow.Parse("pages.yaml", pageFile(tc.top))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		// A run keeps its definition as JSON, and the API serves it so.
		encoded, err := json.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		var kept workflow.Definition
		if err := json.Unmarshal(encoded, &kept); err != nil {
			t.Fatal(err)
		}
		for kind, want := range tc.offers {
			if got := d.OfferedOn(kind); got != want {
				t.Errorf("%s: OfferedOn(%q) = %v, want %v", name, kind, got, want)
			}
			if got := kept.OfferedOn(kind); got != want {
				t.Errorf("%s: kept OfferedOn(%q) = %v, want %v", name, kind, got, want)
			}
		}
	}
}

func TestAWorkflowsPageBlockIsChecked(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ top, want string }{
		"empty":         {"page: {}\n", "page needs kinds or off: true"},
		"both":          {"page: {off: true, kinds: [github.pr]}\n", "page takes kinds or off: true, not both"},
		"bad kind":      {"page: {kinds: [GitHub PR]}\n", `page kind "GitHub PR"`},
		"repeated kind": {"page: {kinds: [github.pr, github.pr]}\n", `page kind "github.pr" is listed twice`},
		"unknown field": {"page: {sites: [github]}\n", "sites"},
	} {
		_, err := workflow.Parse("pages.yaml", pageFile(tc.top))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want it to say %q", name, err, tc.want)
		}
	}
}

func TestThePageKindsOfAPageBlockCanNameASite(t *testing.T) {
	t.Parallel()
	d, err := workflow.Parse("pages.yaml", pageFile("page: {kinds: [\"site:localhost:5173\", burnlite.task]}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if !d.OfferedOn("site:localhost:5173") || !d.OfferedOn("burnlite.task") || d.OfferedOn("github.pr") {
		t.Fatalf("page = %+v", d.Page)
	}
}

func TestReviewLoopIsOfferedOnPullRequestsOnly(t *testing.T) {
	t.Parallel()
	loop := workflow.BuiltInReviewLoop()
	if !loop.OfferedOn("github.pr") || loop.OfferedOn("github.repo") {
		t.Fatalf("review-loop page = %+v", loop.Page)
	}
}
