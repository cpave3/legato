package handofftest

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// briefInputs are review-loop's inputs for #12 with a brief.
func briefLoopInputs(extra map[string]string) map[string]string {
	inputs := map[string]string{"repo": "acme/widget", "pr_number": "12"}
	for k, v := range extra {
		inputs[k] = v
	}
	return inputs
}

// toBrief runs review-loop with inputs to its brief: pass 1 clean and
// confirmed, the briefer started.
func (r reviewRun) toBrief(t *testing.T, inputs map[string]string) *store.WorkflowRunView {
	t.Helper()
	view := r.startLoop(t, inputs)
	r.tick()
	r.submit(t, view.Run.TaskID, service.ReviewSubmission{Summary: "Looks right."})
	for i := 0; i < 4 && r.briefer(t, view.Run.TaskID) == nil; i++ {
		r.tick()
	}
	if r.briefer(t, view.Run.TaskID) == nil {
		t.Fatalf("no briefer started: %+v", r.show(t, view.Run.ID).Steps)
	}
	return view
}

// settle ticks the engine a few times, as the holder's timer would.
func (r reviewRun) settle() {
	for i := 0; i < 4; i++ {
		r.tick()
	}
}

func (r reviewRun) acknowledge(t *testing.T, briefID string, titles ...string) {
	t.Helper()
	ctx := context.Background()
	items, _ := r.worker.Store.ListReviewBriefItems(ctx, briefID)
	outcomes := service.NewBriefOutcomes(r.worker.Store)
	for _, item := range items {
		for _, title := range titles {
			if item.Title == title {
				if _, err := outcomes.SetBriefItemOutcome(ctx, briefID, item.ID, service.BriefAcknowledged, ""); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
}

// gateOf is the review loop's human gate step of the run's newest pass.
func gateOf(view *store.WorkflowRunView) (store.WorkflowStep, bool) {
	var gate store.WorkflowStep
	found := false
	for _, s := range view.Steps {
		if s.StepID == "gate" && s.ParentPath != "" && strings.HasPrefix(s.Path, "review") {
			gate, found = s, true
		}
	}
	return gate, found
}

func TestTheOpenStepResolvesBriefAndHumanGate(t *testing.T) {
	for _, tc := range []struct {
		name          string
		setting       bool
		inputs        map[string]string
		brief         bool
		gate, refusal string
	}{
		{name: "the setting off", inputs: nil, brief: false, gate: "none"},
		{name: "the setting on", setting: true, inputs: nil, brief: true, gate: "ready"},
		{name: "brief on, the setting off", inputs: map[string]string{"brief": "true"}, brief: true, gate: "ready"},
		{name: "brief off, the setting on", setting: true, inputs: map[string]string{"brief": "false"}, brief: false, gate: "none"},
		{name: "gate merge", inputs: map[string]string{"brief": "true", "human_gate": "merge"}, brief: true, gate: "merge"},
		{name: "gate ready without a brief", inputs: map[string]string{"human_gate": "ready"}, refusal: service.ReviewRefusalBriefOff},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newReviewRun(t, ReviewPassOptions{})
			r.runs.Steps.SetBriefDefault(func() bool { return tc.setting })
			view, err := r.runs.StartReviewLoop(context.Background(), briefLoopInputs(tc.inputs))
			if err != nil {
				t.Fatal(err)
			}
			if tc.refusal != "" {
				child := r.show(t, view.Run.ID)
				if open := stepOf(t, child, "open"); open.ErrorCode != tc.refusal {
					t.Fatalf("open %q (%s): %s", open.Status, open.ErrorCode, open.Error)
				}
				return
			}
			out := outputs(t, view, "open")
			if out["brief"] != tc.brief || out["human_gate"] != tc.gate {
				t.Fatalf("open outputs %v", out)
			}
			if rec := r.loopRecord(t, view); rec.Brief != tc.brief || rec.HumanGate != tc.gate {
				t.Fatalf("loop brief %v, gate %q", rec.Brief, rec.HumanGate)
			}
		})
	}
}

func TestTheHumanGateHoldsTheLoopUntilEveryNewItemIsAcknowledgedOrFlagged(t *testing.T) {
	r := newReviewRun(t, ReviewPassOptions{})
	r.worker.ReviewGitHub.Draft(12, true)
	view := r.toBrief(t, briefLoopInputs(map[string]string{"brief": "true", "ready": "true"}))
	task := view.Run.TaskID
	result, err := r.submitBrief(t, task, service.BriefSubmission{Items: []service.SubmittedBriefItem{
		briefItem(service.BriefKindDecision, "First", "q1", 1),
		briefItem(service.BriefKindIrreversible, "Second", "q2", 1),
	}})
	if err != nil {
		t.Fatal(err)
	}
	r.settle()
	view = r.show(t, view.Run.ID)
	gate, ok := gateOf(view)
	if !ok || gate.Status != service.WorkflowStepWaiting || view.Run.Status == "succeeded" {
		t.Fatalf("the gate %+v (found %v); run %q", gate, ok, view.Run.Status)
	}
	if len(r.worker.ReviewGitHub.Readied()) != 0 {
		t.Fatal("the stack was marked ready before the brief was worked through")
	}
	// The attention item says what the brief asks.
	var need string
	for _, a := range view.Attempts {
		if a.Path == gate.Path && a.Status == service.WorkflowStepWaiting {
			need = a.AttentionReason
			if a.AttentionSignal != service.AttentionSignalWorkflowReviewBrief {
				t.Fatalf("the gate's signal %q", a.AttentionSignal)
			}
		}
	}
	if !strings.HasPrefix(need, "PR #12: 2 things need you") {
		t.Fatalf("the gate's reason %q", need)
	}

	// The producer raises it with the brief to open, and Attention takes it
	// (LEG-733: an item with no action was refused, and nothing cleared).
	attention := service.NewAttentionService(r.worker.Store, nil)
	if err := attention.RegisterProducer(service.NewWorkflowAttentionAdapter(r.runs.Workflows)); err != nil {
		t.Fatal(err)
	}
	if err := attention.ReconcileAll(context.Background()); err != nil {
		t.Fatal(err)
	}
	raised, err := attention.List(context.Background(), service.AttentionFilter{})
	if err != nil {
		t.Fatal(err)
	}
	opens := ""
	for _, item := range raised {
		if primary, ok := service.PrimaryAction(item.Actions); ok && item.SignalKind == service.AttentionSignalWorkflowReviewBrief {
			opens = primary.ID + " " + primary.Href
		}
	}
	if !strings.HasPrefix(opens, "open_brief /review/") {
		t.Fatalf("the brief's item opens %q; items %+v", opens, raised)
	}

	// Asking holds it; acknowledging one of two holds it still.
	items, _ := r.worker.Store.ListReviewBriefItems(context.Background(), result.BriefID)
	if err := r.worker.Store.SetReviewBriefItemOutcome(context.Background(), result.BriefID, items[1].ID, service.BriefAsked, "why?", "operator", "2026-11-29T00:00:00Z"); err != nil {
		t.Fatal(err)
	}
	r.acknowledge(t, result.BriefID, "First")
	r.settle()
	if gate, _ := gateOf(r.show(t, view.Run.ID)); gate.Status != service.WorkflowStepWaiting {
		t.Fatalf("the gate is %q with an item asked about", gate.Status)
	}
	r.acknowledge(t, result.BriefID, "Second")
	r.settle()
	view = r.show(t, view.Run.ID)
	if view.Run.Status != "succeeded" {
		t.Fatalf("run %q: %s", view.Run.Status, view.Run.Error)
	}
	out := runOutputs(t, view)
	if out["outcome"] != "approved" || out["brief_id"] != result.BriefID || out["ready"] != true {
		t.Fatalf("outputs %v", out)
	}
	if got := r.worker.ReviewGitHub.Readied(); len(got) != 1 {
		t.Fatalf("readied %v", got)
	}
}

func TestABriefWithNothingNeededSkipsTheGate(t *testing.T) {
	r := newReviewRun(t, ReviewPassOptions{})
	view := r.toBrief(t, briefLoopInputs(map[string]string{"brief": "true"}))
	if _, err := r.submitBrief(t, view.Run.TaskID, service.BriefSubmission{Nothing: "A rename."}); err != nil {
		t.Fatal(err)
	}
	r.settle()
	view = r.show(t, view.Run.ID)
	if gate, ok := gateOf(view); view.Run.Status != "succeeded" || (ok && gate.Status != "skipped") {
		t.Fatalf("run %q, gate %+v", view.Run.Status, gate)
	}
}

// Completing a brief with items still open changes nothing until the
// operator confirms; confirmed, its items are acknowledged and the gate
// releases (LEG-726).
func TestCompletingABriefReleasesItsGateOnceConfirmed(t *testing.T) {
	r := newReviewRun(t, ReviewPassOptions{})
	r.worker.ReviewGitHub.Draft(12, true)
	view := r.toBrief(t, briefLoopInputs(map[string]string{"brief": "true", "ready": "true"}))
	result, err := r.submitBrief(t, view.Run.TaskID, service.BriefSubmission{Items: []service.SubmittedBriefItem{briefItem(service.BriefKindDecision, "One", "q1", 1)}})
	if err != nil {
		t.Fatal(err)
	}
	r.settle()
	ctx := context.Background()
	reviews := service.NewReviewService(r.worker.Store, nil, nil)
	loopID := r.loopRecord(t, view).ID
	var open *service.BriefItemsOpenError
	if err := reviews.CompleteBrief(ctx, loopID, ""); !errors.As(err, &open) {
		t.Fatalf("complete unconfirmed: %v", err)
	}
	r.settle()
	if gate, _ := gateOf(r.show(t, view.Run.ID)); gate.Status != service.WorkflowStepWaiting || len(r.worker.ReviewGitHub.Readied()) != 0 {
		t.Fatalf("unconfirmed, the gate is %q", gate.Status)
	}
	if err := reviews.CompleteBrief(ctx, loopID, result.BriefID); err != nil {
		t.Fatal(err)
	}
	r.settle()
	if view = r.show(t, view.Run.ID); view.Run.Status != "succeeded" || len(r.worker.ReviewGitHub.Readied()) != 1 {
		t.Fatalf("confirmed, the run is %q (%s)", view.Run.Status, view.Run.Error)
	}
}

// ciItem is the item of cpave3/legato#502 that told the operator to wait
// for CI (LEG-726).
func ciItem() service.SubmittedBriefItem {
	item := briefItem(service.BriefKindUnverified, "Confirm Go and web CI finish successfully before merging", "go", 1)
	item.WhyHuman = "The checks were still pending when the review approved."
	item.Source = service.BriefSource{Type: "check", Ref: "go"}
	return item
}

// A brief with only items about CI counts as nothing needed: the gate does
// not wait, and the stack is marked ready.
func TestABriefWithOnlyPipelineItemsSkipsTheGate(t *testing.T) {
	r := newReviewRun(t, ReviewPassOptions{})
	r.worker.ReviewGitHub.Draft(12, true)
	view := r.toBrief(t, briefLoopInputs(map[string]string{"brief": "true", "ready": "true"}))
	result, err := r.submitBrief(t, view.Run.TaskID, service.BriefSubmission{Items: []service.SubmittedBriefItem{ciItem()}})
	if err != nil || result.Count != 0 || !strings.Contains(result.Message, "dropped 1 item") {
		t.Fatalf("submit: %+v, %v", result, err)
	}
	brief, err := r.worker.Store.GetReviewBrief(context.Background(), result.BriefID)
	if err != nil || !brief.NothingNeeded {
		t.Fatalf("brief %+v, %v", brief, err)
	}
	r.settle()
	view = r.show(t, view.Run.ID)
	if gate, ok := gateOf(view); view.Run.Status != "succeeded" || (ok && gate.Status != "skipped") {
		t.Fatalf("run %q, gate %+v", view.Run.Status, gate)
	}
	if got := r.worker.ReviewGitHub.Readied(); len(got) != 1 {
		t.Fatalf("readied %v", got)
	}
}

func TestAGateOfNoneOrMergeNeverWaits(t *testing.T) {
	for _, gateMode := range []string{"none", "merge"} {
		t.Run(gateMode, func(t *testing.T) {
			r := newReviewRun(t, ReviewPassOptions{})
			view := r.toBrief(t, briefLoopInputs(map[string]string{"brief": "true", "human_gate": gateMode}))
			if _, err := r.submitBrief(t, view.Run.TaskID, service.BriefSubmission{Items: []service.SubmittedBriefItem{briefItem(service.BriefKindDecision, "One", "q1", 1)}}); err != nil {
				t.Fatal(err)
			}
			r.settle()
			view = r.show(t, view.Run.ID)
			if gate, ok := gateOf(view); view.Run.Status != "succeeded" || (ok && gate.Status != "skipped") {
				t.Fatalf("run %q, gate %+v", view.Run.Status, gate)
			}
		})
	}
}

// readyAfterBriefFile writes a brief gated at ready, then marks the stack
// ready without waiting for the gate.
const readyAfterBriefFile = `schema_version: 2
name: ready-after-brief
title: Ready after the brief
steps:
  - id: open
    title: Open
    type: github.pr.review.open
    with: {repo: acme/widget, pr_number: 12, brief: "true", human_gate: ready}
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
  - id: ready
    title: Ready
    type: github.pr.ready
    with: {loop: "${{ steps.open.outputs.loop_id }}"}
`

func TestReadyIsRefusedWhileTheBriefIsNotWorkedThrough(t *testing.T) {
	r := newReviewRun(t, ReviewPassOptions{})
	r.worker.ReviewGitHub.Draft(12, true)
	view := r.startFile(t, readyAfterBriefFile, nil)
	r.tick()
	r.submit(t, view.Run.TaskID, service.ReviewSubmission{Summary: "Looks right."})
	for i := 0; i < 4 && r.briefer(t, view.Run.TaskID) == nil; i++ {
		r.tick()
	}
	if _, err := r.submitBrief(t, view.Run.TaskID, service.BriefSubmission{Items: []service.SubmittedBriefItem{briefItem(service.BriefKindDecision, "One", "q1", 1)}}); err != nil {
		t.Fatal(err)
	}
	r.settle()
	view = r.show(t, view.Run.ID)
	if ready := stepOf(t, view, "ready"); ready.ErrorCode != service.ReviewRefusalBriefNotWorked || len(r.worker.ReviewGitHub.Readied()) != 0 {
		t.Fatalf("ready %q (%s): %s; readied %v", ready.Status, ready.ErrorCode, ready.Error, r.worker.ReviewGitHub.Readied())
	}
}

// After a re-entry, the steward's brief is compared with the one before:
// an unchanged acknowledged item no longer holds the gate, a new one does.
func TestAReentrysBriefHoldsTheGateOnlyOnWhatIsNew(t *testing.T) {
	r := newReviewRun(t, ReviewPassOptions{})
	ctx := context.Background()
	view := r.toBrief(t, briefLoopInputs(map[string]string{"brief": "true"}))
	task := view.Run.TaskID
	first, err := r.submitBrief(t, task, service.BriefSubmission{Items: []service.SubmittedBriefItem{briefItem(service.BriefKindDecision, "Stays", "q1", 1)}})
	if err != nil {
		t.Fatal(err)
	}
	r.acknowledge(t, first.BriefID, "Stays")
	// The re-entry's brief, as the steward's brief step stores it (its
	// marking by key is TestASecondBriefMarksItemsByKeyAndCarriesAcknowledgementsOver):
	// one item unchanged with its acknowledgement, one new.
	loopID := r.loopIDOfBrief(t, first.BriefID)
	second, err := r.worker.Store.InsertReviewBrief(ctx, store.ReviewBrief{LoopID: loopID, RunID: "wr-x", AttemptID: "a-x", HostTask: task, State: store.ReviewBriefBriefing, PreviousID: first.BriefID})
	if err != nil {
		t.Fatal(err)
	}
	prev, _ := r.worker.Store.ListReviewBriefItems(ctx, first.BriefID)
	items := []store.ReviewBriefItem{prev[0], {Key: "new-key", Kind: service.BriefKindDecision, Severity: "low", Title: "New", Change: service.BriefChangeNew}}
	items[0].ID, items[0].Change = "", service.BriefChangeUnchanged
	if err := r.worker.Store.ReplaceReviewBriefItems(ctx, second.ID, items, false, ""); err != nil {
		t.Fatal(err)
	}
	rec2, _ := r.worker.Store.GetReviewLoop(ctx, loopID)
	stillHeld, err := r.runs.Caller.BriefPending(ctx, rec2)
	if err != nil || stillHeld != 1 {
		t.Fatalf("pending %d, %v; want only the new item", stillHeld, err)
	}
	r.acknowledge(t, second.ID, "New")
	if stillHeld, _ := r.runs.Caller.BriefPending(ctx, rec2); stillHeld != 0 {
		t.Fatalf("pending %d after the new item was acknowledged", stillHeld)
	}
}

// briefTwiceFile writes a brief and waits for the operator to work through
// it, twice, as a re-entry does.
const briefTwiceFile = `schema_version: 2
name: brief-twice
title: Brief twice
steps:
  - id: open
    title: Open
    type: github.pr.review.open
    with: {repo: acme/widget, pr_number: 12, brief: "true", human_gate: ready}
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
  - id: gate
    title: Work through the brief
    type: github.pr.review.wait
    with: {loop: "${{ steps.open.outputs.loop_id }}", mode: brief}
  - id: again
    title: Brief again
    type: github.pr.review.brief
    with: {loop: "${{ steps.open.outputs.loop_id }}"}
  - id: gate_again
    title: Work through what changed
    type: github.pr.review.wait
    with: {loop: "${{ steps.open.outputs.loop_id }}", mode: brief}
`

// A re-entry's brief whose items the operator all acknowledged before, and
// whose subjects have not moved, holds nothing: the briefer's new words
// for them do not reopen them, and the gate completes at once (LEG-775).
func TestAReentrysBriefOfOnlyCarriedItemsDoesNotHoldTheGate(t *testing.T) {
	r := newReviewRun(t, ReviewPassOptions{})
	view := r.startFile(t, briefTwiceFile, nil)
	task := view.Run.TaskID
	r.tick()
	r.submit(t, task, service.ReviewSubmission{Summary: "Looks right."})
	for i := 0; i < 4 && r.briefer(t, task) == nil; i++ {
		r.tick()
	}
	first, err := r.submitBrief(t, task, service.BriefSubmission{Items: []service.SubmittedBriefItem{
		briefItem(service.BriefKindDecision, "One", "q1", 1), briefItem(service.BriefKindUnverified, "Two", "q2", 4)}})
	if err != nil {
		t.Fatal(err)
	}
	r.settle()
	if s := stepOf(t, r.show(t, view.Run.ID), "gate"); s.Status != service.WorkflowStepWaiting {
		t.Fatalf("the first gate is %q", s.Status)
	}
	r.acknowledge(t, first.BriefID, "One", "Two")
	for i := 0; i < 6 && r.briefer(t, task) == nil; i++ {
		r.tick()
	}
	one, two := briefItem(service.BriefKindDecision, "One, put another way", "q1", 1), briefItem(service.BriefKindUnverified, "Two", "q2", 4)
	one.WhyHuman, two.Check = "The operator owns this choice.", "Run it once by hand."
	second, err := r.submitBrief(t, task, service.BriefSubmission{Items: []service.SubmittedBriefItem{one, two}})
	if err != nil {
		t.Fatal(err)
	}
	r.settle()
	view = r.show(t, view.Run.ID)
	if s := stepOf(t, view, "gate_again"); s.Status != "succeeded" || view.Run.Status != "succeeded" {
		t.Fatalf("gate_again %q (%s), run %q: %s", s.Status, s.Error, view.Run.Status, view.Run.Error)
	}
	rec, _ := r.worker.Store.GetReviewLoop(context.Background(), r.loopIDOfBrief(t, second.BriefID))
	if pending, err := r.runs.Caller.BriefPending(context.Background(), rec); err != nil || pending != 0 {
		t.Fatalf("pending %d, %v", pending, err)
	}
}

func (r reviewRun) loopIDOfBrief(t *testing.T, briefID string) string {
	t.Helper()
	brief, err := r.worker.Store.GetReviewBrief(context.Background(), briefID)
	if err != nil {
		t.Fatal(err)
	}
	return brief.LoopID
}

// A pull request closed while the gate waits ends the loop, and the gate
// with it: the run ends closed instead of waiting on acknowledgements.
func TestTheHumanGateEndsWhenItsLoopCloses(t *testing.T) {
	r := newReviewRun(t, ReviewPassOptions{})
	view := r.toBrief(t, briefLoopInputs(map[string]string{"brief": "true"}))
	if _, err := r.submitBrief(t, view.Run.TaskID, service.BriefSubmission{Items: []service.SubmittedBriefItem{briefItem(service.BriefKindDecision, "One", "q1", 1)}}); err != nil {
		t.Fatal(err)
	}
	r.settle()
	if gate, _ := gateOf(r.show(t, view.Run.ID)); gate.Status != service.WorkflowStepWaiting {
		t.Fatalf("the gate is %q", gate.Status)
	}
	r.worker.ReviewGitHub.ClosePR(12)
	r.settle()
	view = r.show(t, view.Run.ID)
	gate, _ := gateOf(view)
	if view.Run.Status != "succeeded" || gate.Status != "succeeded" || runOutputs(t, view)["outcome"] != "closed" {
		t.Fatalf("run %q (%v), gate %q", view.Run.Status, runOutputs(t, view), gate.Status)
	}
}
