package service

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/github"
)

// pullFixture is a pull request as GitHub's GraphQL answers it: open at
// head, mergeable, with these parts replaced.
func pullFixture(t *testing.T, parts map[string]string) github.Pull {
	t.Helper()
	fields := map[string]string{"number": "2202", "state": `"OPEN"`, "isDraft": "false", "headRefOid": `"head1"`, "headRefName": `"atd-6"`, "baseRefName": `"main"`,
		"mergeable": `"MERGEABLE"`, "mergeStateStatus": `"CLEAN"`, "reviewDecision": "null"}
	checks := ""
	for key, value := range parts {
		if key == "checks" {
			checks = value
			continue
		}
		fields[key] = value
	}
	fields["commits"] = `{"nodes":[{"commit":{"oid":"head1","statusCheckRollup":{"state":"PENDING","contexts":{"pageInfo":{"hasNextPage":false},"nodes":[` + checks + `]}}}}]}`
	var body []string
	for key, value := range fields {
		body = append(body, `"`+key+`":`+value)
	}
	var pull github.Pull
	if err := json.Unmarshal([]byte("{"+strings.Join(body, ",")+"}"), &pull); err != nil {
		t.Fatal(err)
	}
	return pull
}

// ghRun is a check run of workflow ci on pull_request, as GitHub lists it.
func ghRun(name, conclusion string, id int, required bool) string {
	return ghRunOf("ci", name, conclusion, id, required)
}

// ghRunIn is a check run of workflow ci on pull_request in a check suite:
// one to a workflow run, which its re-runs keep.
func ghRunIn(suite int, name, conclusion string, id int, required bool) string {
	raw, _ := json.Marshal(suite)
	return strings.Replace(ghRun(name, conclusion, id, required), `"checkSuite":{`, `"checkSuite":{"databaseId":`+string(raw)+`,`, 1)
}

func ghRunOf(workflow, name, conclusion string, id int, required bool) string {
	status, concluded := "COMPLETED", `"`+conclusion+`"`
	if conclusion == "" {
		status, concluded = "QUEUED", "null"
	}
	raw, _ := json.Marshal(required)
	idRaw, _ := json.Marshal(id)
	return `{"__typename":"CheckRun","name":"` + name + `","status":"` + status + `","conclusion":` + concluded + `,"databaseId":` + string(idRaw) +
		`,"isRequired":` + string(raw) + `,"checkSuite":{"workflowRun":{"event":"pull_request","workflow":{"name":"` + workflow + `"}}}}`
}

const oneApprovalRule = `{"rules":{"nodes":[{"type":"PULL_REQUEST","parameters":{"requiredApprovingReviewCount":1}}]}}`

func baseFailing(name string) string {
	return `{"target":{"history":{"nodes":[{"statusCheckRollup":{"contexts":{"nodes":[{"__typename":"CheckRun","name":"` + name +
		`","status":"COMPLETED","conclusion":"FAILURE","databaseId":1,"checkSuite":{"workflowRun":{"event":"push","workflow":{"name":"ci"}}}}]}}}]}}}`
}

// The verdict of a pull request from GitHub's answer alone: what is
// missing, headline first.
func TestPRVerdict(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		pull    map[string]string
		state   string
		reasons []string
		notes   []string
	}{
		"ready": {
			pull:  map[string]string{"checks": ghRun("go", "SUCCESS", 1, true), "reviewDecision": `"APPROVED"`, "latestOpinionatedReviews": `{"nodes":[{"state":"APPROVED","authorCanPushToRepository":true,"commit":{"oid":"head1"}}]}`},
			state: PRReady,
		},
		"pending E2E": {
			pull:  map[string]string{"checks": ghRun("go", "SUCCESS", 1, true) + "," + ghRun("E2E", "", 2, false), "mergeStateStatus": `"UNSTABLE"`},
			state: PRRunning, reasons: []string{"Checks running (E2E)"},
		},
		"#2202: pending E2E, and blocked by a required review": {
			pull: map[string]string{"checks": ghRun("go", "SUCCESS", 1, true) + "," + ghRun("Native Playwright E2E", "", 2, false),
				"mergeStateStatus": `"BLOCKED"`, "baseRef": oneApprovalRule,
				"latestOpinionatedReviews": `{"nodes":[{"state":"APPROVED","authorCanPushToRepository":false,"commit":{"oid":"head1"}}]}`},
			state: PRRunning, reasons: []string{"Checks running (Native Playwright E2E)", "Blocked: needs a required review"},
		},
		"blocked by a required review": {
			pull:  map[string]string{"checks": ghRun("go", "SUCCESS", 1, true), "mergeStateStatus": `"BLOCKED"`, "reviewDecision": `"REVIEW_REQUIRED"`},
			state: PRNeedsReview, reasons: []string{"Blocked: needs a required review"},
		},
		"blocked for a reason GitHub does not give": {
			pull:  map[string]string{"checks": ghRun("go", "SUCCESS", 1, true), "mergeStateStatus": `"BLOCKED"`, "reviewDecision": `"APPROVED"`},
			state: PRBlocked, reasons: []string{"Blocked by branch protection"},
		},
		"blocked only by the required check that runs": {
			pull:  map[string]string{"checks": ghRun("go", "", 1, true), "mergeStateStatus": `"BLOCKED"`, "reviewDecision": `"APPROVED"`},
			state: PRRunning, reasons: []string{"Checks running (go)"},
		},
		"a required check that has not reported": {
			pull: map[string]string{"checks": ghRun("go", "SUCCESS", 1, true), "mergeStateStatus": `"BLOCKED"`, "reviewDecision": `"APPROVED"`,
				"baseRef": `{"rules":{"nodes":[{"type":"REQUIRED_STATUS_CHECKS","parameters":{"requiredStatusChecks":[{"context":"go"},{"context":"deploy"}]}}]}}`},
			state: PRRunning, reasons: []string{"Checks running (deploy)"},
		},
		"changes requested": {
			pull:  map[string]string{"checks": ghRun("go", "SUCCESS", 1, true), "mergeStateStatus": `"BLOCKED"`, "reviewDecision": `"CHANGES_REQUESTED"`},
			state: PRChangesRequested, reasons: []string{"Changes requested"},
		},
		"failing": {
			pull:  map[string]string{"checks": ghRun("web", "FAILURE", 1, false) + "," + ghRun("go", "", 2, false), "mergeStateStatus": `"UNSTABLE"`},
			state: PRFailing, reasons: []string{"CI failing: web", "Checks running (go)"},
		},
		"failing on the base too": {
			pull:  map[string]string{"checks": ghRun("docs", "FAILURE", 1, false), "mergeStateStatus": `"UNSTABLE"`, "baseRef": baseFailing("docs")},
			state: PRReady, notes: []string{"Also failing on main: docs"},
		},
		"a required check failing on the base too still blocks": {
			pull:  map[string]string{"checks": ghRun("docs", "FAILURE", 1, true), "mergeStateStatus": `"BLOCKED"`, "baseRef": baseFailing("docs")},
			state: PRFailing, reasons: []string{"CI failing: docs"},
		},
		"cancelled is not failed": {
			pull:  map[string]string{"checks": ghRun("go", "SUCCESS", 1, false) + "," + ghRun("web", "CANCELLED", 2, false), "mergeStateStatus": `"UNSTABLE"`},
			state: PRReady, notes: []string{"Cancelled: web"},
		},
		"a required check cancelled": {
			pull:  map[string]string{"checks": ghRun("go", "CANCELLED", 1, true), "mergeStateStatus": `"BLOCKED"`},
			state: PRCancelled, reasons: []string{"Check cancelled: go"},
		},
		"#502: cancelled and failed runs re-run green": {
			pull: map[string]string{"checks": strings.Join([]string{ghRun("go", "CANCELLED", 10, false), ghRun("go", "FAILURE", 11, false), ghRun("go", "SUCCESS", 12, false),
				ghRun("web", "CANCELLED", 13, false), ghRun("web", "SUCCESS", 14, false), ghRun("stack-status", "CANCELLED", 15, false), ghRun("stack-status", "SKIPPED", 16, false)}, ",")},
			state: PRReady,
		},
		"#504: an older run re-run green does not hide a newer run's failure": {
			pull: map[string]string{"checks": ghRunIn(9, "go", "FAILURE", 60, true) + "," + ghRunIn(8, "go", "SUCCESS", 99, true) + "," + ghRunIn(8, "web", "SUCCESS", 98, true),
				"mergeStateStatus": `"BLOCKED"`, "reviewDecision": `"APPROVED"`},
			state: PRFailing, reasons: []string{"CI failing: go"},
		},
		"#504, not required": {
			pull:  map[string]string{"checks": ghRunIn(8, "go", "SUCCESS", 99, false) + "," + ghRunIn(9, "go", "FAILURE", 60, false), "mergeStateStatus": `"UNSTABLE"`},
			state: PRFailing, reasons: []string{"CI failing: go"},
		},
		"a newer run under way over an older one's success": {
			pull:  map[string]string{"checks": ghRunIn(9, "go", "", 60, false) + "," + ghRunIn(8, "go", "SUCCESS", 99, false), "mergeStateStatus": `"UNSTABLE"`},
			state: PRRunning, reasons: []string{"Checks running (go)"},
		},
		"#502 in its suites: the newest run re-run green": {
			pull: map[string]string{"checks": strings.Join([]string{ghRunIn(7, "go", "FAILURE", 11, false), ghRunIn(8, "go", "CANCELLED", 10, false), ghRunIn(8, "go", "SUCCESS", 12, false),
				ghRunIn(8, "web", "CANCELLED", 13, false), ghRunIn(8, "web", "SUCCESS", 14, false)}, ",")},
			state: PRReady,
		},
		"a re-run under way": {
			pull:  map[string]string{"checks": ghRun("go", "FAILURE", 11, false) + "," + ghRun("go", "", 12, false), "mergeStateStatus": `"UNSTABLE"`},
			state: PRRunning, reasons: []string{"Checks running (go)"},
		},
		"two workflows with a job of one name": {
			pull:  map[string]string{"checks": ghRunOf("docs", "build", "FAILURE", 11, false) + "," + ghRunOf("release", "build", "SUCCESS", 12, false), "mergeStateStatus": `"UNSTABLE"`},
			state: PRFailing, reasons: []string{"CI failing: build"},
		},
		"draft": {
			pull:  map[string]string{"isDraft": "true", "mergeStateStatus": `"DRAFT"`, "checks": ghRun("web", "FAILURE", 1, false)},
			state: PRDraft, reasons: []string{"Draft", "CI failing: web"},
		},
		"DIRTY": {
			pull:  map[string]string{"mergeable": `"CONFLICTING"`, "mergeStateStatus": `"DIRTY"`, "checks": ghRun("go", "SUCCESS", 1, true)},
			state: PRConflicts, reasons: []string{"Conflicts"},
		},
		"BEHIND": {
			pull:  map[string]string{"mergeStateStatus": `"BEHIND"`, "checks": ghRun("go", "SUCCESS", 1, true)},
			state: PRBehind, reasons: []string{"Behind its base"},
		},
		"GitHub still works it out": {
			pull:  map[string]string{"mergeable": `"UNKNOWN"`, "mergeStateStatus": `"UNKNOWN"`, "checks": ghRun("go", "SUCCESS", 1, true)},
			state: PRUnknown, reasons: []string{"GitHub is working out if it merges"},
		},
		"approved at an older commit": {
			pull: map[string]string{"checks": ghRun("go", "SUCCESS", 1, true), "reviewDecision": `"APPROVED"`,
				"latestOpinionatedReviews": `{"nodes":[{"state":"APPROVED","authorCanPushToRepository":true,"commit":{"oid":"older"}}]}`},
			state: PRReady, notes: []string{"Approved at an older commit"},
		},
		"#2772: checks held while the branch conflicts did not fail": {
			pull: map[string]string{"mergeable": `"CONFLICTING"`, "mergeStateStatus": `"DIRTY"`,
				"checks": ghRun("Maintenance Mode", "ACTION_REQUIRED", 1, false) + "," + ghRun("lint", "ACTION_REQUIRED", 2, false) + "," + ghRun("go", "SUCCESS", 3, false)},
			state: PRConflicts, reasons: []string{"Conflicts"},
			notes: []string{"Checks did not run: Maintenance Mode, lint (GitHub held them while the branch conflicts with main)"},
		},
		"a check waiting for approval to run": {
			pull:  map[string]string{"checks": ghRun("deploy", "ACTION_REQUIRED", 1, false) + "," + ghRun("go", "SUCCESS", 2, false)},
			state: PRReady, notes: []string{"Checks did not run: deploy (GitHub held them: a workflow waits for approval, or they are stale)"},
		},
		"a required check that did not run": {
			pull:  map[string]string{"checks": ghRun("go", "STALE", 1, true), "mergeStateStatus": `"BLOCKED"`, "reviewDecision": `"APPROVED"`},
			state: PRBlocked, reasons: []string{"Required check did not run: go (GitHub held them: a workflow waits for approval, or they are stale)"},
		},
		"merged": {pull: map[string]string{"state": `"MERGED"`, "checks": ghRun("go", "FAILURE", 1, true)}, state: PRMerged},
		"closed": {pull: map[string]string{"state": `"CLOSED"`, "mergeable": `"CONFLICTING"`}, state: PRClosed},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			v := newPRStatus("autopilot-dev/autopilot", watchOf(pullFixture(t, c.pull)), time.Now()).Verdict()
			var reasons []string
			for _, r := range v.Reasons {
				reasons = append(reasons, r.Text)
			}
			if v.State != c.state || !slices.Equal(reasons, c.reasons) {
				t.Fatalf("%s %q, want %s %q", v.State, reasons, c.state, c.reasons)
			}
			if c.notes != nil && !slices.Equal(v.Notes, c.notes) {
				t.Fatalf("notes %q, want %q", v.Notes, c.notes)
			}
			if len(reasons) > 0 && v.Label != reasons[0] {
				t.Fatalf("label %q, want the first reason", v.Label)
			}
		})
	}
}

// A failing run of an older head is not on the rollup of the head read: the
// status is of the current head's checks only, and names that head.
func TestPRStatusIsOfTheCurrentHead(t *testing.T) {
	t.Parallel()
	failing := newPRStatus("a/b", watchOf(pullFixture(t, map[string]string{"checks": ghRun("web", "FAILURE", 1, true)})), time.Now())
	pushed := pullFixture(t, map[string]string{"headRefOid": `"head2"`, "checks": ghRun("web", "SUCCESS", 2, true)})
	// The commits list answers for the head: one still naming another
	// commit (a push between GitHub's two reads) has no checks to report.
	if v := newPRStatus("a/b", watchOf(pushed), time.Now()).Verdict(); v.State != PRUnknown {
		t.Fatalf("checks of head1 reported for head2: %+v", v)
	}
	if failing.Verdict().State != PRFailing {
		t.Fatalf("%+v", failing.Verdict())
	}
}

// GraphQL names a bot without the suffix REST, and Legato's settings, give it.
func TestAReadNamesItsAuthorAsRESTDoes(t *testing.T) {
	t.Parallel()
	for raw, want := range map[string]string{
		`{"__typename":"Bot","login":"legato-author"}`: "legato-author[bot]",
		`{"__typename":"User","login":"octocat"}`:      "octocat",
		`null`: "",
	} {
		if got := watchOf(pullFixture(t, map[string]string{"author": raw})).Author; got != want {
			t.Errorf("%s: author = %q, want %q", raw, got, want)
		}
	}
}

// A head whose checks did not run reports them as such, never failing or
// passing (LEG-1113).
func TestAStatusNamesTheChecksThatDidNotRun(t *testing.T) {
	t.Parallel()
	pull := pullFixture(t, map[string]string{"mergeable": `"CONFLICTING"`, "mergeStateStatus": `"DIRTY"`,
		"checks": ghRun("Maintenance Mode", "ACTION_REQUIRED", 1, false) + "," + ghRun("go", "SUCCESS", 2, false)})
	view := newPRStatus("a/b", watchOf(pull), time.Now()).View()
	// Optional, it holds nothing up: CI reads as passing, as with an
	// optional cancelled check.
	if len(view.Failing) != 0 || !slices.Equal(view.NotRun, []string{"Maintenance Mode"}) || view.Checks != CheckPassing || view.CheckWord() != "pass" {
		t.Fatalf("view %+v (word %q)", view, view.CheckWord())
	}
	// Required, CI waits for it to run.
	required := pullFixture(t, map[string]string{"checks": ghRun("go", "ACTION_REQUIRED", 1, true)})
	if view := newPRStatus("a/b", watchOf(required), time.Now()).View(); view.Checks != CheckNotRun || view.CheckWord() != "pending" {
		t.Fatalf("required: view %+v (word %q)", view, view.CheckWord())
	}
}
