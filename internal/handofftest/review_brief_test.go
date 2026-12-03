package handofftest

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// briefFile reviews #12, and once the loop is approved writes a brief, then
// a second one (compared with the first), and closes.
const briefFile = `schema_version: 2
name: brief-after-review
title: Brief after review
steps:
  - id: open
    title: Open
    type: github.pr.review.open
    with: {repo: acme/widget, pr_number: 12}
  - id: pass
    title: Pass
    type: github.pr.review.pass
    with: {loop: "${{ steps.open.outputs.loop_id }}"}
  - id: confirm
    title: Confirm
    type: github.pr.review.confirm
    with: {loop: "${{ steps.open.outputs.loop_id }}"}
  - id: brief
    title: Brief
    type: github.pr.review.brief
    with: {loop: "${{ steps.open.outputs.loop_id }}"}
  - id: again
    title: Brief again
    type: github.pr.review.brief
    with: {loop: "${{ steps.open.outputs.loop_id }}"}
  - id: close
    title: Close
    type: github.pr.review.close
    with: {loop: "${{ steps.open.outputs.loop_id }}"}
`

// briefEarlyFile writes a brief before any review.
const briefEarlyFile = `schema_version: 2
name: brief-early
title: Brief early
steps:
  - id: open
    title: Open
    type: github.pr.review.open
    with: {repo: acme/widget, pr_number: 12}
  - id: brief
    title: Brief
    type: github.pr.review.brief
    with: {loop: "${{ steps.open.outputs.loop_id }}"}
`

// briefOfLoopFile writes a brief of the loop its input names.
const briefOfLoopFile = `schema_version: 2
name: brief-of-loop
title: Brief of a loop
inputs:
  loop: {type: string, required: true}
steps:
  - id: brief
    title: Brief
    type: github.pr.review.brief
    with: {loop: "${{ workflow.inputs.loop }}"}
`

// approvedForBrief runs briefFile to its first brief step: the loop's pass
// 1 clean and confirmed, and the briefer started.
func (r reviewRun) approvedForBrief(t *testing.T) *store.WorkflowRunView {
	t.Helper()
	view := r.startFile(t, briefFile, nil)
	r.tick()
	r.submit(t, view.Run.TaskID, service.ReviewSubmission{Summary: "Looks right."})
	r.tick()
	r.tick()
	r.tick()
	return r.show(t, view.Run.ID)
}

// briefer is the session of the briefer of the loop the run's host task
// hosts, on the card it runs on, if any.
func (r reviewRun) briefer(t *testing.T, task string) *store.AgentSession {
	t.Helper()
	session, err := r.worker.Store.GetAgentSessionInSlot(context.Background(), r.cardOf(t, task), service.SlotBriefer)
	if err != nil {
		return nil
	}
	return session
}

// submitBrief hands the briefer's brief in.
func (r reviewRun) submitBrief(t *testing.T, task string, sub service.BriefSubmission) (service.BriefSubmitResult, error) {
	t.Helper()
	session := r.briefer(t, task)
	if session == nil {
		t.Fatal("no briefer runs")
	}
	result, err := r.worker.Reviews.SubmitBrief(context.Background(), r.cardOf(t, task), session.ExecutionID, sub)
	r.worker.Settle()
	return result, err
}

func briefItem(kind, title, ref string, line int) service.SubmittedBriefItem {
	return service.SubmittedBriefItem{Kind: kind, Severity: "medium", Title: title, WhyHuman: "Only the operator knows which way the product should go.",
		Check: "Read the lines and decide.", Source: service.BriefSource{Type: "triage", Ref: ref},
		Anchors: []service.SubmittedBriefAnchor{{PR: 12, Path: "greet.go", StartLine: line, EndLine: line + 2}}}
}

func TestABriefStartsOneReadOnlyBrieferAfterApprovalAndCompletesWithItsItems(t *testing.T) {
	r := newReviewRun(t, ReviewPassOptions{})
	view := r.approvedForBrief(t)
	task := view.Run.TaskID
	if s := stepOf(t, view, "brief"); s.Status != service.WorkflowStepWaiting {
		t.Fatalf("brief %q: %s", s.Status, s.Error)
	}
	first := r.briefer(t, task)
	if first == nil {
		t.Fatal("no briefer started")
	}
	spawns := len(r.worker.Tmux.Spawned())
	r.tick()
	if again := r.briefer(t, task); again == nil || again.ExecutionID != first.ExecutionID || len(r.worker.Tmux.Spawned()) != spawns {
		t.Fatalf("a second tick started another briefer: %+v (spawns %d, then %d)", again, spawns, len(r.worker.Tmux.Spawned()))
	}
	spawned := r.worker.Tmux.Spawned()
	last := spawned[len(spawned)-1]
	if !strings.HasSuffix(last.Name, "_"+service.SlotBriefer) {
		t.Fatalf("the briefer started in %s", last.Name)
	}
	prompt := briefOf(t, last)
	for _, want := range []string{"Do not summarise the change", "submit_brief", "<signals>", "approved head `bbb222`", "### Pass 1: clean"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("the briefer's assignment lacks %q:\n%s", want, prompt)
		}
	}
	if strings.Contains(prompt, "[legato") {
		t.Fatal("the briefer's assignment is tagged as a message")
	}
	if !strings.Contains(prompt, "You may only look") {
		t.Fatalf("the briefer is not told it only looks:\n%s", prompt)
	}

	if !strings.Contains(prompt, "`recommendation`") {
		t.Fatalf("the briefer is not told where a recommendation goes:\n%s", prompt)
	}

	submitted := briefItem(service.BriefKindDecision, "Closed loops take a brief", "q1", 3)
	submitted.Recommendation = "  Keep it: a closed loop's record is worth the brief.  "
	result, err := r.submitBrief(t, task, service.BriefSubmission{Items: []service.SubmittedBriefItem{submitted}})
	if err != nil || result.Count != 1 {
		t.Fatalf("submit: %+v, %v", result, err)
	}
	if r.briefer(t, task) != nil {
		t.Fatal("the briefer still runs after it submitted")
	}
	r.tick()
	view = r.show(t, view.Run.ID)
	out := outputs(t, view, "brief")
	items, _ := out["items"].([]any)
	if out["count"] != float64(1) || out["nothing_needed"] != false || len(items) != 1 || !strings.HasPrefix(out["brief_id"].(string), "rb-") {
		t.Fatalf("brief outputs %v", out)
	}
	item := items[0].(map[string]any)
	anchors := item["anchors"].([]any)
	if item["kind"] != service.BriefKindDecision || item["change"] != service.BriefChangeNew || len(anchors) != 1 ||
		anchors[0].(map[string]any)["head_sha"] != "bbb222" || anchors[0].(map[string]any)["excerpt"] != nil {
		t.Fatalf("item %v", item)
	}
	brief, err := r.worker.Store.GetReviewBrief(context.Background(), out["brief_id"].(string))
	if err != nil || brief.Revision != 1 || brief.HostTask != task {
		t.Fatalf("brief %+v, %v", brief, err)
	}
	stored, _ := r.worker.Store.ListReviewBriefItems(context.Background(), brief.ID)
	var pinned []service.BriefAnchor
	_ = json.Unmarshal([]byte(stored[0].Anchors), &pinned)
	if len(pinned) != 1 || pinned[0].Excerpt != "greet.go:3\ngreet.go:4\ngreet.go:5" {
		t.Fatalf("stored anchors %+v", pinned)
	}
	if stored[0].Recommendation != "Keep it: a closed loop's record is worth the brief." || item["recommendation"] != stored[0].Recommendation {
		t.Fatalf("recommendation %q, output %v", stored[0].Recommendation, item["recommendation"])
	}
}

// A check's state is not about the change: the briefer is never given it,
// neither as a signal nor as a kind of item or source to name (LEG-726).
func TestTheBrieferIsGivenNoCheckState(t *testing.T) {
	r := newReviewRun(t, ReviewPassOptions{})
	r.worker.ReviewGitHub.SetChecks("bbb222",
		service.CheckResult{Name: "e2e-matrix", State: service.CheckPassing, Conclusion: "skipped"},
		service.CheckResult{Name: "race-detector", State: service.CheckPassing, Conclusion: "cancelled"})
	view := r.approvedForBrief(t)
	brief, err := r.worker.Store.LatestReviewBrief(context.Background(), r.loopRecord(t, view).ID)
	if err != nil {
		t.Fatal(err)
	}
	spawned := r.worker.Tmux.Spawned()
	prompt := briefOf(t, spawned[len(spawned)-1])
	for _, name := range []string{"e2e-matrix", "race-detector", `"checks"`} {
		if strings.Contains(brief.Signals, name) || strings.Contains(prompt, name) {
			t.Fatalf("the briefer is given %s:\n%s", name, prompt)
		}
	}
	for _, gone := range []string{"CI skipped", "never ran", "the check or the test"} {
		if strings.Contains(prompt, gone) {
			t.Fatalf("the briefer's assignment still says %q", gone)
		}
	}
	for _, rule := range []string{"never an item", "Confirm Go and web CI finish successfully before merging", "mergeable", "branch protection", "merge after"} {
		if !strings.Contains(prompt, rule) {
			t.Fatalf("the briefer's assignment lacks the rule's %q:\n%s", rule, prompt)
		}
	}
}

// The guard after the briefer: items about CI are dropped, the rest kept,
// and the cap counts what is left.
func TestASubmittedBriefLosesItsPipelineItemsOnly(t *testing.T) {
	r := newReviewRun(t, ReviewPassOptions{})
	view := r.approvedForBrief(t)
	items := []service.SubmittedBriefItem{ciItem()}
	for _, ref := range []string{"a", "b", "c", "d", "e", "f", "g"} {
		items = append(items, briefItem(service.BriefKindDecision, "Choice "+ref, ref, 1))
	}
	result, err := r.submitBrief(t, view.Run.TaskID, service.BriefSubmission{Items: items})
	if err != nil || result.Count != 7 {
		t.Fatalf("submit: %+v, %v", result, err)
	}
	stored, _ := r.worker.Store.ListReviewBriefItems(context.Background(), result.BriefID)
	for _, item := range stored {
		if strings.Contains(item.Title, "CI") {
			t.Fatalf("a CI item was stored: %+v", item)
		}
	}
	if len(stored) != 7 {
		t.Fatalf("stored %d items", len(stored))
	}
}

// A briefer is not told to write again an item of the previous brief about
// CI, from before the guard.
func TestThePreviousBriefsPipelineItemsAreNotRepeatedToTheBriefer(t *testing.T) {
	r := newReviewRun(t, ReviewPassOptions{})
	ctx := context.Background()
	view := r.approvedForBrief(t)
	task := view.Run.TaskID
	first, err := r.submitBrief(t, task, service.BriefSubmission{Items: []service.SubmittedBriefItem{
		briefItem(service.BriefKindDecision, "Stays", "q1", 1), briefItem(service.BriefKindDecision, "Old", "q2", 1)}})
	if err != nil {
		t.Fatal(err)
	}
	items, _ := r.worker.Store.ListReviewBriefItems(ctx, first.BriefID)
	for i := range items {
		if items[i].Title == "Old" {
			items[i].Title, items[i].Source = ciItem().Title, `{"type":"check","ref":"go"}`
		}
	}
	if err := r.worker.Store.ReplaceReviewBriefItems(ctx, first.BriefID, items, false, "2026-11-29T00:00:00Z"); err != nil {
		t.Fatal(err)
	}
	r.tick()
	r.tick()
	spawned := r.worker.Tmux.Spawned()
	prompt := briefOf(t, spawned[len(spawned)-1])
	_, previous, found := strings.Cut(prompt, "## The previous brief")
	previous, _, _ = strings.Cut(previous, "## The rules of a brief")
	if !found || !strings.Contains(previous, "Stays") || strings.Contains(previous, "web CI") {
		t.Fatalf("the previous brief's section: %s", previous)
	}
}

// The briefer is told that an item's change is judged by the lines it
// points at, not its words, and which revision each outcome came from
// (LEG-775).
func TestTheBrieferIsToldAnItemsChangeIsJudgedByItsLines(t *testing.T) {
	r := newReviewRun(t, ReviewPassOptions{})
	view := r.approvedForBrief(t)
	task := view.Run.TaskID
	first, err := r.submitBrief(t, task, service.BriefSubmission{Items: []service.SubmittedBriefItem{briefItem(service.BriefKindDecision, "Stays", "q1", 1)}})
	if err != nil {
		t.Fatal(err)
	}
	r.acknowledge(t, first.BriefID, "Stays")
	r.tick()
	r.tick()
	spawned := r.worker.Tmux.Spawned()
	_, previous, _ := strings.Cut(briefOf(t, spawned[len(spawned)-1]), "## The previous brief")
	previous, _, _ = strings.Cut(previous, "## The rules of a brief")
	for _, want := range []string{"Stays [the operator acknowledged it in revision 1]", "rewording an item does not reopen it"} {
		if !strings.Contains(previous, want) {
			t.Errorf("the previous brief's section lacks %q: %s", want, previous)
		}
	}
}

func TestABriefOfNothingSaysNothingIsNeeded(t *testing.T) {
	r := newReviewRun(t, ReviewPassOptions{})
	view := r.approvedForBrief(t)
	if _, err := r.submitBrief(t, view.Run.TaskID, service.BriefSubmission{Nothing: "A rename with tests; nothing a person must judge."}); err != nil {
		t.Fatal(err)
	}
	r.tick()
	out := outputs(t, r.show(t, view.Run.ID), "brief")
	if out["count"] != float64(0) || out["nothing_needed"] != true {
		t.Fatalf("brief outputs %v", out)
	}
}

func TestABriefIsRefusedBeforeTheLoopIsApproved(t *testing.T) {
	r := newReviewRun(t, ReviewPassOptions{})
	view := r.startFile(t, briefEarlyFile, nil)
	r.tick()
	view = r.show(t, view.Run.ID)
	if brief := stepOf(t, view, "brief"); view.Run.Status != "failed" || brief.ErrorCode != service.ReviewRefusalNotApproved {
		t.Fatalf("run %q, brief %q (%s): %s", view.Run.Status, brief.Status, brief.ErrorCode, brief.Error)
	}
}

func TestABriefOfAnotherRunsLoopIsRefused(t *testing.T) {
	r := newReviewRun(t, ReviewPassOptions{})
	held := r.startFile(t, openOnlyFile, pr12)
	loopID, _ := outputs(t, held, "open")["loop_id"].(string)
	view := r.startFile(t, briefOfLoopFile, map[string]string{"loop": loopID})
	if brief := stepOf(t, view, "brief"); view.Run.Status != "failed" || brief.ErrorCode != service.ReviewRefusalLoopNotOwned {
		t.Fatalf("run %q, brief %q (%s): %s", view.Run.Status, brief.Status, brief.ErrorCode, brief.Error)
	}
}

func TestABrieferThatDiesIsStartedOnceMoreThenTheStepFails(t *testing.T) {
	r := newReviewRun(t, ReviewPassOptions{})
	view := r.approvedForBrief(t)
	task := view.Run.TaskID
	first := r.briefer(t, task)
	_ = r.worker.Tmux.Kill("legato-" + task + "_" + service.SlotBriefer)
	r.tick()
	second := r.briefer(t, task)
	if second == nil || second.ExecutionID == first.ExecutionID {
		t.Fatalf("no new briefer: %+v", second)
	}
	if s := stepOf(t, r.show(t, view.Run.ID), "brief"); s.Status != service.WorkflowStepWaiting {
		t.Fatalf("after one death the brief is %q", s.Status)
	}
	_ = r.worker.Tmux.Kill("legato-" + task + "_" + service.SlotBriefer)
	r.tick()
	view = r.show(t, view.Run.ID)
	if s := stepOf(t, view, "brief"); s.ErrorCode != service.ReviewRefusalBriefFailed || !strings.Contains(s.Error, "exited twice") {
		t.Fatalf("after two deaths the brief is %q (%s): %s", s.Status, s.ErrorCode, s.Error)
	}
}

// A later brief marks its items against the one before by key, and judges
// change by what an item is about (the lines it points at, and whether its
// severity rose), never by the briefer's words: an item reworded over the
// same lines carries its acknowledgement over, with the revision it was
// given in; one that points elsewhere starts open with the earlier outcome
// as context (LEG-775).
func TestASecondBriefMarksItemsByKeyAndCarriesAcknowledgementsOver(t *testing.T) {
	r := newReviewRun(t, ReviewPassOptions{})
	ctx := context.Background()
	view := r.approvedForBrief(t)
	task := view.Run.TaskID
	first, err := r.submitBrief(t, task, service.BriefSubmission{Items: []service.SubmittedBriefItem{
		briefItem(service.BriefKindDecision, "Stays", "q1", 1),
		briefItem(service.BriefKindDecision, "Will change", "q2", 1),
		briefItem(service.BriefKindDecision, "Goes away", "q3", 1),
		briefItem(service.BriefKindDecision, "Gets worse", "q5", 1),
	}})
	if err != nil {
		t.Fatal(err)
	}
	items, _ := r.worker.Store.ListReviewBriefItems(ctx, first.BriefID)
	outcomes := service.NewBriefOutcomes(r.worker.Store)
	for _, item := range items {
		if item.Title != "Goes away" {
			if _, err := outcomes.SetBriefItemOutcome(ctx, first.BriefID, item.ID, service.BriefAcknowledged, "seen"); err != nil {
				t.Fatal(err)
			}
		}
	}
	r.tick() // the first brief completes, and the second step starts
	r.tick() // the second brief starts its briefer
	if r.briefer(t, task) == nil {
		t.Fatal("the second brief started no briefer")
	}
	// The briefer writes every item afresh: Stays in other words over a
	// narrower part of the same lines, Will change over other lines of
	// its file, Gets worse at a higher severity.
	reworded := briefItem(service.BriefKindDecision, "Stays, in other words", "q1", 1)
	reworded.WhyHuman, reworded.Check = "Which way the product goes is the operator's call.", "Read lines 2 to 3."
	reworded.Anchors[0].StartLine = 2
	moved := briefItem(service.BriefKindDecision, "Will change", "q2", 4)
	worse := briefItem(service.BriefKindDecision, "Gets worse", "q5", 1)
	worse.Severity = "high"
	second, err := r.submitBrief(t, task, service.BriefSubmission{Items: []service.SubmittedBriefItem{
		reworded,
		moved,
		worse,
		briefItem(service.BriefKindUnverified, "Is new", "q4", 1),
	}})
	if err != nil {
		t.Fatal(err)
	}
	brief, _ := r.worker.Store.GetReviewBrief(ctx, second.BriefID)
	if brief.Revision != 2 || brief.PreviousID != first.BriefID || second.Count != 4 {
		t.Fatalf("second brief %+v, count %d", brief, second.Count)
	}
	got := map[string]store.ReviewBriefItem{}
	items, _ = r.worker.Store.ListReviewBriefItems(ctx, second.BriefID)
	for _, item := range items {
		got[item.Title] = item
	}
	stays := got["Stays, in other words"]
	if stays.Change != service.BriefChangeUnchanged || stays.Outcome != service.BriefAcknowledged || stays.OutcomeNote != "seen" ||
		stays.OutcomeBy != "operator" || stays.OutcomeAt == "" || stays.CarriedRevision != 1 {
		t.Fatalf("unchanged item %+v", stays)
	}
	for _, title := range []string{"Will change", "Gets worse"} {
		if item := got[title]; item.Change != service.BriefChangeChanged || item.Outcome != "" || item.CarriedRevision != 0 ||
			item.PriorOutcome != service.BriefAcknowledged || item.PriorOutcomeNote != "seen" || item.PriorRevision != 1 {
			t.Fatalf("changed item %+v", item)
		}
	}
	if got["Is new"].Change != service.BriefChangeNew || got["Is new"].PriorOutcome != "" || got["Goes away"].Change != service.BriefChangeResolved || len(items) != 5 {
		t.Fatalf("items %+v", got)
	}
	// The brief as the web UI reads it says where each came from.
	read, err := outcomes.Brief(ctx, second.BriefID)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range read.Items {
		switch item.Title {
		case "Stays, in other words":
			if item.CarriedRevision != 1 || item.Outcome != service.BriefAcknowledged {
				t.Fatalf("carried item as read %+v", item)
			}
		case "Will change":
			if item.PriorOutcome != service.BriefAcknowledged || item.PriorOutcomeNote != "seen" || item.PriorRevision != 1 {
				t.Fatalf("reopened item as read %+v", item)
			}
		}
	}
	r.tick()
	view = r.show(t, view.Run.ID)
	if out := outputs(t, view, "again"); out["count"] != float64(4) {
		t.Fatalf("second brief outputs %v", out)
	}
	if view.Run.Status != "succeeded" {
		t.Fatalf("run %q: %s", view.Run.Status, view.Run.Error)
	}
	// The review tour of the card shows the newest brief.
	if view, err := service.LatestReviewBriefForTask(ctx, r.worker.Store, ""); err != nil || view != nil {
		t.Fatalf("a brief for no task: %+v, %v", view, err)
	}
}

// Without evidence of what an item is about, it is not carried: an item
// with no anchors carries its acknowledgement only in the same words, and
// one whose anchor spans more lines than its excerpt holds never does
// (LEG-775 review).
func TestABriefItemWithoutEvidenceOfItsSubjectIsNotCarried(t *testing.T) {
	r := newReviewRun(t, ReviewPassOptions{})
	ctx := context.Background()
	r.worker.Checkout.File("policy.go", 120)
	view := r.approvedForBrief(t)
	task := view.Run.TaskID
	same := briefItem(service.BriefKindDecision, "Keep logs 30 days", "q1", 1)
	same.Anchors = nil
	other := briefItem(service.BriefKindDecision, "Keep tokens 30 days", "q2", 1)
	other.Anchors = nil
	long := briefItem(service.BriefKindIrreversible, "The policy block", "q3", 1)
	long.Anchors = []service.SubmittedBriefAnchor{{PR: 12, Path: "policy.go", StartLine: 1, EndLine: 100}}
	first, err := r.submitBrief(t, task, service.BriefSubmission{Items: []service.SubmittedBriefItem{same, other, long}})
	if err != nil {
		t.Fatal(err)
	}
	r.acknowledge(t, first.BriefID, same.Title, other.Title, long.Title)
	r.tick()
	r.tick()
	if r.briefer(t, task) == nil {
		t.Fatal("the second brief started no briefer")
	}
	changed := other
	changed.Title = "Keep tokens forever"
	second, err := r.submitBrief(t, task, service.BriefSubmission{Items: []service.SubmittedBriefItem{same, changed, long}})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]store.ReviewBriefItem{}
	items, _ := r.worker.Store.ListReviewBriefItems(ctx, second.BriefID)
	for _, item := range items {
		got[item.Title] = item
	}
	if item := got[same.Title]; item.Change != service.BriefChangeUnchanged || item.CarriedRevision != 1 {
		t.Fatalf("anchorless item in the same words %+v", item)
	}
	for _, title := range []string{changed.Title, long.Title} {
		if item := got[title]; item.Change != service.BriefChangeChanged || item.Outcome != "" || item.PriorOutcome != service.BriefAcknowledged {
			t.Fatalf("%s: %+v", title, item)
		}
	}
}

// A submission is checked in full, and every problem is listed so the
// briefer can fix them at once.
func TestABriefSubmissionIsCheckedAgainstTheContract(t *testing.T) {
	r := newReviewRun(t, ReviewPassOptions{})
	view := r.approvedForBrief(t)
	task := view.Run.TaskID
	good := briefItem(service.BriefKindDecision, "Fine", "q1", 1)
	with := func(change func(*service.SubmittedBriefItem)) []service.SubmittedBriefItem {
		item := good
		item.Anchors = append([]service.SubmittedBriefAnchor(nil), good.Anchors...)
		change(&item)
		return []service.SubmittedBriefItem{item}
	}
	eight := make([]service.SubmittedBriefItem, 8)
	for i := range eight {
		eight[i] = briefItem(service.BriefKindDecision, "One of eight", "q"+string(rune('a'+i)), 1)
	}
	for _, tc := range []struct {
		name string
		sub  service.BriefSubmission
		want string
	}{
		{"unknown kind", service.BriefSubmission{Items: with(func(i *service.SubmittedBriefItem) { i.Kind = "summary" })}, `kind "summary" is not one of`},
		{"unknown severity", service.BriefSubmission{Items: with(func(i *service.SubmittedBriefItem) { i.Severity = "critical" })}, `severity "critical" is not high, medium or low`},
		{"eight items", service.BriefSubmission{Items: eight}, "8 items: a brief holds at most 7"},
		{"no why_human", service.BriefSubmission{Items: with(func(i *service.SubmittedBriefItem) { i.WhyHuman = " " })}, "why_human is empty"},
		{"a change is no reason", service.BriefSubmission{Items: with(func(i *service.SubmittedBriefItem) { i.WhyHuman = "I changed the default to 5." })}, "why_human only says what changed"},
		{"no check", service.BriefSubmission{Items: with(func(i *service.SubmittedBriefItem) { i.Check = "" })}, "check is empty"},
		{"past the file's end", service.BriefSubmission{Items: with(func(i *service.SubmittedBriefItem) { i.Anchors[0].StartLine, i.Anchors[0].EndLine = 29, 31 })}, "greet.go has 30 lines at bbb222, not 31"},
		{"a path not at the head", service.BriefSubmission{Items: with(func(i *service.SubmittedBriefItem) { i.Anchors[0].Path = "gone.go" })}, "gone.go is not in #12 at bbb222"},
		{"a pull request outside the loop", service.BriefSubmission{Items: with(func(i *service.SubmittedBriefItem) { i.Anchors[0].PR = 99 })}, "pr 99 is not a pull request of this review"},
		{"an unknown source", service.BriefSubmission{Items: with(func(i *service.SubmittedBriefItem) { i.Source.Type = "vibes" })}, `source type "vibes"`},
		{"empty", service.BriefSubmission{}, "the brief is empty"},
		{"items and nothing", service.BriefSubmission{Nothing: "none", Items: with(func(*service.SubmittedBriefItem) {})}, "not both"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := r.submitBrief(t, task, tc.sub)
			var refused *service.ReviewSubmissionError
			if !errors.As(err, &refused) || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "call submit_brief again") {
				t.Fatalf("submit = %v; want it refused with %q", err, tc.want)
			}
		})
	}
	// The wrong execution is refused.
	if _, err := r.worker.Reviews.SubmitBrief(context.Background(), task, "exec-somebody-else", service.BriefSubmission{Nothing: "x"}); !errors.Is(err, service.ErrNotTheBriefer) {
		t.Fatalf("another execution's brief: %v", err)
	}
	// Nothing was stored, and the briefer still runs.
	if r.briefer(t, task) == nil {
		t.Fatal("a refused brief stopped the briefer")
	}
	if s := stepOf(t, r.show(t, view.Run.ID), "brief"); s.Status != service.WorkflowStepWaiting {
		t.Fatalf("the brief step is %q", s.Status)
	}
}
