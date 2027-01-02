package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/cpave3/legato/internal/engine/mcpserver"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/engine/workflow"
	"github.com/cpave3/legato/internal/service"
)

func supervisionTool[T any](m *mcpTools, name, description string, read bool, run func(context.Context, T) (any, error)) mcpserver.Tool {
	return mcpserver.NewTool(mcpserver.Definition{Name: name, Description: description, ReadOnly: read}, func(ctx context.Context, in T) (mcpserver.Result, error) {
		if err := m.mustBeReeve(ctx); err != nil {
			return mcpserver.Result{}, err
		}
		session, err := m.opts.Store.GetReeveSession(ctx, m.opts.TaskID)
		if err != nil || session.State != store.ReeveRunning || session.APIToken == "" {
			return mcpserver.Result{}, fmt.Errorf("no active Reeve session")
		}
		out, err := run(ctx, in)
		if err != nil {
			return mcpserver.Result{}, fmt.Errorf("%s", clipLine(safeText(err.Error()), 800))
		}
		if result, ok := out.(mcpserver.Result); ok {
			return result, nil
		}
		raw, err := json.Marshal(out)
		if len(raw) > 240<<10 {
			return mcpserver.Result{}, fmt.Errorf("result too large, narrow your selection")
		}
		return mcpserver.Result{Text: string(raw), Data: out}, err
	})
}

func safeText(s string) string { return service.RedactReeveText(s) }

type runQuery struct {
	Run     string `json:"run_id"`
	Path    string `json:"path,omitempty" jsonschema:"exact step path such as round/2/tickets/23/review"`
	Attempt int    `json:"attempt,omitempty" jsonschema:"attempt number at path, from 1"`
	Output  string `json:"output,omitempty" jsonschema:"one output key at path, such as findings"`
	Offset  int    `json:"offset,omitempty" jsonschema:"next_offset for steps, attempts at path, or characters of the selected output"`
}

func (m *mcpTools) workflowRun() mcpserver.Tool {
	return supervisionTool(m, "workflow_run", "Inspect a run without its graph or prompts. Active steps first. Give a full path for retry history and output for a single value. Continue with next_offset.", true, func(ctx context.Context, q runQuery) (any, error) {
		if strings.TrimSpace(q.Run) == "" || q.Offset < 0 || q.Attempt < 0 || q.Path == "" && (q.Output != "" || q.Attempt != 0) {
			return nil, fmt.Errorf("give run_id and a full path for attempt or output, offsets start at zero")
		}
		v, err := m.opts.Store.GetWorkflowRun(ctx, q.Run)
		if err != nil {
			return nil, err
		}
		r := v.Run
		out := map[string]any{"run_id": r.ID, "workflow": r.WorkflowName, "status": r.Status, "current_path": r.CurrentStepID, "started_at": r.StartedAt, "completed_at": r.CompletedAt, "task_id": r.TaskID, "error": clipLine(safeText(r.Error), 300)}
		attempts := map[string]store.WorkflowStepAttempt{}
		var history []any
		var raw string
		for _, a := range v.Attempts {
			if a.AttemptNumber > attempts[a.Path].AttemptNumber {
				attempts[a.Path] = a
			}
			if a.Path == q.Path && (q.Attempt == 0 || q.Attempt == a.AttemptNumber) {
				history = append(history, map[string]any{"attempt": a.AttemptNumber, "id": a.ID, "status": a.Status, "error": clipLine(safeText(a.Error), 500), "started_at": a.StartedAt, "ended_at": a.EndedAt, "task_id": a.TaskID, "session_id": a.AgentSessionID})
				if q.Attempt != 0 && a.OutputsJSON != nil {
					raw = *a.OutputsJSON
				}
			}
		}
		var active, other []any
		counts := map[string]int{}
		for _, s := range v.Steps {
			counts[s.Status]++
			if q.Path != "" && s.Path != q.Path {
				continue
			}
			row := map[string]any{"path": s.Path, "status": s.Status, "attempt": s.LatestAttempt, "attempt_id": attempts[s.Path].ID, "started_at": s.StartedAt, "completed_at": s.CompletedAt}
			if s.ChildRunID != "" {
				row["child_run_id"] = s.ChildRunID
			}
			if s.Error != "" {
				row["error"] = clipLine(safeText(s.Error), 300)
			}
			if s.Pass != nil {
				row["pass"] = *s.Pass
			}
			var loop workflow.LoopState
			if s.LoopStateJSON != "" && json.Unmarshal([]byte(s.LoopStateJSON), &loop) == nil && loop.Started {
				row["count"] = len(loop.Passes)
				if n := len(loop.Passes); n > 0 {
					row["round"] = loop.Passes[n-1].Index
				}
				if loop.Items != nil {
					row["total"] = len(loop.Items)
				}
			}
			if q.Path != "" {
				if q.Attempt != 0 && len(history) == 0 {
					return nil, fmt.Errorf("no such attempt at this path")
				}
				if a := attempts[s.Path]; a.AgentSessionID != nil && (q.Attempt == 0 || q.Attempt == a.AttemptNumber) {
					if agent, err := m.opts.Store.GetAgentSessionByID(ctx, *a.AgentSessionID); err == nil && agent.WorkflowAttemptID == a.ID {
						row["agent"] = map[string]string{"slot": agent.Slot, "task_id": agent.TaskID, "execution_id": agent.ExecutionID, "attempt_id": a.ID}
					}
				}
				out["step"] = row
				if q.Output == "" {
					return resultPage(out, "attempts", history, q.Offset, 40)
				}
				if q.Attempt == 0 {
					raw = s.OutputsJSON
				}
				var fields map[string]any
				if json.Unmarshal([]byte(raw), &fields) != nil {
					return nil, fmt.Errorf("outputs unavailable")
				}
				val, ok := service.RedactSecrets(fields).(map[string]any)[q.Output]
				if !ok {
					return nil, fmt.Errorf("output unavailable for that step or attempt")
				}
				text, ok := val.(string)
				if !ok {
					b, _ := json.Marshal(val)
					text = string(b)
				}
				return textPage(out, "output", safeText(text), q.Offset)
			}
			switch s.Status {
			case "running", "waiting_agent", "waiting_manual", "waiting", "failed", "paused", "suspended", "interrupted":
				active = append(active, row)
			default:
				other = append(other, row)
			}
		}
		if q.Path != "" {
			return nil, fmt.Errorf("no step at that path")
		}
		out["counts"] = counts
		return resultPage(out, "steps", append(active, other...), q.Offset, 50)
	})
}
func resultPage[T any](out map[string]any, key string, items []T, offset, size int) (any, error) {
	if offset < 0 || offset > len(items) {
		return nil, fmt.Errorf("offset out of range")
	}
	end := offset + min(size, len(items)-offset)
	if end < len(items) {
		out["next_offset"] = end
	}
	out[key] = items[offset:end]
	return out, nil
}
func textPage(out map[string]any, key, text string, offset int) (any, error) {
	runes := []rune(text)
	if _, err := resultPage(out, key, runes, offset, 16000); err != nil {
		return nil, err
	}
	out[key] = string(out[key].([]rune))
	return out, nil
}

func (m *mcpTools) workflowWatch() mcpserver.Tool {
	type input struct {
		Action string `json:"action" jsonschema:"watch, list or unwatch"`
		Run    string `json:"run_id,omitempty"`
		Event  string `json:"event,omitempty" jsonschema:"completion, step_finished or review_failure"`
		Path   string `json:"path,omitempty" jsonschema:"exact full path, required for step_finished, optional for review_failure"`
		ID     int64  `json:"id,omitempty" jsonschema:"subscription id for unwatch"`
	}
	return supervisionTool(m, "workflow_watch", "Subscribe instead of polling. Watch a run for completion including cancellation, review failure, or a full step path finishing. List or unwatch by id. Survives restart, follows Reeve wake preferences.", false, func(ctx context.Context, q input) (any, error) {
		db := m.opts.Store
		switch q.Action {
		case "watch":
			if q.ID != 0 || q.Run == "" {
				return nil, fmt.Errorf("give run_id and event")
			}
			if err := service.WatchRun(ctx, db, store.RunWatch{RunID: q.Run, Path: q.Path, Event: q.Event}); err != nil {
				return nil, err
			}
		case "unwatch":
			if q.ID <= 0 || q.Run+q.Event+q.Path != "" {
				return nil, fmt.Errorf("unwatch takes id alone")
			}
			if err := db.RemoveRunWatch(ctx, q.ID); err != nil {
				return nil, err
			}
		case "list":
			if q.ID != 0 || q.Run+q.Event+q.Path != "" {
				return nil, fmt.Errorf("list takes no selector")
			}
		default:
			return nil, fmt.Errorf("choose watch, list or unwatch")
		}
		rows, err := db.RunWatches(ctx)
		return map[string]any{"subscriptions": rows}, err
	})
}

func (m *mcpTools) usageReport() mcpserver.Tool {
	return supervisionTool(m, "usage_report", "Compare recorded requests, tokens, cache and trace timings by run, step, agent, role, provider, model or repo and pr. Includes nested calls once. API-equivalent estimates are not bills. Use next_offset for more.", true, func(ctx context.Context, q service.ReeveUsageQuery) (any, error) {
		return service.NewTokenUsageReports(m.opts.Store).Supervision(ctx, q)
	})
}
