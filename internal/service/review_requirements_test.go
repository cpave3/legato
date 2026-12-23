package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
)

func jiraCard(id, title, ticket, local string) *store.Task {
	provider := "jira"
	return &store.Task{ID: id, Title: title, Provider: &provider, RemoteID: &id, RemoteDescriptionMD: ticket, DescriptionMD: local}
}

// A Jira card's task section gives the ticket's text, not only the card's
// own Legato details.
func TestTheTaskSectionGivesAJiraCardsTicketText(t *testing.T) {
	t.Parallel()
	in := ReviewPromptInput{ReviewStageInput: ReviewStageInput{Loop: ReviewLoop{TaskID: "own-wr-1"}}, Run: "wr-1",
		Card: jiraCard("AG-1", "Add the export", "Export as CSV.", "Use the new writer.")}
	got := v1Task(in)
	for _, want := range []string{"# Add the export", "Export as CSV.", "## Legato details\n\nUse the new writer."} {
		if !strings.Contains(got, want) {
			t.Errorf("the section lacks %q:\n%s", want, got)
		}
	}
}

// The task section gives the requirements as the pass read them, in place
// of the card's copy.
func TestTheTaskSectionGivesTheRequirementsAsReadNow(t *testing.T) {
	t.Parallel()
	in := ReviewPromptInput{ReviewStageInput: ReviewStageInput{Loop: ReviewLoop{TaskID: "own-wr-1"}}, Run: "wr-1",
		Card:         jiraCard("AG-1", "Add the export", "Export as CSV.", ""),
		Requirements: &ReviewRequirements{TaskID: "AG-1", Source: "jira", Key: "AG-1", Title: "Add the export", Text: "Export as CSV and JSON."}}
	got := v1Task(in)
	if !strings.Contains(got, "Export as CSV and JSON.") || strings.Contains(got, "Export as CSV.\n") {
		t.Errorf("the section:\n%s", got)
	}
	for _, noise := range []string{"changed", "could not"} {
		if strings.Contains(got, noise) {
			t.Errorf("unchanged requirements say %q:\n%s", noise, got)
		}
	}
}

// Requirements that changed since the author was given them: the section
// names the change, gives the diff and makes an unmet change blocking.
func TestChangedRequirementsAreShownAsADiffTheReviewerMustBlockOn(t *testing.T) {
	t.Parallel()
	in := ReviewPromptInput{ReviewStageInput: ReviewStageInput{Loop: ReviewLoop{TaskID: "AG-1"}, Pass: 1},
		Task: jiraCard("AG-1", "Add the export", "Export as CSV and JSON.", ""),
		Requirements: &ReviewRequirements{TaskID: "AG-1", Source: "jira", Key: "AG-1", Title: "Add the export", Text: "Export as CSV and JSON.",
			Since: "the build started", Diff: "-Export as CSV.\n+Export as CSV and JSON.\n"}}
	got := v1Task(in)
	for _, want := range []string{"The ticket changed since the build started", "<requirements-diff>", "+Export as CSV and JSON.", "`blocking`", "cite"} {
		if !strings.Contains(got, want) {
			t.Errorf("the section lacks %q:\n%s", want, got)
		}
	}
}

// On a later pass a changed requirement may be unmet anywhere, so its
// finding is critical.
func TestOnALaterPassAnUnmetChangedRequirementIsCritical(t *testing.T) {
	t.Parallel()
	in := ReviewPromptInput{ReviewStageInput: ReviewStageInput{Loop: ReviewLoop{TaskID: "plain"}, Pass: 3}, Baseline: ReviewBaseline{Pass: 2},
		Task:         &store.Task{ID: "plain", Title: "Fix it"},
		Requirements: &ReviewRequirements{TaskID: "plain", Key: "plain", Title: "Fix it", Text: "And the other one.", Since: "pass 2", Diff: "+And the other one.\n"}}
	got := v1Task(in)
	for _, want := range []string{"The task changed since pass 2", "`critical`"} {
		if !strings.Contains(got, want) {
			t.Errorf("the section lacks %q:\n%s", want, got)
		}
	}
}

// A source the pass could not read: the section says the requirements are
// the last version Legato knew, and why.
func TestUnreadRequirementsSayTheyAreTheLastKnownVersion(t *testing.T) {
	t.Parallel()
	in := ReviewPromptInput{ReviewStageInput: ReviewStageInput{Loop: ReviewLoop{TaskID: "AG-1"}, Pass: 1},
		Task:         jiraCard("AG-1", "Add the export", "Export as CSV.", ""),
		Requirements: &ReviewRequirements{TaskID: "AG-1", Source: "jira", Key: "AG-1", Title: "Add the export", Text: "Export as CSV.", Unread: "Jira answered 503"}}
	got := v1Task(in)
	if !strings.Contains(got, "Legato could not read AG-1 from Jira now (Jira answered 503)") || !strings.Contains(got, "last version Legato knew") {
		t.Errorf("the section:\n%s", got)
	}
}

// fakeTickets is the ticket sources: each card's ticket as the source has
// it now, or err; saved names the cards a refresh was asked to write.
type fakeTickets struct {
	now   map[string]store.Task
	err   error
	saved []string
}

func (f *fakeTickets) RefreshTicket(_ context.Context, taskID string, save bool) (*store.Task, error) {
	if f.err != nil {
		return nil, f.err
	}
	t, ok := f.now[taskID]
	if !ok {
		return nil, ErrNotATicket
	}
	if save {
		f.saved = append(f.saved, taskID)
	}
	return &t, nil
}

// requirementsFixture is a run's loop on card, whose run took the card
// with the text given when it was made (the snapshot the author built
// against).
func requirementsFixture(t *testing.T, card store.Task, given string, tickets *fakeTickets) (*ReviewPassService, *linkFixture, ReviewLoop, string) {
	t.Helper()
	f := newLinkFixture(t)
	card.Status = "Doing"
	f.ok(f.db.CreateTask(context.Background(), card))
	f.run("wr-1", card.ID, "")
	inputs, _ := json.Marshal(map[string]any{"task": map[string]any{"id": card.ID, "title": card.Title, "description": given}})
	f.exec(`UPDATE workflow_runs SET inputs_json = ? WHERE id = ?`, string(inputs), "wr-1")
	loop := f.loop(store.ReviewLoop{RunID: "wr-1", HostTask: "own-wr-1", LinkedTask: card.ID}, store.ReviewLoopPR{Number: 7})
	opts := ReviewPassOptions{}
	if tickets != nil {
		opts.Tickets = tickets
	}
	return NewReviewPassService(f.db, opts), f, ReviewLoop{TaskID: "own-wr-1", Repo: "Acme/Widget"}, loop
}

// A plain Legato task is its own source: its description edited since the
// run took it is a change since the build started.
func TestAPlainTasksEditSinceTheRunStartedIsAChange(t *testing.T) {
	t.Parallel()
	s, _, l, _ := requirementsFixture(t, store.Task{ID: "card", Title: "Fix it", DescriptionMD: "Fix both bugs."}, "Fix the bug.", nil)
	got := s.passRequirements(context.Background(), l, 1, true)
	if got == nil || got.Text != "Fix both bugs." || got.Since != "the build started" || !strings.Contains(got.Diff, "+Fix both bugs.") || got.Unread != "" {
		t.Fatalf("requirements %+v", got)
	}
}

// A Jira card's ticket is read from Jira and saved to the card; a ticket
// changed in Jira since the run took it is a change.
func TestAJiraTicketChangedSinceTheBuildIsReadAndSaved(t *testing.T) {
	t.Parallel()
	card := *jiraCard("AG-1", "Add the export", "Export as CSV.", "")
	now := card
	now.RemoteDescriptionMD = "Export as CSV and JSON."
	tickets := &fakeTickets{now: map[string]store.Task{"AG-1": now}}
	s, _, l, _ := requirementsFixture(t, card, "Export as CSV.", tickets)
	got := s.passRequirements(context.Background(), l, 1, true)
	if got == nil || got.Source != "jira" || got.Key != "AG-1" || got.Text != "Export as CSV and JSON." || !got.Changed() {
		t.Fatalf("requirements %+v", got)
	}
	if len(tickets.saved) != 1 || tickets.saved[0] != "AG-1" {
		t.Errorf("saved %v", tickets.saved)
	}
}

// The scope preview reads the ticket without saving it.
func TestAPreviewReadsTheTicketWithoutSavingIt(t *testing.T) {
	t.Parallel()
	card := *jiraCard("AG-1", "Add the export", "Export as CSV.", "")
	tickets := &fakeTickets{now: map[string]store.Task{"AG-1": card}}
	s, _, l, _ := requirementsFixture(t, card, "Export as CSV.", tickets)
	if got := s.passRequirements(context.Background(), l, 1, false); got == nil || got.Changed() {
		t.Fatalf("requirements %+v", got)
	}
	if len(tickets.saved) != 0 {
		t.Errorf("saved %v", tickets.saved)
	}
}

// An unchanged source is no change, and the line for the review is empty.
func TestAnUnchangedSourceIsNoChange(t *testing.T) {
	t.Parallel()
	card := *jiraCard("AG-1", "Add the export", "Export as CSV.", "")
	s, _, l, _ := requirementsFixture(t, card, "Export as CSV.", &fakeTickets{now: map[string]store.Task{"AG-1": card}})
	got := s.passRequirements(context.Background(), l, 1, true)
	if got == nil || got.Changed() || got.Unread != "" || got.Line() != "" {
		t.Fatalf("requirements %+v", got)
	}
}

// A later pass compares with the version the last pass used, so a change
// is told once, on the pass that first saw it.
func TestALaterPassComparesWithTheVersionTheLastPassUsed(t *testing.T) {
	t.Parallel()
	s, f, l, loop := requirementsFixture(t, store.Task{ID: "card", Title: "Fix it", DescriptionMD: "Fix both bugs."}, "Fix the bug.", nil)
	used, _ := json.Marshal(ReviewPassManifest{Requirements: &ReviewRequirements{TaskID: "card", Key: "card", Title: "Fix it", Text: "Fix both bugs."}})
	f.exec(`INSERT INTO review_loop_passes (loop_id, pass, state, baseline_pass, manifest, started_at) VALUES (?, 1, 'posted', 0, ?, '2026-11-30T05:01:00Z')`, loop, string(used))
	got := s.passRequirements(context.Background(), l, 2, true)
	if got == nil || got.Since != "pass 1" || got.Changed() {
		t.Fatalf("pass 2, unchanged since pass 1: %+v", got)
	}

	f.exec(`UPDATE tasks SET description_md = ? WHERE id = ?`, "Fix all three bugs.", "card")
	got = s.passRequirements(context.Background(), l, 2, true)
	if got == nil || got.Since != "pass 1" || !strings.Contains(got.Diff, "-Fix both bugs.") || !strings.Contains(got.Diff, "+Fix all three bugs.") {
		t.Fatalf("pass 2, edited since pass 1: %+v", got)
	}
}

// Ticking a Burnlite Checklist item is not a change of what it asks.
func TestADoneMarkIsNoChange(t *testing.T) {
	t.Parallel()
	if diff := requirementsDiff("T", "## Checklist\n\n- [ ] first\n- [ ] second\n", "T", "## Checklist\n\n- [x] first\n- [X] second\n"); diff != "" {
		t.Errorf("diff %q", diff)
	}
	if diff := requirementsDiff("T", "- [ ] first\n", "T", "- [ ] first\n- [ ] third\n"); !strings.Contains(diff, "+- [ ] third") {
		t.Errorf("diff %q", diff)
	}
}

// A source that cannot be read: the pass goes on with the card's copy and
// says why; a change in that copy since the build is still a change.
func TestAnUnreachableSourceUsesTheCardsCopyAndSaysWhy(t *testing.T) {
	t.Parallel()
	card := *jiraCard("AG-1", "Add the export", "Export as CSV.", "")
	s, _, l, _ := requirementsFixture(t, card, "Export as CSV.", &fakeTickets{err: errors.New("Jira answered 503")})
	got := s.passRequirements(context.Background(), l, 1, true)
	if got == nil || got.Text != "Export as CSV." || got.Changed() || !strings.Contains(got.Unread, "Jira answered 503") {
		t.Fatalf("requirements %+v", got)
	}
	if !strings.Contains(got.Line(), "could not read AG-1 from Jira") {
		t.Errorf("line %q", got.Line())
	}
}

// With no connection to the ticket's provider here (a worker's copy of a
// handed-off ticket), the card's copy is used, and said so.
func TestATicketWithNoSourceHereUsesTheCardsCopy(t *testing.T) {
	t.Parallel()
	card := *jiraCard("AG-1", "Add the export", "Export as CSV.", "")
	s, _, l, _ := requirementsFixture(t, card, "Export as CSV.", nil)
	got := s.passRequirements(context.Background(), l, 1, true)
	if got == nil || got.Text != "Export as CSV." || got.Unread != "" || !strings.Contains(got.NoSource, "no connection to Jira") {
		t.Fatalf("requirements %+v", got)
	}
	if got.Line() != "" {
		t.Errorf("the posted review says %q on every pass", got.Line())
	}
	in := ReviewPromptInput{ReviewStageInput: ReviewStageInput{Loop: l, Pass: 1}, Requirements: got}
	if section := v1Task(in); !strings.Contains(section, "the card's copy of AG-1") {
		t.Errorf("the section:\n%s", section)
	}
}

// The posted review names a change, then the post-processors' lines.
func TestAPostedReviewSaysTheRequirementsChanged(t *testing.T) {
	t.Parallel()
	m, _ := json.Marshal(ReviewPassManifest{Digest: "sha256:x",
		Requirements: &ReviewRequirements{TaskID: "AG-1", Source: "jira", Key: "AG-1", Since: "the build started", Diff: "+more\n"},
		BodyLines:    []ReviewManifestBodyLine{{Module: "coverage-line", PR: 7, Text: "Reviewed 3 files."}}})
	manifest := string(m)
	got := passBodyLines(store.HandoffReviewPass{Manifest: &manifest}, 7)
	want := []string{"Requirements: the ticket changed since the build started; this pass reviewed against its current version.", "Reviewed 3 files."}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("lines %q", got)
	}
}
