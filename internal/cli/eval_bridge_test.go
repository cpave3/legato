package cli_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/cli"
	"github.com/cpave3/legato/internal/engine/broker"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/leaf/evalsession"
	"github.com/cpave3/legato/internal/service"
)

func TestEvalBridgeBrokerKeepsVerificationOnHost(t *testing.T) {
	ctx := t.Context()
	db := newTestStore(t)
	seedTask(t, db, "fixture", "Doing")
	session, err := db.InsertAgentSessionReturningID(ctx, store.AgentSession{TaskID: "fixture", TmuxSession: "trial", AgentKind: "quaver", Status: "running", ExecutionID: "exec"})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := db.CreateExecution(ctx, store.Execution{ID: "exec", ExecutionTaskID: "fixture", AgentKind: "quaver", WorkingDir: dir, WorkflowAttemptID: "attempt", Kind: store.ExecutionWorkflowAgent, Status: store.ExecutionRunning, AgentSessionID: &session, StartedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	if err := db.SetExecutionEvalMark(ctx, "exec", store.ExecutionEvalTrial); err != nil {
		t.Fatal(err)
	}
	if err := db.BeginEvalSession(ctx, "exec", evalsession.Plan{Verify: map[string]string{"answer": "expected"}}); err != nil {
		t.Fatal(err)
	}
	const token = "lgb_trial_fixture"
	if err := db.SetExecutionBrokerToken(ctx, "exec", service.HashBrokerToken(token)); err != nil {
		t.Fatal(err)
	}
	root, err := os.MkdirTemp("", "trial")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(root)
	socket := filepath.Join(root, "broker.sock")
	srv, err := broker.Listen(socket, cli.NewBrokerHandler(db, cli.BrokerDeps{}))
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	host := cli.BrokerBridgeHost(socket, token)
	s, err := host.Session(ctx, "fixture", "exec")
	if err != nil || s.Eval == nil || !s.Verify || s.Eval.Verify != nil {
		t.Fatalf("plan not isolated: %+v, %v", s, err)
	}
	passed := true
	h := host.(interface {
		ObserveEval(context.Context, *evalsession.Report) error
	})
	if err := h.ObserveEval(ctx, &evalsession.Report{Turns: 1, Observed: 32768, Capacity: 131072, Reserve: 10240, Verified: &passed}); err != nil {
		t.Fatal(err)
	}
	result, _, err := db.EvalSession(ctx, "attempt")
	if err != nil || result == nil || result.Verified == nil || *result.Verified || result.FirstVerifiedMS != nil {
		t.Fatalf("self-report accepted: %+v %v", result, err)
	}
}
