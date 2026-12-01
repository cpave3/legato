package cli

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// WorkItems is the state engine as `legato work`, its broker operations and
// the tools use it: where work items stand, and what they are declared to
// wait for. service.WorkEngine implements it. See docs/ai/work-items.md.
type WorkItems interface {
	// Read and ReadItem answer as much as the caller may read.
	Read(ctx context.Context, by service.WorkCaller, lane string) (any, error)
	ReadItem(ctx context.Context, by service.WorkCaller, name string) (any, error)
	ReadingAgent(ctx context.Context, executionID string) (service.WorkCaller, error)
	ReeveCaller(ctx context.Context, executionID string) (service.WorkCaller, bool)
	AgentCaller(ctx context.Context, executionID string) (service.WorkCaller, error)
	DeclareCondition(ctx context.Context, by service.WorkCaller, taskID, on, reason string) (*service.DeclaredCondition, error)
	ClearCondition(ctx context.Context, by service.WorkCaller, taskID string, id int64) error
	ClearConditionOn(ctx context.Context, by service.WorkCaller, taskID, on string) error
	DeclaredConditions(ctx context.Context, by service.WorkCaller, taskID string) ([]service.DeclaredCondition, error)
}

// WorkRequest is what a `legato work` command asks: of a card (its ID or its
// ticket's key; an agent's own when empty), declared by on or by ID. It never
// says who asks.
type WorkRequest struct {
	Card   string `json:"card,omitempty"`
	On     string `json:"on,omitempty"`
	ID     int64  `json:"id,omitempty"`
	Reason string `json:"reason,omitempty"`
	// Lane is the lane to list, every one when empty.
	Lane string `json:"lane,omitempty"`
}

// WorkCleared is a condition that was cleared: of the card as it was named,
// by on or by ID as it was asked.
type WorkCleared struct {
	Card string `json:"card"`
	On   string `json:"on,omitempty"`
	ID   int64  `json:"id,omitempty"`
}

// WorkDeclaredList is what was declared of a card and stands.
type WorkDeclaredList struct {
	Conditions []service.DeclaredCondition `json:"conditions"`
}

// WorkCommand is one operation on work items. One that reads takes an agent
// that may only look, or that works on no card, too.
type WorkCommand struct {
	Reads bool
	Run   func(ctx context.Context, work WorkItems, by service.WorkCaller, in WorkRequest) (any, error)
}

// WorkCommands are the operations, by their broker names.
var WorkCommands = map[string]WorkCommand{
	"work.list":       {Reads: true, Run: workList},
	"work.show":       {Reads: true, Run: workShow},
	"work.block":      {Run: workBlock},
	"work.unblock":    {Run: workUnblock},
	"work.conditions": {Run: workConditions},
}

func workList(ctx context.Context, work WorkItems, by service.WorkCaller, in WorkRequest) (any, error) {
	return work.Read(ctx, by, in.Lane)
}

func workShow(ctx context.Context, work WorkItems, by service.WorkCaller, in WorkRequest) (any, error) {
	return work.ReadItem(ctx, by, in.card(by))
}

func workBlock(ctx context.Context, work WorkItems, by service.WorkCaller, in WorkRequest) (any, error) {
	return work.DeclareCondition(ctx, by, in.card(by), in.On, in.Reason)
}

func workUnblock(ctx context.Context, work WorkItems, by service.WorkCaller, in WorkRequest) (any, error) {
	cleared := WorkCleared{Card: in.card(by), On: in.On, ID: in.ID}
	if (in.On == "") == (in.ID == 0) {
		return nil, fmt.Errorf("%w: give on or id, one of them", service.ErrConditionInvalid)
	}
	if in.On != "" {
		return cleared, work.ClearConditionOn(ctx, by, cleared.Card, in.On)
	}
	return cleared, work.ClearCondition(ctx, by, cleared.Card, in.ID)
}

func workConditions(ctx context.Context, work WorkItems, by service.WorkCaller, in WorkRequest) (any, error) {
	list, err := work.DeclaredConditions(ctx, by, in.card(by))
	return WorkDeclaredList{Conditions: list}, err
}

// card is the card asked about: an agent's own when it names none.
func (in WorkRequest) card(by service.WorkCaller) string { return cmp.Or(in.Card, by.TaskID) }

// WorkBrokerOps are `legato work` for the caller's session: the agent of the
// execution its token names, which acts on its own card alone and reads no
// other in full; or the Reeve, when the execution is of its session.
func WorkBrokerOps(work WorkItems) map[string]BrokerOp {
	ops := map[string]BrokerOp{}
	for name, command := range WorkCommands {
		ops[name] = func(ctx context.Context, caller BrokerCaller, raw json.RawMessage) (any, error) {
			var in WorkRequest
			if err := json.Unmarshal(raw, &in); err != nil {
				return nil, refuse("bad_request", "the arguments do not read")
			}
			out, err := WorkAsSession(ctx, work, caller.ExecutionID, command, in)
			if code := WorkErrorCode(err); code != "" {
				return nil, refuse(code, err.Error())
			}
			return out, err
		}
	}
	return ops
}

// WorkAsSession runs an operation as the session of an execution that a
// broker token named: the Reeve, or an agent.
func WorkAsSession(ctx context.Context, work WorkItems, executionID string, command WorkCommand, in WorkRequest) (any, error) {
	if reeve, ok := work.ReeveCaller(ctx, executionID); ok {
		return command.Run(ctx, work, reeve, in)
	}
	return WorkAsAgent(ctx, work, executionID, command, in)
}

// WorkAsAgent runs an operation as the agent of an execution.
func WorkAsAgent(ctx context.Context, work WorkItems, executionID string, command WorkCommand, in WorkRequest) (any, error) {
	caller := work.AgentCaller
	if command.Reads {
		caller = work.ReadingAgent
	}
	by, err := caller(ctx, executionID)
	if err != nil {
		return nil, err
	}
	return command.Run(ctx, work, by, in)
}

// conditionErrorCodes are the refusals of a condition, as the CLI and the
// broker name them.
var conditionErrorCodes = []struct {
	err  error
	code string
}{
	{service.ErrConditionNotAllowed, "forbidden"},
	{service.ErrConditionInvalid, "condition_invalid"},
	{service.ErrWorkLane, "lane_invalid"},
	{service.ErrConditionMet, "condition_met"},
	{service.ErrConditionCycle, "condition_cycle"},
	{service.ErrTaskAway, "task_away"},
}

// ConditionErrorCode is the code of a condition that was refused, "" for no
// error and for another.
func ConditionErrorCode(err error) string {
	for _, known := range conditionErrorCodes {
		if errors.Is(err, known.err) {
			return known.code
		}
	}
	return ""
}

// WorkErrorCode is the code of a work operation that was refused, one that
// found nothing among them.
func WorkErrorCode(err error) string {
	if errors.Is(err, store.ErrNotFound) {
		return "not_found"
	}
	return ConditionErrorCode(err)
}
