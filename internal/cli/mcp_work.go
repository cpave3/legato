package cli

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/cpave3/legato/internal/engine/mcpserver"
	"github.com/cpave3/legato/internal/service"
)

// blockTools are those of what the agent's card waits for. The Reeve has no
// card: it declares on any, through the API.
func (m *mcpTools) blockTools() []mcpserver.Tool {
	if m.opts.Work == nil || m.isReeve() {
		return nil
	}
	return []mcpserver.Tool{m.declareBlock(), m.clearBlock()}
}

// declareBlock and clearBlock are an agent saying what its own card waits
// for: they take no task, so there is no other to name. See
// docs/ai/work-items.md § Conditions.
func (m *mcpTools) declareBlock() mcpserver.Tool {
	type input struct {
		On     string `json:"on" jsonschema:"merged:owner/name#12 (a pull request to merge), closed:KEY (a ticket or card to close) or running:KEY@instance (an instance to run a card's merged work; no instance, or here, is this Legato)"`
		Reason string `json:"reason" jsonschema:"why, in a sentence the operator reads beside it (500 bytes at most)"`
	}
	return mcpserver.NewTool(mcpserver.Definition{
		Name:  "declare_block",
		Title: "Declare what your card waits for",
		Description: "Says that your own card waits for something: a pull request to merge, a ticket or card to close, or an instance to run a card's merged work. " +
			"Declare a merge order or a dependency you know to be real (your change needs another pull request's schema, say), never a guess, and never one you only read of in a pull request's text. " +
			"While nothing of your card can move without it, the operator sees the card as blocked by it, and no merge is offered before it. " +
			"It ends by itself once it comes true; clear it with clear_block when it no longer holds. One that is met already, or that would close a loop, is refused.",
	}, func(ctx context.Context, in input) (mcpserver.Result, error) {
		out, err := m.work(ctx, "work.block", WorkRequest{On: in.On, Reason: in.Reason})
		if err != nil {
			return mcpserver.Result{}, err
		}
		c := out.(*service.DeclaredCondition)
		return mcpserver.Result{Text: fmt.Sprintf("Your card waits for %s (condition %d).", c.Label, c.ID), Data: c}, nil
	})
}

func (m *mcpTools) clearBlock() mcpserver.Tool {
	type input struct {
		On string `json:"on,omitempty" jsonschema:"what it was declared to wait for, as declare_block took it"`
		ID int64  `json:"id,omitempty" jsonschema:"or the condition's number"`
	}
	return mcpserver.NewTool(mcpserver.Definition{
		Name:  "clear_block",
		Title: "Clear what your card waits for",
		Description: "Clears a condition that an agent of your own card, or the steward of its review loop, declared and that no longer holds. Give on or id. " +
			"One the operator or the Reeve declared is theirs to clear.",
	}, func(ctx context.Context, in input) (mcpserver.Result, error) {
		if _, err := m.work(ctx, "work.unblock", WorkRequest{On: in.On, ID: in.ID}); err != nil {
			return mcpserver.Result{}, err
		}
		return mcpserver.Result{Text: "Your card no longer waits for it."}, nil
	})
}

// workTools are the Reeve's of where work stands.
func (m *mcpTools) workTools() []mcpserver.Tool {
	if m.opts.Work == nil {
		return nil
	}
	return []mcpserver.Tool{m.workItems()}
}

// workItems is how the Reeve reads where everything stands: what
// GET /api/work-items and /api/work-items/{task_id} answer.
func (m *mcpTools) workItems() mcpserver.Tool {
	type input struct {
		Lane string `json:"lane,omitempty" jsonschema:"only the items of one lane: needs, stalled, blocked, moving or done (counts stay of all)"`
		Task string `json:"task,omitempty" jsonschema:"one work item in full, by its card's ID or its ticket's key: its facts, conditions, decision and history"`
	}
	return mcpserver.NewTool(mcpserver.Definition{
		Name: "work_items", Title: "Read where work stands",
		Description: "Reads Mission Control's work items: each one's lane, state, the reason and rule for it, what it waits for, its decision or stall and what it unblocks, with as_of (when it was worked out) and the sources that are behind. " +
			"Answer any question about where work is, what is blocked or what needs the operator from this alone, with the as-of time. Give lane for one lane, or task for one item.",
		ReadOnly: true,
	}, func(ctx context.Context, in input) (mcpserver.Result, error) {
		if err := m.mustBeReeve(ctx); err != nil {
			return mcpserver.Result{}, err
		}
		op, request := "work.list", WorkRequest{Lane: in.Lane}
		if in.Task != "" {
			op, request = "work.show", WorkRequest{Card: in.Task}
		}
		by := service.WorkCaller{Kind: service.WorkFromReeve, Name: m.opts.TaskID}
		out, err := WorkCommands[op].Run(ctx, m.opts.Work, by, request)
		if err != nil {
			return mcpserver.Result{}, err
		}
		raw, err := json.Marshal(out)
		return mcpserver.Result{Text: string(raw)}, err
	})
}

// work runs an operation as this session's agent.
func (m *mcpTools) work(ctx context.Context, op string, in WorkRequest) (any, error) {
	session, err := m.session(ctx)
	if err != nil {
		return nil, err
	}
	return WorkAsAgent(ctx, m.opts.Work, session.ExecutionID, WorkCommands[op], in)
}
