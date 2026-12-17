package service

import (
	"strings"
	"testing"
)

// The built-ins are legato-job and the reserved review-loop and refine;
// confluence-page was withdrawn (LEG-1105) for a user workflow that
// declares page: {kinds: [confluence.page]}.
func TestBuiltInWorkflowsAreTheJobReviewLoopAndRefine(t *testing.T) {
	t.Parallel()
	var names []string
	for _, definition := range BuiltInWorkflows() {
		names = append(names, definition.Name)
	}
	if got := strings.Join(names, ","); got != "legato-job,review-loop,refine" {
		t.Fatalf("built-in workflows = %s", got)
	}
}
