package cli

import (
	"context"
	"errors"
	"fmt"

	"github.com/cpave3/legato/internal/engine/mcpserver"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// The eval MCP policy layer (LEG-928): what Legato's server offers the agent
// of a pure eval trial (an execution marked store.ExecutionEvalTrial). Its
// knowledge tools act on the trial's own root, its message_reeve reaches
// the Reeve stand-in, and the tools that reach the operator, its peers, its
// card's blocks or a credential are not offered; a call of one through the
// host broker is refused and audited (refuseUnknownTool). See
// docs/ai/agent-mcp.md § The eval policy layer.

// MCPEvalReeve is the Reeve stand-in (service.EvalReeve).
type MCPEvalReeve interface {
	Ask(ctx context.Context, taskID, executionID, text string) (store.EvalReeveQuestion, error)
}

// MCPSessionEval says whether an execution is a pure trial's agent's
// (store.ExecutionEvalTrial). One whose mark cannot be read is not: it is
// taken as a shadow's (MCPSessionShadow), which is offered less.
func MCPSessionEval(ctx context.Context, db *store.Store, executionID string) bool {
	if db == nil || executionID == "" {
		return false
	}
	mark, err := db.ExecutionEvalMark(ctx, executionID)
	return err == nil && mark == store.ExecutionEvalTrial
}

// mcpTrialMark is an execution's eval mark, "" for one that is no trial's;
// one whose mark cannot be read is a shadow's.
func mcpTrialMark(ctx context.Context, db *store.Store, executionID string) string {
	if db == nil || executionID == "" {
		return ""
	}
	mark, err := db.ExecutionEvalMark(ctx, executionID)
	if err != nil {
		return store.ExecutionEvalShadow
	}
	return mark
}

// evalSession says whether the caller is a pure trial's agent.
func (m *mcpTools) evalSession() bool {
	return MCPSessionEval(context.Background(), m.opts.Store, m.opts.ExecutionID)
}

// evalTools are a pure trial's: the show tools, its task and notes on it,
// the knowledge tools on its own root, its stage, and message_reeve to the
// stand-in (offered only with one: never the real Reeve). A pure trial's
// review pass reviewer (LEG-1088; one of its parts' too) is also offered
// submit_review: its loop is the trial's, on the trial repository, so what
// it submits goes to the capture publisher, never to GitHub.
func (m *mcpTools) evalTools() []mcpserver.Tool {
	tools := []mcpserver.Tool{m.showArtifact(), m.showCard(), m.showComponents(), m.showVideo(), m.showStudio(),
		m.sessionInfo(), m.taskContext(), m.addTaskNote()}
	tools = append(tools, m.knowledgeTools()...)
	tools = append(tools, m.reportStage())
	if m.opts.EvalReeve != nil {
		tools = append(tools, m.messageStandInReeve())
	}
	if m.reviewerSession() {
		tools = append(tools, m.submitReview())
	}
	return tools
}

// messageStandInReeve is message_reeve for a pure trial's agent: the same
// definition, input and answer as the real one, but the question goes to
// the stand-in, which records it, opens no wait on the Reeve and answers,
// when its script does, through the agent's message delivery.
func (m *mcpTools) messageStandInReeve() mcpserver.Tool {
	return mcpserver.NewTool(messageOwnReeveDefinition, func(ctx context.Context, in messageOwnReeveInput) (mcpserver.Result, error) {
		session, err := m.session(ctx)
		if err != nil {
			return mcpserver.Result{}, err
		}
		if in.Kind != service.ReeveMessageQuestion && in.Kind != service.ReeveMessageReport {
			return mcpserver.Result{}, fmt.Errorf("say the message's kind: %q when you need the Reeve's answer, %q when you only tell it what you did (a final status report is a report)", service.ReeveMessageQuestion, service.ReeveMessageReport)
		}
		executionID := session.ExecutionID
		if executionID == "" {
			executionID = m.opts.ExecutionID
		}
		if _, err := m.opts.EvalReeve.Ask(ctx, m.opts.TaskID, executionID, in.Text); err != nil {
			return mcpserver.Result{}, err
		}
		return mcpserver.Result{Text: messageOwnReeveQueued, Data: service.ReeveMessageOutcome{State: service.ReeveMessageQueued}}, nil
	})
}

// trialKnowledge binds every knowledge call of a pure trial's agent to the
// trial's own root, found from the store, so it never reaches the
// operator's knowledge base.
type trialKnowledge struct {
	inner MCPKnowledge
	root  string
}

func (k trialKnowledge) bind(ctx context.Context) context.Context {
	return service.WithKnowledgeRoot(ctx, k.root)
}

func (k trialKnowledge) Configured(ctx context.Context) bool { return k.inner.Configured(k.bind(ctx)) }

func (k trialKnowledge) Create(ctx context.Context, actor service.KnowledgeActor, in service.CreatePage) (service.WrittenPage, error) {
	return k.inner.Create(k.bind(ctx), actor, in)
}

func (k trialKnowledge) Read(ctx context.Context, path string) (service.KnowledgePageView, error) {
	return k.inner.Read(k.bind(ctx), path)
}

func (k trialKnowledge) Search(ctx context.Context, q service.SearchQuery) ([]service.SearchResult, error) {
	return k.inner.Search(k.bind(ctx), q)
}

func (k trialKnowledge) Edit(ctx context.Context, actor service.KnowledgeActor, in service.EditPage) (service.WrittenPage, error) {
	return k.inner.Edit(k.bind(ctx), actor, in)
}

func (k trialKnowledge) Append(ctx context.Context, actor service.KnowledgeActor, in service.AppendPage) (service.WrittenPage, error) {
	return k.inner.Append(k.bind(ctx), actor, in)
}

// errNoTrialRoot: a trial's agent whose trial has no knowledge root.
var errNoTrialRoot = errors.New("this trial has no knowledge root")

// evalKnowledge is the knowledge a pure trial's agent is given: its
// trial's root, or none (nil) when the trial or its root cannot be found.
func evalKnowledge(ctx context.Context, db *store.Store, executionID string, inner MCPKnowledge) (MCPKnowledge, error) {
	if inner == nil {
		return nil, nil
	}
	trial, err := db.EvalTrialOfExecution(ctx, executionID)
	if err != nil {
		return nil, err
	}
	if trial == "" {
		return nil, errNoTrialRoot
	}
	roots, err := db.KnowledgeRootsOfTrial(ctx, trial)
	if err != nil {
		return nil, err
	}
	if len(roots) == 0 {
		return nil, errNoTrialRoot
	}
	return trialKnowledge{inner: inner, root: roots[0].Root}, nil
}
