package service

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/storetest"
)

func TestConfluenceWorkflowIsOfferedOnAConfluencePage(t *testing.T) {
	t.Parallel()
	read := ReadPage("https://acme.atlassian.net/wiki/spaces/AGENTX/pages/941359136/Agency+-+Default+Team+Roles", "", testProviders)
	fit, ok := FitWorkflow(BuiltInConfluenceWorkflow(), read.Kind.ID, read.Values)
	if !ok {
		t.Fatal("not listed")
	}
	var filled []string
	for _, fill := range fit.Fills {
		filled = append(filled, fill.Input)
	}
	if fit.Fit != PageFitNeeds || !reflect.DeepEqual(filled, []string{"page_id", "page_url", "space"}) || !reflect.DeepEqual(fit.Asks, []string{"instruction"}) {
		t.Fatalf("fit = %+v, want the page's values filled and the instruction asked", fit)
	}
	other := ReadPage("https://github.com/cpave3/legato/pull/1", "", testProviders)
	if fit, _ := FitWorkflow(BuiltInConfluenceWorkflow(), other.Kind.ID, other.Values); fit.Fit != PageFitOther {
		t.Fatalf("on a pull request: fit = %s, want other", fit.Fit)
	}
}

func TestConfluenceWorkflowStartsAnAgentWithThePageAndTheInstruction(t *testing.T) {
	t.Parallel()
	db, err := storetest.Open(t, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	agent := &fakeWorkflowExecutor{typeName: "agent.run", result: WorkflowExecutionResult{Status: "waiting_agent"}}
	workflows := NewWorkflowService(db, []WorkflowExecutor{NewRepoEnsureExecutor(nil), agent})

	page := "https://acme.atlassian.net/wiki/spaces/AGENTX/pages/941359136/Roles"
	view, err := workflows.Start(context.Background(), BuiltInConfluenceWorkflow(), map[string]string{
		"page_url": page, "page_id": "941359136", "space": "AGENTX", "instruction": "Make a Jira ticket from this page",
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if len(agent.starts) != 1 {
		t.Fatalf("agent starts = %d, run = %+v", len(agent.starts), view.Run)
	}
	with := agent.starts[0].With
	prompt, _ := with["prompt"].(string)
	for _, want := range []string{page, "941359136", "AGENTX", "Make a Jira ticket from this page"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt does not name %q:\n%s", want, prompt)
		}
	}
	if with["keep_agent"] != true || with["working_dir"] != "" || with["repo"] != "" {
		t.Fatalf("agent step with = %#v", with)
	}
	if view.Run.WorkflowName != ConfluenceWorkflowName {
		t.Fatalf("workflow name = %q", view.Run.WorkflowName)
	}
}

func TestConfluenceWorkflowNeedsAnInstruction(t *testing.T) {
	t.Parallel()
	db, err := storetest.Open(t, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	agent := &fakeWorkflowExecutor{typeName: "agent.run", result: WorkflowExecutionResult{Status: "waiting_agent"}}
	workflows := NewWorkflowService(db, []WorkflowExecutor{NewRepoEnsureExecutor(nil), agent})
	if _, err := workflows.Start(context.Background(), BuiltInConfluenceWorkflow(), map[string]string{"page_url": "https://acme.atlassian.net/wiki/x/Ab"}); err == nil || len(agent.starts) != 0 {
		t.Fatalf("err = %v, starts = %d; want a refusal", err, len(agent.starts))
	}
}
