package store

import (
	"context"
	"reflect"
	"testing"
)

func TestWorkflowFavoritesKeepEachKindsListInOrder(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()

	got, err := s.ListWorkflowFavorites(ctx)
	if err != nil || len(got) != 0 {
		t.Fatalf("empty store: %v %v", got, err)
	}
	if err := s.SetWorkflowFavorites(ctx, "github.pr", []string{"review-loop", "discuss-pr"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetWorkflowFavorites(ctx, "jira.issue", []string{"estimate-ticket"}); err != nil {
		t.Fatal(err)
	}
	// Setting a kind's list replaces it, in the new order.
	if err := s.SetWorkflowFavorites(ctx, "github.pr", []string{"discuss-pr", "review-pr"}); err != nil {
		t.Fatal(err)
	}
	got, err = s.ListWorkflowFavorites(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{"github.pr": {"discuss-pr", "review-pr"}, "jira.issue": {"estimate-ticket"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("favorites = %v, want %v", got, want)
	}
	// An empty list forgets the kind.
	if err := s.SetWorkflowFavorites(ctx, "jira.issue", nil); err != nil {
		t.Fatal(err)
	}
	got, _ = s.ListWorkflowFavorites(ctx)
	if _, ok := got["jira.issue"]; ok {
		t.Fatalf("favorites = %v, want jira.issue gone", got)
	}
}
