package service

import (
	"context"
	"strings"
	"testing"

	"github.com/cpave3/legato/config"
)

func TestTheRolePromptSaysASetMayRunAtOnceAndToKeepToOneStep(t *testing.T) {
	t.Parallel()
	for _, want := range []string{"may run at once", "one step at a time", "read its result before"} {
		if !strings.Contains(ReeveRolePrompt, want) {
			t.Errorf("the role prompt does not say %q", want)
		}
	}
}

func TestTheSnapshotSaysWhatRunsWithoutAsking(t *testing.T) {
	t.Parallel()
	_, db, _, _ := newReeveFixture(t)
	on := true
	reeve := &config.ReeveConfig{
		Levels:             config.ReeveLevels{Change: "auto"},
		HostOperationsAuto: &on,
		Rules:              []config.ReeveRule{{Pattern: "POST /api/tasks*", Level: "auto"}},
	}
	got := ReeveSnapshot(context.Background(), ReeveSnapshotSource{Store: db, Reeve: reeve})
	for _, want := range []string{"change auto", "risky default", "Host operations: on, run without asking (not as root)", "Run without asking: changes, host operations not as root, POST /api/tasks*"} {
		if !strings.Contains(got, want) {
			t.Errorf("snapshot lacks %q:\n%s", want, got)
		}
	}
}

// The role prompt points to the manual's API page rather than leaving the
// Reeve to guess routes.
func TestTheRolePromptPointsToTheAPIPage(t *testing.T) {
	t.Parallel()
	if !strings.Contains(ReeveRolePrompt, "reference/api") {
		t.Error("the role prompt does not name the API page, reference/api")
	}
}

// The role prompt says how the Reeve supervises the agents it watches: it
// is woken by [legato agent] messages rather than polling, reads before it
// decides, and never answers a permission prompt.
func TestTheRolePromptSaysHowToSuperviseAgents(t *testing.T) {
	t.Parallel()
	for _, want := range []string{"### Supervising agents", "[legato agent]", "watch_agent", "Do not poll", "task's notes", "one step at a time", "permission prompt"} {
		if !strings.Contains(ReeveRolePrompt, want) {
			t.Errorf("the role prompt lacks %q", want)
		}
	}
}

// The role prompt names the reads of a task's notes and plans, and tells
// task notes (a read) from task note (a write).
func TestTheRolePromptSaysHowToReadNotesAndPlans(t *testing.T) {
	t.Parallel()
	for _, want := range []string{"GET /api/tasks/<id>/notes", "GET /api/tasks/<id>/plans", "GET /api/plans/<plan-id>", "legato task notes <id>", "legato task note writes", "legato plan show --task <id>"} {
		if !strings.Contains(ReeveRolePrompt, want) {
			t.Errorf("the role prompt lacks %q", want)
		}
	}
}

// The Reeve does not have an agent post a question twice: one asked with
// the agent tool's own question tool is already in the operator's rail.
func TestTheReeveDoesNotHaveAgentsPostTheirQuestionsTwice(t *testing.T) {
	t.Parallel()
	const want = "never ask an agent to post with for_operator a question it asks with its agent tool's own question tool"
	if !strings.Contains(ReeveRolePrompt, want) {
		t.Fatalf("the Reeve's prompt does not say %q", want)
	}
}
