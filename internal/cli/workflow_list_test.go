package cli

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
	"github.com/cpave3/legato/internal/service"
)

func listedWorkflows() workflowengine.DiscoveryResult {
	return workflowengine.DiscoveryResult{
		Definitions: []*workflowengine.Definition{
			{Name: "review-loop", Title: "Review loop", Tags: []string{"reviews"}, Source: "builtin:review-loop",
				Description: "Review open pull requests in passes, each posted as GitHub reviews from Legato's reviewer App, until a clean pass is confirmed at GitHub's heads (approved), the pull requests close, or the operator ends a stuck loop. Call it with workflow.run; its outputs say how it ended."},
			{Name: "triage", Title: "Triage a task", Source: "/w/triage.workflow.yaml",
				Description: "When a card enters Triage, an agent investigates it."},
			{Name: "bare", Title: "Bare", Source: "/w/bare.workflow.yaml"},
		},
		Errors: []workflowengine.DiscoveryError{{Path: "/w/broken.workflow.yaml", Error: "line 3: bad"}},
	}
}

var listedRuns = map[string]service.WorkflowRunSummary{
	"review-loop": {Total: 12, Last30Days: 4, Running: 1, LastRunID: "wr-1", LastRunAt: "2026-11-28T10:00:00Z", LastStatus: "running"},
	"triage":      {Total: 3, Last30Days: 0, LastRunID: "wr-2", LastRunAt: "2026-09-01T09:00:00Z", LastStatus: "failed"},
}

func TestWorkflowListPrintsEachWorkflowsDescriptionAndRuns(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	if err := WorkflowList(&out, listedWorkflows(), listedRuns, "", false); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, want := range []string{
		"review-loop  Review loop  [reviews]  built-in\n",
		"  Review open pull requests in passes, each posted as GitHub reviews from\n",
		"  runs: 12 · 4 in 30 days · 1 running · last " + local("2026-11-28T10:00:00Z") + " running\n",
		"triage  Triage a task\n  When a card enters Triage, an agent investigates it.\n  runs: 3 · 0 in 30 days · last " + local("2026-09-01T09:00:00Z") + " failed\n",
		"bare  Bare\n  (no description)\n  runs: none\n",
		"! /w/broken.workflow.yaml: line 3: bad\n",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("output has no %q:\n%s", want, text)
		}
	}
	for _, line := range strings.Split(text, "\n") {
		if utf8.RuneCountInString(line) > 80 && !strings.HasPrefix(line, "!") {
			t.Errorf("line longer than 80: %q", line)
		}
	}
	if !strings.Contains(text, "…\n") {
		t.Errorf("the long description is not cut short:\n%s", text)
	}
}

func TestWorkflowListSearchesAndGivesFullFieldsAsJSON(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	if err := WorkflowList(&out, listedWorkflows(), listedRuns, "reviews pull", true); err != nil {
		t.Fatal(err)
	}
	var got struct {
		Definitions []struct {
			Name        string                     `json:"name"`
			Description string                     `json:"description"`
			Runs        service.WorkflowRunSummary `json:"runs"`
		} `json:"definitions"`
		Errors []workflowengine.DiscoveryError `json:"errors"`
	}
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("%v: %s", err, out.String())
	}
	if len(got.Definitions) != 1 || got.Definitions[0].Name != "review-loop" || got.Definitions[0].Runs != listedRuns["review-loop"] || !strings.HasSuffix(got.Definitions[0].Description, "how it ended.") {
		t.Fatalf("definitions = %+v", got.Definitions)
	}
	if len(got.Errors) != 1 {
		t.Fatalf("errors = %+v", got.Errors)
	}
}

// local is an RFC 3339 time as the list shows it, in this machine's zone.
func local(at string) string {
	parsed, _ := time.Parse(time.RFC3339, at)
	return parsed.Local().Format("2006-01-02 15:04")
}
