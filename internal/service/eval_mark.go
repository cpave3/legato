package service

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/cpave3/legato/internal/engine/store"
)

// The eval marks, kept in task metadata under "legato" (LEG-905, docs/ai/evals.md
// § The eval mark). EvalMarkKey (legato.eval) marks fixture tasks, the own task
// of every run an eval started and each eval's hidden judge task;
// EvalShadowMarkKey (legato.eval_shadow) marks shadow runs' own tasks. Either
// makes its task an eval task, which nothing shows the operator: IsEval.
const (
	EvalMarkKey       = "eval"
	EvalShadowMarkKey = "eval_shadow"
)

// EvalMark is the value of either mark: the eval, and the trial, "" for a
// task that is no trial's (a judge's host task).
type EvalMark struct {
	Eval  string `json:"eval"`
	Trial string `json:"trial,omitempty"`
}

// MarkEval marks a task with legato.eval.
func MarkEval(ctx context.Context, db *store.Store, taskID string, mark EvalMark) error {
	return markEvalTask(ctx, db, taskID, EvalMarkKey, mark)
}

// MarkEvalShadow marks a task with legato.eval_shadow.
func MarkEvalShadow(ctx context.Context, db *store.Store, taskID string, mark EvalMark) error {
	return markEvalTask(ctx, db, taskID, EvalShadowMarkKey, mark)
}

func markEvalTask(ctx context.Context, db *store.Store, taskID, key string, mark EvalMark) error {
	value, err := evalMarkValue(key, mark)
	if err != nil {
		return err
	}
	if err := db.SetTaskMetadata(ctx, taskID, []string{"legato", key}, value); err != nil {
		return fmt.Errorf("mark task %s %s: %w", taskID, key, err)
	}
	return nil
}

// evalMarkValue is the value kept under legato.<key> for a mark.
func evalMarkValue(key string, mark EvalMark) (map[string]any, error) {
	if key != EvalMarkKey && key != EvalShadowMarkKey {
		return nil, fmt.Errorf("no eval mark %q", key)
	}
	if mark.Eval == "" {
		return nil, fmt.Errorf("an eval mark names its eval")
	}
	value := map[string]any{"eval": mark.Eval}
	if mark.Trial != "" {
		value["trial"] = mark.Trial
	}
	return value, nil
}

// EvalMarkOf is the eval mark in a task's metadata, legato.eval before
// legato.eval_shadow, and whether it has one.
func EvalMarkOf(metadata map[string]any) (EvalMark, bool) {
	legato, _ := metadata["legato"].(map[string]any)
	for _, key := range []string{EvalMarkKey, EvalShadowMarkKey} {
		value, ok := legato[key]
		if !ok || value == nil || value == false {
			continue
		}
		var mark EvalMark
		if raw, err := json.Marshal(value); err == nil {
			_ = json.Unmarshal(raw, &mark)
		}
		return mark, true
	}
	return EvalMark{}, false
}

// IsEval says a task is an eval task: either mark is on it, or it is the own
// task of a run an eval run called. Every producer of what the operator is
// shown checks it, or one of its forms (IsEvalRun, EvalMarks.IsEval), or is
// exempt with a reason (eval_producers_test.go).
func IsEval(ctx context.Context, db *store.Store, taskID string) (bool, error) {
	return db.TaskEvalMarked(ctx, taskID)
}

// IsEvalRun says a run is an eval run: its own task is marked, or an eval
// run called it.
func IsEvalRun(ctx context.Context, db *store.Store, runID string) (bool, error) {
	return db.RunEvalMarked(ctx, runID)
}

// EvalMarks is every eval task and run, read at once (ReadEvalMarks), for a
// producer that asks of many. The zero value marks nothing.
type EvalMarks struct {
	tasks, runs, executions map[string]bool
}

// ReadEvalMarks reads every eval task and run.
func ReadEvalMarks(ctx context.Context, db *store.Store) (EvalMarks, error) {
	marked, err := db.ListEvalMarked(ctx)
	if err != nil {
		return EvalMarks{}, err
	}
	marks := EvalMarks{tasks: map[string]bool{}, runs: map[string]bool{}, executions: map[string]bool{}}
	for _, id := range marked.Executions {
		marks.executions[id] = true
	}
	for _, id := range marked.Tasks {
		marks.tasks[id] = true
	}
	for _, id := range marked.Runs {
		marks.runs[id] = true
	}
	return marks, nil
}

// IsEval says the task is an eval task.
func (m EvalMarks) IsEval(taskID string) bool { return taskID != "" && m.tasks[taskID] }

// IsEvalRun says the run is an eval run.
func (m EvalMarks) IsEvalRun(runID string) bool { return runID != "" && m.runs[runID] }

// IsEvalExecution says the execution is an eval's: it runs on or concerns an
// eval task, or an eval run started it. A shadow's agent concerns the
// primary's card, which is no eval task: ask of its execution.
func (m EvalMarks) IsEvalExecution(executionID string) bool {
	return executionID != "" && m.executions[executionID]
}

// EvalReader reads the eval marks: a source a producer reads through, when
// it holds no store (WorkflowService is one).
type EvalReader interface {
	EvalMarks(ctx context.Context) (EvalMarks, error)
}

// EvalMarks reads every eval task and run of the service's store.
func (s *WorkflowService) EvalMarks(ctx context.Context) (EvalMarks, error) {
	return ReadEvalMarks(ctx, s.store)
}

// dropEvalInputs leaves out the Attention items of eval tasks, and, when
// execution names the execution an item is of ("" for none), those of eval
// executions (EvalMarks.IsEvalExecution): an agent's item may name the card
// it concerns, which is no eval task.
func dropEvalInputs(ctx context.Context, db *store.Store, items []AttentionInput, execution func(AttentionInput) string) ([]AttentionInput, error) {
	marks, err := ReadEvalMarks(ctx, db)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(items, func(item AttentionInput) bool {
		return marks.IsEval(item.TaskID) || (execution != nil && marks.IsEvalExecution(execution(item)))
	}), nil
}

// keyExecution is the execution an item's source key names after prefix,
// up to the next colon.
func keyExecution(prefix string) func(AttentionInput) string {
	return func(item AttentionInput) string {
		rest, ok := strings.CutPrefix(item.SourceKey, prefix)
		if !ok {
			return ""
		}
		id, _, _ := strings.Cut(rest, ":")
		return id
	}
}

// evalRunKey carries the mark a run started under puts on its own task.
type evalRunKey struct{}

type evalRunMark struct {
	key  string
	mark EvalMark
}

// WithEvalRun makes each run WorkflowService starts under ctx an eval run:
// its own task is marked with key (EvalMarkKey or EvalShadowMarkKey) as it is
// made, before any step starts. A run it calls is marked as it is.
func WithEvalRun(ctx context.Context, key string, mark EvalMark) context.Context {
	return context.WithValue(ctx, evalRunKey{}, evalRunMark{key: key, mark: mark})
}

// runTaskMarks are the eval marks a new run's own task is made with, as
// keys under its metadata's "legato": the mark ctx carries, else its parent
// run's, when it has one. The task is made with them, so it is never
// committed unmarked (LEG-916).
func (s *WorkflowService) runTaskMarks(ctx context.Context, parentRunID string) (map[string]any, error) {
	if carried, ok := ctx.Value(evalRunKey{}).(evalRunMark); ok {
		value, err := evalMarkValue(carried.key, carried.mark)
		if err != nil {
			return nil, err
		}
		return map[string]any{carried.key: value}, nil
	}
	marks := map[string]any{}
	if parentRunID == "" {
		return marks, nil
	}
	parent, err := s.store.GetWorkflowRun(ctx, parentRunID)
	if err != nil {
		return nil, fmt.Errorf("read the parent run %s: %w", parentRunID, err)
	}
	task, err := s.store.GetTask(ctx, parent.Run.TaskID)
	if err != nil {
		return nil, fmt.Errorf("read the parent run's task: %w", err)
	}
	metadata, err := store.ParseTaskMetadata(task.Metadata)
	if err != nil {
		return nil, err
	}
	legato, _ := metadata["legato"].(map[string]any)
	for _, key := range []string{EvalMarkKey, EvalShadowMarkKey} {
		if value, ok := legato[key]; ok && value != nil && value != false {
			marks[key] = value
		}
	}
	return marks, nil
}
