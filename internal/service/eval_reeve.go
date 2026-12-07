package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// The Reeve stand-in (LEG-928): a pure trial's agent that calls
// message_reeve is answered from its case's script, never by the real
// Reeve. The question is recorded, no wait on the Reeve opens and nothing
// is queued for the Reeve; the answer reaches the agent through the same
// delivery any message to an agent takes, tagged EvalReeveTag. See
// docs/ai/evals.md § The eval MCP policy layer and docs/ai/reeve.md.

// EvalReeveTag opens every answer the stand-in gives.
const EvalReeveTag = "[legato reeve]"

// EvalReeveDelivery delivers a message to a running agent by its address
// (an execution ID): the agent service's QueueMessageTo.
type EvalReeveDelivery interface {
	QueueMessageTo(ctx context.Context, address, message string) error
}

// EvalReeve is the stand-in.
type EvalReeve struct {
	db      *store.Store
	deliver EvalReeveDelivery
	now     func() time.Time
}

// NewEvalReeve makes the stand-in over a store and a delivery.
func NewEvalReeve(db *store.Store, deliver EvalReeveDelivery) *EvalReeve {
	return &EvalReeve{db: db, deliver: deliver, now: func() time.Time { return time.Now().UTC() }}
}

// ErrNotATrial is a stand-in asked by an agent that works in no pure trial.
var ErrNotATrial = errors.New("this agent works in no eval trial, so the Reeve stand-in has nothing for it")

// SetEvalReeveScript keeps a trial's scripted answers where the stand-in
// reads them (EvalWorlds.Make calls it).
func SetEvalReeveScript(ctx context.Context, db *store.Store, trial string, answers []workflowengine.ReeveAnswer) error {
	if answers == nil {
		answers = []workflowengine.ReeveAnswer{}
	}
	raw, err := json.Marshal(answers)
	if err != nil {
		return err
	}
	return db.SetEvalReeveScript(ctx, trial, string(raw))
}

// Ask answers a question a trial's agent asked: the first scripted answer
// whose match the question holds, ignoring case, else the default, else
// none, in which case nothing is delivered. It refuses (ErrNotATrial) an
// agent of no trial, and a trial with no script: it fails closed and never
// passes a question on. The question is recorded whether or not the answer
// reached the agent.
func (r *EvalReeve) Ask(ctx context.Context, taskID, executionID, text string) (store.EvalReeveQuestion, error) {
	text = strings.TrimSpace(text)
	switch {
	case text == "":
		return store.EvalReeveQuestion{}, errors.New("give the text of the message")
	case len([]rune(text)) > ReeveMessageMax:
		return store.EvalReeveQuestion{}, fmt.Errorf("the message is over %d characters: say it shorter, or put the detail in a task note and point to it", ReeveMessageMax)
	}
	trial, err := r.db.EvalTrialOfExecution(ctx, executionID)
	if err != nil {
		return store.EvalReeveQuestion{}, err
	}
	if trial == "" {
		return store.EvalReeveQuestion{}, ErrNotATrial
	}
	raw, ok, err := r.db.EvalReeveScript(ctx, trial)
	if err != nil {
		return store.EvalReeveQuestion{}, err
	}
	if !ok {
		return store.EvalReeveQuestion{}, fmt.Errorf("trial %s has no Reeve script: its world is not made, or was torn down", trial)
	}
	var answers []workflowengine.ReeveAnswer
	if err := json.Unmarshal([]byte(raw), &answers); err != nil {
		return store.EvalReeveQuestion{}, fmt.Errorf("trial %s's Reeve script: %w", trial, err)
	}
	q := store.EvalReeveQuestion{TrialID: trial, ExecutionID: executionID, TaskID: taskID, Question: text, AskedMs: r.now().UnixMilli()}
	q.Answer, q.Matched = scriptedAnswer(answers, text)
	if q.Answer != "" {
		if err := r.deliver.QueueMessageTo(ctx, executionID, EvalReeveTag+" "+q.Answer); err != nil {
			q.DeliveryError = err.Error()
		} else {
			q.Delivered = true
		}
	}
	if q.ID, err = r.db.RecordEvalReeveQuestion(ctx, q); err != nil {
		return q, fmt.Errorf("record the question: %w", err)
	}
	if q.DeliveryError != "" {
		return q, fmt.Errorf("deliver the Reeve's answer: %s", q.DeliveryError)
	}
	return q, nil
}

// scriptedAnswer is the answer a script gives a question, and how it was
// chosen.
func scriptedAnswer(answers []workflowengine.ReeveAnswer, question string) (string, string) {
	folded := strings.ToLower(question)
	for _, a := range answers {
		if !a.Default && a.Match != "" && strings.Contains(folded, strings.ToLower(a.Match)) {
			return a.Text, store.EvalReeveMatched
		}
	}
	for _, a := range answers {
		if a.Default {
			return a.Text, store.EvalReeveDefault
		}
	}
	return "", store.EvalReeveUnanswered
}
