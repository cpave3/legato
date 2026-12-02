package store

import (
	"context"
	"errors"
	"testing"
)

func TestPlanKeepsItsKindApprovalAndSource(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	createTestTask(t, s, "t1")
	plan := Plan{ID: "pl-t1-spec", TaskID: "t1", Name: "spec", Title: "Spec", Status: PlanStatusPublished, LatestRevision: 1,
		Kind: PlanKindSpec, Approval: PlanApprovalNone, Source: PlanSourceWorkflow}
	if err := s.InsertPlanRevision(ctx, plan, PlanRevision{ID: "pr-1", PlanID: plan.ID, Revision: 1, Markdown: "# Spec", ManifestJSON: "{}"}, nil); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetPlan(ctx, plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Kind != PlanKindSpec || got.Approval != PlanApprovalNone || got.Source != PlanSourceWorkflow || got.Status != PlanStatusPublished {
		t.Fatalf("plan = %+v", got)
	}

	// A plan stored without them is an agent's plan that waits for approval.
	plain := Plan{ID: "pl-t1", TaskID: "t1", Title: "Plan", Status: "proposed", LatestRevision: 1}
	if err := s.InsertPlanRevision(ctx, plain, PlanRevision{ID: "pr-2", PlanID: plain.ID, Revision: 1, Markdown: "# Plan", ManifestJSON: "{}"}, nil); err != nil {
		t.Fatal(err)
	}
	if got, err = s.GetPlan(ctx, plain.ID); err != nil || got.Kind != PlanKindPlan || got.Approval != PlanApprovalRequired || got.Source != PlanSourceAgent {
		t.Fatalf("plain plan = %+v, %v", got, err)
	}
}

func TestCriticCommentsAreStoredOnceResolvedAndNeverSubmitted(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	createTestTask(t, s, "t1")
	plan := Plan{ID: "pl-t1", TaskID: "t1", Title: "Plan", Status: "proposed", LatestRevision: 1}
	if err := s.InsertPlanRevision(ctx, plan, PlanRevision{ID: "pr-1", PlanID: plan.ID, Revision: 1, Markdown: "# Plan", ManifestJSON: "{}"}, nil); err != nil {
		t.Fatal(err)
	}
	finding := PlanComment{ID: "pc-1", PlanID: plan.ID, RevisionID: "pr-1", Body: "Which store?", Severity: "blocking", Title: "Store unclear",
		Detail: "Which store?", FindingID: "f1", Origin: "rf-1", Round: 1, Resolution: "open"}
	added, err := s.InsertCriticComments(ctx, []PlanComment{finding})
	if err != nil || added != 1 {
		t.Fatalf("added = %d, %v", added, err)
	}
	// The same round read again adds nothing.
	finding.ID = "pc-2"
	if added, err = s.InsertCriticComments(ctx, []PlanComment{finding}); err != nil || added != 0 {
		t.Fatalf("second add = %d, %v", added, err)
	}
	if err := s.InsertPlanComment(ctx, PlanComment{ID: "pc-op", PlanID: plan.ID, RevisionID: "pr-1", Body: "Say more"}); err != nil {
		t.Fatal(err)
	}
	if err := s.ResolveCriticComment(ctx, plan.ID, "rf-1", 1, "f1", "edited", "SQLite"); err != nil {
		t.Fatal(err)
	}
	if err := s.ResolveCriticComment(ctx, plan.ID, "rf-1", 1, "f9", "edited", "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("resolving an unknown finding = %v", err)
	}
	if _, err := s.UpdatePlanCommentBody(ctx, plan.ID, "pc-1", "changed"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("editing a critic's finding = %v, want ErrNotFound", err)
	}
	if err := s.SubmitPlanComments(ctx, "pr-1"); err != nil {
		t.Fatal(err)
	}
	comments, err := s.ListPlanComments(ctx, plan.ID)
	if err != nil || len(comments) != 2 {
		t.Fatalf("comments = %+v, %v", comments, err)
	}
	for _, comment := range comments {
		switch comment.AuthorKind {
		case PlanCommentCritic:
			if comment.SubmittedAt != nil || comment.Resolution != "edited" || comment.ResolutionQuote != "SQLite" || comment.Body != "Which store?" {
				t.Fatalf("critic comment = %+v", comment)
			}
		case PlanCommentOperator:
			if comment.SubmittedAt == nil {
				t.Fatalf("operator comment not submitted: %+v", comment)
			}
		default:
			t.Fatalf("comment author = %q", comment.AuthorKind)
		}
	}
}
