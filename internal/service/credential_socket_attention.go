package service

import (
	"context"

	"github.com/cpave3/legato/internal/engine/store"
)

// AttentionSignalSSHAgentUnserved is a running agent whose SSH agent socket
// Legato could not serve again after a restart (LEG-720): its ssh logins
// fail until it is reloaded.
const AttentionSignalSSHAgentUnserved = "ssh_agent_unserved"

// CredentialSocketAttentionProducer names the producer of those items.
const CredentialSocketAttentionProducer = "credential_channels"

// CredentialSocketAttentionAdapter shows each running agent whose SSH agent
// socket the channel host could not serve again, on its task, saying to
// reload it. It reads executions.ssh_socket_problem, which the serving
// process writes, so every process on the data folder shows the same items.
type CredentialSocketAttentionAdapter struct {
	db *store.Store
}

func NewCredentialSocketAttentionAdapter(db *store.Store) *CredentialSocketAttentionAdapter {
	return &CredentialSocketAttentionAdapter{db: db}
}

func (a *CredentialSocketAttentionAdapter) Producer() string {
	return CredentialSocketAttentionProducer
}

func (a *CredentialSocketAttentionAdapter) Snapshot(ctx context.Context) ([]AttentionInput, error) {
	problems, err := a.db.ListSSHSocketProblems(ctx)
	if err != nil {
		return nil, err
	}
	items := make([]AttentionInput, 0, len(problems))
	for _, p := range problems {
		agent := p.TaskTitle
		if agent == "" {
			agent = p.TaskID
		}
		items = append(items, AttentionInput{
			SignalKind: AttentionSignalSSHAgentUnserved, SourceKey: "ssh-socket:" + p.ExecutionID, SourceRevision: p.Problem,
			TaskID: p.TaskID, Category: "agent", Urgency: "high",
			Title:      "Reload the agent of " + agent + ": its SSH agent stopped working",
			Reason:     "Legato restarted and could not serve this agent's SSH agent socket again, so its ssh logins and git pushes over ssh fail. Reloading the agent gives it a new socket.",
			Detail:     p.Problem,
			Navigation: AttentionNavigation{Kind: "agent", Target: p.TaskID},
			Actions:    []AttentionAction{{ID: "open", Label: "Open agent", Kind: "navigate", Intent: "primary"}},
		})
	}
	// An eval task's items are never listed (IsEval).
	return dropEvalInputs(ctx, a.db, items, keyExecution("ssh-socket:"))
}
