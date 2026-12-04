package service

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/engine/workflow"
	"github.com/cpave3/legato/internal/storetest"
)

type fixedProviders []TicketProviderInfo

func (f fixedProviders) TicketProviders(context.Context) []TicketProviderInfo { return f }

func pageRun(t *testing.T, db *store.Store, id, workflowName, inputs, created string) {
	t.Helper()
	run := store.WorkflowRun{ID: id, WorkflowName: workflowName, WorkflowTitle: workflowName, DefinitionSource: "test", DefinitionDigest: id,
		DefinitionJSON: `{"name":"x"}`, InputsJSON: inputs, Status: "running", CurrentStepID: "review", CreatedAt: created}
	steps := []store.WorkflowStep{{RunID: id, Path: "review", StepID: "review", Title: "Review", Status: "running"}}
	if err := db.CreateWorkflowRun(context.Background(), run, steps); err != nil {
		t.Fatal(err)
	}
}

var pageDefinitions = []*workflow.Definition{
	fitDefinition("review-pr", map[string]workflow.Input{"repo": {Type: "string", Required: true}, "pr_number": {Type: "integer", Required: true}}, nil),
	fitDefinition("estimate", map[string]workflow.Input{"ticket": {Type: "string", Required: true}}, nil),
	fitDefinition("learn", map[string]workflow.Input{"task": {Type: "task", Required: true}}, nil),
	fitDefinition("handoff", map[string]workflow.Input{"task": {Type: "task", Required: true}}, &workflow.Page{Off: true}),
}

func TestAPullRequestsPageListsItsCardRunsAndWorkflows(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := storetest.New(t)
	if err := db.CreateTask(ctx, store.Task{ID: "LEG-792", Title: "A Designs page", Status: "Review"}); err != nil {
		t.Fatal(err)
	}
	meta := `{"repo":"cpave3/legato","pr_number":567}`
	if err := db.UpdatePRMeta(ctx, "LEG-792", &meta); err != nil {
		t.Fatal(err)
	}
	pageRun(t, db, "wr-1", "review-pr", `{"repo":"cpave3/legato","pr_number":567}`, "2026-12-01T10:00:00Z")
	pageRun(t, db, "wr-2", "discuss-pr", `{"repo":"cpave3/legato","pr_number":"567"}`, "2026-12-02T10:00:00Z")
	pageRun(t, db, "wr-other", "review-pr", `{"repo":"cpave3/legato","pr_number":568}`, "2026-12-03T10:00:00Z")
	pages := NewPageService(db, fixedProviders(testProviders))
	if err := pages.SetPageFavorites(ctx, "github.pr", []string{"learn"}); err != nil {
		t.Fatal(err)
	}

	view, err := pages.Page(ctx, PageQuery{
		URL:         "https://github.com/cpave3/legato/pull/567",
		Definitions: pageDefinitions,
		Presets:     []workflow.RepositoryPreset{{Name: "Legato", Repo: "cpave3/legato", PrimaryDir: "/src/legato"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if view.Kind.ID != "github.pr" || view.Task == nil || view.Task.ID != "LEG-792" || view.Task.Column != "Review" {
		t.Fatalf("kind %s task %+v", view.Kind.ID, view.Task)
	}
	var names []string
	for _, value := range view.Values {
		names = append(names, value.Name+"="+value.Value)
	}
	if want := []string{"repo=cpave3/legato", "pr_number=567", "task=LEG-792", "repository=Legato"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("values = %v, want %v", names, want)
	}
	var runs []string
	for _, run := range view.Runs {
		runs = append(runs, run.ID)
		if run.DefinitionJSON != "" || len(run.Steps) != 1 {
			t.Fatalf("run %s: definition %q steps %v", run.ID, run.DefinitionJSON, run.Steps)
		}
	}
	if want := []string{"wr-2", "wr-1"}; !reflect.DeepEqual(runs, want) {
		t.Fatalf("runs = %v, want %v", runs, want)
	}
	fits := map[string]string{}
	for _, offered := range view.Workflows {
		fits[offered.Name] = offered.Fit
		if offered.Favorite != (offered.Name == "learn") {
			t.Fatalf("%s favourite = %v", offered.Name, offered.Favorite)
		}
	}
	if want := map[string]string{"review-pr": PageFitReady, "learn": PageFitReady, "estimate": PageFitOther}; !reflect.DeepEqual(fits, want) {
		t.Fatalf("fits = %v, want %v (handoff is off pages)", fits, want)
	}
	if !reflect.DeepEqual(view.Favorites, []string{"learn"}) {
		t.Fatalf("favourites = %v", view.Favorites)
	}
}

func TestATicketNotOnTheBoardIsImportedByTheRunThatTakesIt(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := storetest.New(t)
	pages := NewPageService(db, fixedProviders(testProviders))
	view, err := pages.Page(ctx, PageQuery{URL: "https://acme.atlassian.net/browse/AG-9804", Definitions: pageDefinitions})
	if err != nil {
		t.Fatal(err)
	}
	if view.Task != nil || view.Ticket == nil || view.Ticket.Key != "AG-9804" {
		t.Fatalf("task %+v ticket %+v", view.Task, view.Ticket)
	}
	last := view.Values[len(view.Values)-1]
	if last.Name != "task" || !last.Pending {
		t.Fatalf("values = %+v", view.Values)
	}

	// Once imported, the card fills task.
	jira := "jira"
	if err := db.CreateTask(ctx, store.Task{ID: "AG-9804", Title: "Checkout fails", Status: "Backlog", Provider: &jira, RemoteID: &view.Ticket.Key}); err != nil {
		t.Fatal(err)
	}
	view, err = pages.Page(ctx, PageQuery{URL: "https://acme.atlassian.net/browse/AG-9804", Definitions: pageDefinitions})
	if err != nil {
		t.Fatal(err)
	}
	if view.Task == nil || view.Task.ID != "AG-9804" || view.Values[len(view.Values)-1].Pending {
		t.Fatalf("task %+v values %+v", view.Task, view.Values)
	}
}

func TestATicketsPageFindsTheRunsStartedWithItsKey(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := storetest.New(t)
	pageRun(t, db, "wr-1", "estimate", `{"ticket":"AG-9804"}`, "")
	pageRun(t, db, "wr-2", "estimate", `{"ticket":"AG-1"}`, "")
	view, err := NewPageService(db, fixedProviders(testProviders)).Page(ctx, PageQuery{URL: "https://acme.atlassian.net/browse/AG-9804", Definitions: pageDefinitions})
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Runs) != 1 || view.Runs[0].ID != "wr-1" {
		t.Fatalf("runs = %+v", view.Runs)
	}
}

func TestATicketKeyAnotherProviderHoldsIsNotThisTicketsCard(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := storetest.New(t)
	burnlite := "burnlite"
	if err := db.CreateTask(ctx, store.Task{ID: "AG-1", Title: "Other", Status: "Backlog", Provider: &burnlite}); err != nil {
		t.Fatal(err)
	}
	view, err := NewPageService(db, fixedProviders(testProviders)).Page(ctx, PageQuery{URL: "https://acme.atlassian.net/browse/AG-1"})
	if err != nil {
		t.Fatal(err)
	}
	if view.Task != nil {
		t.Fatalf("task = %+v", view.Task)
	}
}

func TestPageFavoritesAreChecked(t *testing.T) {
	t.Parallel()
	pages := NewPageService(storetest.New(t), nil)
	ctx := context.Background()
	for name, tc := range map[string]struct {
		kind      string
		workflows []string
	}{
		"bad kind": {"GitHub PRs", []string{"a"}},
		"twice":    {"github.pr", []string{"a", "a"}},
		"blank":    {"github.pr", []string{" "}},
	} {
		if err := pages.SetPageFavorites(ctx, tc.kind, tc.workflows); !errors.Is(err, ErrPageFavoritesInvalid) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	if _, err := pages.Page(ctx, PageQuery{URL: "chrome://extensions"}); !errors.Is(err, ErrPageUnreadable) {
		t.Fatalf("a browser page: %v", err)
	}
}
