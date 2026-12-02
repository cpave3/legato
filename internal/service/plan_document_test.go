package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"unicode/utf8"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
)

func writePlanFile(t *testing.T, dir, name, text string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestSubmitWithoutPlanJSONTitlesThePlanByItsHeading(t *testing.T) {
	t.Parallel()
	s := newReviewTestStore(t)
	createTask(t, s, "task-1")
	svc := NewPlanService(s, nil, nil)
	bundle := t.TempDir()
	writePlanFile(t, bundle, "plan.md", "```\n# not this\n```\n\n# Add search\n\nBody.\n")
	view, err := svc.Submit(context.Background(), "task-1", "search", bundle)
	if err != nil {
		t.Fatal(err)
	}
	if view.Plan.Title != "Add search" || view.Plan.Kind != store.PlanKindPlan || view.Plan.Status != "proposed" || view.Plan.Approval != store.PlanApprovalRequired {
		t.Fatalf("plan = %+v", view.Plan)
	}

	// A Markdown file is a bundle of its own, and --no-approval publishes it.
	file := writePlanFile(t, t.TempDir(), "spec.md", "# The spec\n\nText.\n")
	view, err = svc.SubmitBundle(context.Background(), "task-1", "spec", file, PlanOriginInput{}, PlanSubmitOptions{Kind: store.PlanKindSpec, NoApproval: true})
	if err != nil {
		t.Fatal(err)
	}
	if view.Plan.Title != "The spec" || view.Plan.Kind != store.PlanKindSpec || view.Plan.Status != store.PlanStatusPublished || view.Plan.SourceBundlePath != "" {
		t.Fatalf("published plan = %+v", view.Plan)
	}

	untitled := writePlanFile(t, t.TempDir(), "notes.md", "No heading here.\n")
	if _, err := svc.SubmitBundle(context.Background(), "task-1", "notes", untitled, PlanOriginInput{}, PlanSubmitOptions{}); err == nil {
		t.Fatal("a plan with no title was stored")
	}
}

func TestPublishedPlansNeverWaitForTheOperator(t *testing.T) {
	t.Parallel()
	s := newReviewTestStore(t)
	createTask(t, s, "task-1")
	svc := NewPlanService(s, nil, nil)
	bus := events.New()
	svc.bus = bus
	changes := bus.Subscribe(events.EventPlanChanged)
	path := writePlanFile(t, t.TempDir(), "spec.md", "# AG-123 spec\n\nThe store is SQLite.\n")
	published, err := svc.Publish(context.Background(), PlanPublishInput{TaskID: "task-1", Name: "AG-123 spec", Kind: store.PlanKindSpec, Approval: store.PlanApprovalNone, Path: path})
	if err != nil {
		t.Fatal(err)
	}
	plan := published.View.Plan
	if !published.Added || plan.Status != store.PlanStatusPublished || plan.Source != store.PlanSourceWorkflow || plan.Title != "AG-123 spec" {
		t.Fatalf("published = %+v", plan)
	}
	if event := <-changes; event.Payload.(events.PlanChangedPayload).Kind != store.PlanStatusPublished {
		t.Fatalf("event = %+v, want kind published (which moves no stage)", event.Payload)
	}
	if queue, err := svc.Queue(context.Background()); err != nil || len(queue) != 0 {
		t.Fatalf("queue = %+v, %v", queue, err)
	}
	if count, err := svc.QueueCount(context.Background()); err != nil || count != 0 {
		t.Fatalf("queue count = %d, %v", count, err)
	}
	for name, act := range map[string]func() error{
		"approve":         func() error { return svc.Approve(context.Background(), plan.ID) },
		"request changes": func() error { return svc.RequestChanges(context.Background(), plan.ID) },
		"reject":          func() error { return svc.Reject(context.Background(), plan.ID) },
	} {
		if err := act(); err == nil {
			t.Errorf("%s a published plan succeeded", name)
		}
	}
	if items, err := svc.TaskPlans(context.Background(), "task-1"); err != nil || len(items) != 1 || items[0].Kind != store.PlanKindSpec {
		t.Fatalf("task plans = %+v, %v", items, err)
	}

	// The same text again adds no revision; a change adds one.
	again, err := svc.Publish(context.Background(), PlanPublishInput{TaskID: "task-1", Name: "AG-123 spec", Path: path})
	if err != nil || again.Added || again.View.Plan.LatestRevision != 1 {
		t.Fatalf("again = %+v, %v", again, err)
	}
	writePlanFile(t, filepath.Dir(path), "spec.md", "# AG-123 spec\n\nThe store is SQLite, in WAL mode.\n")
	next, err := svc.Publish(context.Background(), PlanPublishInput{TaskID: "task-1", Name: "AG-123 spec", Path: path})
	if err != nil || !next.Added || next.View.Plan.LatestRevision != 2 || next.View.Plan.Status != store.PlanStatusPublished {
		t.Fatalf("next = %+v, %v", next, err)
	}
	first, err := svc.PlanAt(context.Background(), plan.ID, 1)
	if err != nil || first.Revision.Revision != 1 || first.Revision.Markdown != "# AG-123 spec\n\nThe store is SQLite.\n" {
		t.Fatalf("revision 1 = %+v, %v", first, err)
	}
}

func TestCriticFindingsAnchorToTheirQuoteOrStayGeneral(t *testing.T) {
	t.Parallel()
	s := newReviewTestStore(t)
	createTask(t, s, "task-1")
	svc := NewPlanService(s, nil, nil)
	markdown := "# Spec\n\nThe store is SQLite. Café owners use it.\n"
	path := writePlanFile(t, t.TempDir(), "spec.md", markdown)
	published, err := svc.Publish(context.Background(), PlanPublishInput{TaskID: "task-1", Name: "spec", Approval: store.PlanApprovalNone, Path: path})
	if err != nil {
		t.Fatal(err)
	}
	planID := published.View.Plan.ID
	findings := []PlanCriticFinding{
		{ID: "f1", Severity: "blocking", Title: "Which SQLite?", Detail: "Name the driver.", Quote: "The store is SQLite."},
		{ID: "f2", Severity: "minor", Title: "Owners of what?", Quote: "words the spec never says"},
	}
	added, err := svc.AddCriticFindings(context.Background(), planID, 1, "rf-1", 1, findings)
	if err != nil || added != 2 {
		t.Fatalf("added = %d, %v", added, err)
	}
	if added, err = svc.AddCriticFindings(context.Background(), planID, 1, "rf-1", 1, findings); err != nil || added != 0 {
		t.Fatalf("the same round again added %d, %v", added, err)
	}
	if err := svc.ResolveCriticFinding(context.Background(), planID, "rf-1", 1, "f1", "edited", "modernc.org/sqlite"); err != nil {
		t.Fatal(err)
	}
	view, err := svc.Plan(context.Background(), planID)
	if err != nil {
		t.Fatal(err)
	}
	byFinding := map[string]store.PlanComment{}
	for _, comment := range view.Comments {
		byFinding[comment.FindingID] = comment
	}
	anchored := byFinding["f1"]
	if anchored.SelectionStart == nil || markdown[*anchored.SelectionStart:*anchored.SelectionEnd] != "The store is SQLite." ||
		anchored.Body != "Name the driver." || anchored.AuthorKind != store.PlanCommentCritic || anchored.Resolution != "edited" || anchored.ResolutionQuote != "modernc.org/sqlite" {
		t.Fatalf("anchored finding = %+v", anchored)
	}
	general := byFinding["f2"]
	if general.SelectionStart != nil || general.SelectedText != "" || general.Body != "Owners of what?" || general.Resolution != PlanFindingOpen {
		t.Fatalf("general finding = %+v", general)
	}
	if _, err := svc.UpdateComment(context.Background(), planID, anchored.ID, "edited by hand"); !errors.Is(err, ErrPlanCommentReadOnly) {
		t.Fatalf("editing a finding = %v", err)
	}
}

func TestAnchorQuoteKeepsWholeCharactersAround(t *testing.T) {
	t.Parallel()
	markdown := "ééééééééééééééééééééééé quote ééééééééééééééééééééééé"
	var comment store.PlanComment
	anchorQuote(&comment, markdown, "quote")
	if comment.SelectionStart == nil || markdown[*comment.SelectionStart:*comment.SelectionEnd] != "quote" {
		t.Fatalf("comment = %+v", comment)
	}
	for _, part := range []string{comment.Prefix, comment.Suffix} {
		if part == "" || !utf8.ValidString(part) {
			t.Fatalf("context %q is not whole characters", part)
		}
	}
}

// An author answering a workflow's request for changes resubmits with
// legato plan submit: the plan stays the workflow's, so its verdicts still
// reach the step that published it, not Legato's plan messages.
func TestResubmittingAWorkflowsPlanKeepsItTheWorkflows(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := newReviewTestStore(t)
	createTask(t, s, "task-1")
	svc := NewPlanService(s, nil, nil)
	path := writePlanFile(t, t.TempDir(), "spec.md", "# Spec\n\nOne.\n")
	published, err := svc.Publish(ctx, PlanPublishInput{TaskID: "task-1", Name: "spec", Approval: store.PlanApprovalRequired, Path: path})
	if err != nil {
		t.Fatal(err)
	}
	planID := published.View.Plan.ID
	if err := svc.RequestChanges(ctx, planID); err != nil {
		t.Fatal(err)
	}
	writePlanFile(t, filepath.Dir(path), "spec.md", "# Spec\n\nTwo.\n")
	view, err := svc.SubmitBundle(ctx, "task-1", "spec", path, PlanOriginInput{}, PlanSubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if view.Plan.Source != store.PlanSourceWorkflow || view.Plan.LatestRevision != 2 {
		t.Fatalf("plan = %+v", view.Plan)
	}
	if err := svc.Approve(ctx, planID); err != nil {
		t.Fatal(err)
	}
	if items, _ := svc.Inbox(ctx, "task-1", false); len(items) != 0 {
		t.Fatalf("plan messages = %+v", items)
	}
}

// A bundle with plan.md alone can be cleaned up once complete.
func TestABundleWithoutPlanJSONIsCleanedUp(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := newReviewTestStore(t)
	createTask(t, s, "task-1")
	svc := NewPlanService(s, nil, nil)
	bundle := t.TempDir()
	writePlanFile(t, bundle, "plan.md", "# Plan\n\nDo it.\n")
	view, err := svc.Submit(ctx, "task-1", "p", bundle)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Approve(ctx, view.Plan.ID, true); err != nil {
		t.Fatal(err)
	}
	result, err := svc.Complete(ctx, view.Plan.ID)
	if err != nil || !result.CleanedUp {
		t.Fatalf("complete = %+v, %v", result, err)
	}
	if _, err := os.Stat(bundle); !os.IsNotExist(err) {
		t.Fatalf("bundle still there: %v", err)
	}
}
