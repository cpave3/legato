package cli_test

import (
	"context"
	"testing"

	"github.com/cpave3/legato/internal/cli"
	"github.com/cpave3/legato/internal/engine/store"
)

// A bridge with no hooks (an ACP agent's) lists the subagents that run as
// the agent's jobs, which the sidebar shows; the list says nothing of the
// agent's own activity, and leaves its other jobs alone.
func TestABridgeListsTheSubagentsThatRun(t *testing.T) {
	t.Parallel()
	a := newHookAgent(t)
	host := cli.StoreBridgeHost(a.s)
	ctx := context.Background()
	if _, err := host.Session(ctx, a.taskID, a.execution); err != nil {
		t.Fatal(err)
	}
	if err := host.Activity(ctx, store.ActivityWorking, ""); err != nil {
		t.Fatal(err)
	}
	shell := store.BackgroundJob{Kind: store.JobBash, ID: "sh-1", Label: "npm run dev"}
	if err := a.s.SetAgentHookState(ctx, a.session().ID, store.ActivityWorking, store.BackgroundJobs{shell}, ""); err != nil {
		t.Fatal(err)
	}
	before := a.session()

	researcher := store.BackgroundJob{Kind: store.JobSubagent, ID: "spawn-1", Label: "Researcher", State: store.ActivityWorking}
	writer := store.BackgroundJob{Kind: store.JobSubagent, ID: "spawn-2", Label: "Writer", State: store.ActivityWaiting}
	if err := host.Subagents(ctx, []store.BackgroundJob{researcher, writer}); err != nil {
		t.Fatal(err)
	}
	got := a.session()
	if got.Activity != store.ActivityWorking || got.HookSource != before.HookSource {
		t.Fatalf("activity %q, source %q", got.Activity, got.HookSource)
	}
	if len(got.BackgroundJobs) != 3 || got.BackgroundJobs[0].ID != "sh-1" ||
		got.BackgroundJobs[1].ID != "spawn-1" || got.BackgroundJobs[2].State != store.ActivityWaiting || got.BackgroundJobs[1].StartedAt.IsZero() {
		t.Fatalf("jobs = %+v", got.BackgroundJobs)
	}
	started := got.BackgroundJobs[1].StartedAt

	if err := host.Subagents(ctx, []store.BackgroundJob{researcher}); err != nil {
		t.Fatal(err)
	}
	got = a.session()
	if len(got.BackgroundJobs) != 2 || got.BackgroundJobs[1].ID != "spawn-1" || !got.BackgroundJobs[1].StartedAt.Equal(started) {
		t.Fatalf("after one ended, jobs = %+v", got.BackgroundJobs)
	}

	if err := host.Subagents(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if got := a.session(); len(got.BackgroundJobs) != 1 || got.BackgroundJobs[0].ID != "sh-1" {
		t.Fatalf("after all ended, jobs = %+v", got.BackgroundJobs)
	}
}
