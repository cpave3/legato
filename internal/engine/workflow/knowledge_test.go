package workflow_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/workflow"
)

// The step picker lists the knowledge steps under Knowledge, between Learn
// and Cleanup (LEG-844).
func TestTheKnowledgeStepsAreTheirOwnGroupBetweenLearnAndCleanup(t *testing.T) {
	t.Parallel()
	learn := slices.Index(workflow.StepGroups, "Learn")
	knowledge := slices.Index(workflow.StepGroups, "Knowledge")
	if knowledge < 0 || knowledge != learn+1 || workflow.StepGroups[knowledge+1] != "Cleanup" {
		t.Fatalf("groups = %v, want Knowledge between Learn and Cleanup", workflow.StepGroups)
	}
	var types []string
	for _, spec := range workflow.Catalog() {
		if spec.Group == "Knowledge" {
			types = append(types, spec.Type)
		}
	}
	if !slices.Equal(types, []string{"knowledge.read", "knowledge.search"}) {
		t.Fatalf("Knowledge lists %v", types)
	}
}

// What the file alone can tell is checked when it loads: limit is a whole
// number and tags a list of strings, or an expression that gives one.
func TestKnowledgeSearchFieldKindsAreCheckedWhenTheFileLoads(t *testing.T) {
	t.Parallel()
	file := func(with string) []byte {
		return []byte(`schema_version: 2
name: find
title: Find
inputs:
  limit: {type: integer}
  tags: {type: json}
steps:
  - id: find
    title: Find pages
    type: knowledge.search
    with: {` + with + `}
`)
	}
	for _, good := range []string{
		`query: deploy, limit: 7`,
		`query: deploy, limit: "${{ workflow.inputs.limit }}"`,
		`tags: [ops, runbook]`,
		`tags: "${{ workflow.inputs.tags }}"`,
		`folder: ops`,
	} {
		if _, err := workflow.Parse("find.yaml", file(good)); err != nil {
			t.Errorf("%s: %v", good, err)
		}
	}
	for field, bad := range map[string]string{
		"limit": `query: deploy, limit: many`,
		"tags":  `tags: [ops, 3]`,
	} {
		if _, err := workflow.Parse("find.yaml", file(bad)); err == nil || !strings.Contains(err.Error(), field) {
			t.Errorf("%s: %v, want refused for %s", bad, err, field)
		}
	}
}

// A read needs its path when the file loads.
func TestKnowledgeReadRequiresAPath(t *testing.T) {
	t.Parallel()
	_, err := workflow.Parse("read.yaml", []byte(`schema_version: 2
name: read
title: Read
steps:
  - id: page
    title: Read a page
    type: knowledge.read
    with: {optional: true}
`))
	if err == nil || !strings.Contains(err.Error(), "path") {
		t.Fatalf("err = %v, want path required", err)
	}
}
