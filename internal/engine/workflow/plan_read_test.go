package workflow_test

import (
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/workflow"
)

// A plan.read step's revision is a number, or an expression that gives
// one; anything else is refused when the file loads.
func TestPlanReadRevisionIsCheckedWhenTheFileLoads(t *testing.T) {
	t.Parallel()
	file := func(revision string) []byte {
		return []byte(`schema_version: 2
name: read
title: Read
inputs:
  revision: {type: integer}
steps:
  - id: spec
    title: Read the spec
    type: plan.read
    with: {task: AG-1, name: AG-1 spec, revision: ` + revision + `}
`)
	}
	for _, good := range []string{"4", `"${{ workflow.inputs.revision }}"`} {
		if _, err := workflow.Parse("read.yaml", file(good)); err != nil {
			t.Errorf("revision %s: %v", good, err)
		}
	}
	if _, err := workflow.Parse("read.yaml", file("two")); err == nil || !strings.Contains(err.Error(), "revision") {
		t.Fatalf("revision two: %v, want refused", err)
	}
}
