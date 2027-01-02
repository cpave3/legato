package cli

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/engine/mcpserver"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

func (m *mcpTools) agentMessage() mcpserver.Tool {
	type input struct {
		Task      string `json:"task_id"`
		Slot      string `json:"slot" jsonschema:"main or exact named slot from agent_inspect"`
		Execution string `json:"execution_id"`
		Attempt   string `json:"attempt_id,omitempty" jsonschema:"required for workflow agents"`
		Content   string `json:"content"`
		Reason    string `json:"reason"`
	}
	return supervisionTool(m, "agent_message", "Propose a normal message to the inspected execution. No terminal, spawn, resume or answers to approvals. Inspect again on refusal.", false, func(ctx context.Context, in input) (any, error) {
		msg := service.ExactMessage{TaskID: in.Task, ExecutionID: in.Execution, Slot: in.Slot, AttemptID: in.Attempt, Content: in.Content}
		if _, err := msg.Resolve(ctx, m.opts.Store); err != nil {
			return nil, err
		}
		return m.change(ctx, in.Reason, "POST", "/api/agents/"+url.PathEscape(in.Task)+"/message-exact", msg)
	})
}

type inspectQuery struct {
	Task    string `json:"task_id"`
	Slot    string `json:"slot,omitempty" jsonschema:"main by default or a named slot such as reviewer"`
	Attempt string `json:"attempt_id,omitempty"`
}

func (m *mcpTools) agentInspect() mcpserver.Tool {
	return supervisionTool(m, "agent_inspect", "Inspect an exact task slot and optional workflow attempt. Messages and commands are bounded. Null means unknown. Use work_items for authoritative status.", true, m.inspectAgent)
}

func (m *mcpTools) inspectAgent(ctx context.Context, q inspectQuery) (any, error) {
	if q.Task == "" || service.ValidateAgentSlot(q.Slot) != nil {
		return nil, fmt.Errorf("give task_id and a valid slot")
	}
	if q.Slot == "" {
		q.Slot = store.SlotMain
	}
	db := m.opts.Store
	s, err := db.LatestAgentSessionInSlot(ctx, q.Task, q.Slot)
	if err != nil {
		return nil, err
	}
	if q.Attempt != "" && q.Attempt != s.WorkflowAttemptID {
		return nil, fmt.Errorf("attempt no longer owns this slot")
	}
	link := "/agents?task=" + url.QueryEscape(service.AgentSlotKey(q.Task, q.Slot))
	out := map[string]any{"task_id": q.Task, "slot": s.Slot, "execution_id": s.ExecutionID, "run_id": s.WorkflowRunID, "attempt_id": s.WorkflowAttemptID, "tool": s.AgentKind, "model": nil, "tier": nil, "work": nil, "link": link, "activity": s.Activity, "activity_at": s.ActivityAt, "last_tool_at": s.LastToolAt, "observed_at": time.Now().UTC(), "messages": nil, "active_commands": nil, "operator_requests": nil}
	exited := s.Status != "running"
	// codeeval-ignore lost-errors/fallback: the session still has its status, but the launch tier stays unknown
	if e, err := db.GetExecution(ctx, s.ExecutionID); err == nil {
		out["tier"] = e.LaunchTier
		exited = exited || e.Status != store.ExecutionRunning
	}
	stalled := false
	if m.opts.Work != nil {
		card := s.AttributionTaskID
		if card == "" {
			card = q.Task
		}
		// codeeval-ignore lost-errors/ignored-error: a missing work view leaves work unknown and cannot establish a stall
		item, _ := m.opts.Work.ReadItem(ctx, service.WorkCaller{Kind: service.WorkFromReeve, Name: m.opts.TaskID}, card)
		if v, ok := item.(*service.WorkItemView); ok && v != nil {
			out["work"] = map[string]any{"task_id": card, "state": v.State, "lane": v.Lane, "as_of": v.AsOf, "behind": v.Behind, "reason": clipLine(safeText(v.Reason), 300)}
			stalled = v.Stall != nil && len(v.Behind) == 0 && strings.Contains(v.Stall.Key, "|"+s.ExecutionID+"|") && s.ExecutionID != ""
		}
	}
	if exited {
		out["state"] = "exited"
		return out, nil
	}
	var requests []any
	request := func(kind, summary, target string) {
		if len(requests) < 8 {
			requests = append(requests, map[string]string{"kind": kind, "summary": clipLine(safeText(summary), 300), "target": target})
		}
	}
	// codeeval-ignore lost-errors/fallback: native requests remain independently observable when the operator list is unavailable
	if items, err := db.ListTaskOperatorItems(ctx, q.Task); err == nil {
		for _, i := range items {
			if i.ExecutionID == s.ExecutionID && i.Status == "open" && (i.Kind == "question" || i.Kind == "action") {
				request(i.Kind, i.Title, link)
			}
		}
	}
	state := "unknown"
	if s.ChimeraEndpoint != nil && s.ChimeraSessionID != nil && !s.NativeOff {
		timeout, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
		tail, active, model, err := service.InspectConversation(timeout, *s.ChimeraEndpoint, *s.ChimeraSessionID)
		// codeeval-ignore lost-errors/fallback: leave native activity unknown and check stored approvals below
		if err == nil {
			if model != "" {
				out["model"] = model
			}
			out["native_status"] = tail.Status
			messages, commands := []any{}, []string{}
			for _, entry := range tail.Entries {
				if entry.Kind == service.EntryUser || entry.Kind == service.EntryAssistant {
					messages = append(messages, map[string]any{"role": entry.Kind, "text": clipLine(safeText(entry.Text), 500)})
				}
			}
			for _, entry := range active {
				if entry.Command != "" {
					commands = append(commands, clipLine(safeText(entry.Command), 300))
				}
			}
			out["messages"], out["active_commands"] = messages, commands
			if tail.Question != nil {
				request("question", tail.Question.Text, link)
			}
			if p := tail.Permission; p != nil {
				request("permission", p.Tool+" "+p.Reason, link)
			}
			if len(requests) == 0 {
				out["operator_requests"] = []any{}
			}
			switch {
			case len(commands) > 0:
				state = "command_running"
			case len(active) > 0:
				state = "tool_running"
			case tail.Status == "running":
				state = "model_pending"
			case tail.Status == "idle" && (s.WorkflowAttemptID != "" || s.ReeveWaitSince != "" || s.Activity == "background"):
				state = "idle_expected_continuation"
			case tail.Status == "idle":
				state = "idle"
			}
		}
	}
	if out["native_status"] == nil && s.ExecutionID != "" {
		// codeeval-ignore lost-errors/ignored-error: without a snapshot or approval list, requests stay unknown unless independently confirmed
		approvals, _ := db.ListApprovals(ctx, store.ApprovalFilter{Status: store.ApprovalPending, ExecutionID: s.ExecutionID, Limit: 8})
		for _, a := range approvals {
			if a.Source == service.ApprovalSourceAgentQuestion || a.Source == service.ApprovalSourceAgentPermission {
				request(a.Source, a.Title, "/agents?approval="+url.QueryEscape(a.ID))
			}
		}
	}
	out["activity_state"] = state
	if stalled {
		state = "stalled"
	}
	if len(requests) > 0 {
		state = "operator_decision"
		out["operator_requests"] = requests
	}
	out["state"] = state
	return out, nil
}
