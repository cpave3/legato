package service

import (
	"context"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
)

// An eval trial is never resumed after a crash (LEG-930, spec LEG-905 §
// Pure evals, Ending): its agent whose tmux was lost is ended, not kept
// interrupted, and its step fails with the infra code interrupted, which
// ends the run, whatever the step's on_failure says. Its trial then ends
// unscored: infra (interrupted) as its run ends (EvalPure.RunEnded).
func TestAnEvalTrialsAgentLostInACrashEndsItsStepInsteadOfSuspendingIt(t *testing.T) {
	for _, mark := range []string{store.ExecutionEvalTrial, store.ExecutionEvalShadow} {
		t.Run(mark, func(t *testing.T) {
			f := newSuspendFixture(t, true, true)
			ctx := context.Background()
			session, err := f.store.GetAgentSessionByTaskID(ctx, "LEG-7")
			if err != nil {
				t.Fatal(err)
			}
			if err := f.store.SetExecutionEvalMark(ctx, session.ExecutionID, mark); err != nil {
				t.Fatal(err)
			}
			f.stopAndStart(t)

			step, attempt := f.implement(t)
			if attempt.Status != "failed" || step.ErrorCode != WorkflowStepInterrupted {
				t.Fatalf("step is %s (%q, code %q), attempt %s; want failed with code %s", step.Status, step.Error, step.ErrorCode, attempt.Status, WorkflowStepInterrupted)
			}
			if view := f.show(t); view.Run.Status != "failed" {
				t.Fatalf("the trial's run is %s", view.Run.Status)
			}
			if attempt.Resumable {
				t.Fatal("the trial's step is offered Resume")
			}
			_, interrupted := f.attention(t)
			if len(interrupted) != 0 {
				t.Fatalf("interrupted agents = %+v; a trial's agent is never kept to resume", interrupted)
			}
			if got, err := f.store.GetAgentSessionByID(ctx, session.ID); err != nil || got.Status == store.AgentSessionInterrupted {
				t.Fatalf("the trial's session is %+v (%v)", got, err)
			}
			if _, err := f.workflows.ResumeStep(ctx, f.runID, "implement"); err == nil {
				t.Fatal("the trial's step was resumed")
			}
		})
	}
}
