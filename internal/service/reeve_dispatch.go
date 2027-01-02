package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/cpave3/legato/internal/engine/chimera"
	"github.com/cpave3/legato/internal/engine/store"
)

// ExactMessage identifies the execution the person approved messaging.
// An address must never be resolved again by task alone.
type ExactMessage struct {
	TaskID      string `json:"task_id"`
	Slot        string `json:"slot"`
	ExecutionID string `json:"execution_id"`
	AttemptID   string `json:"attempt_id,omitempty"`
	Content     string `json:"content"`
}

func (q ExactMessage) Resolve(ctx context.Context, db *store.Store) (*store.AgentSession, error) {
	if q.TaskID == "" || q.ExecutionID == "" || q.Slot == "" || ValidateAgentSlot(q.Slot) != nil || strings.TrimSpace(q.Content) == "" || len(q.Content) > 16000 {
		return nil, fmt.Errorf("give task, slot, execution and a message of 1–16000 bytes")
	}
	if IsReeveTask(ctx, db, q.TaskID) {
		return nil, fmt.Errorf("cannot message the Reeve")
	}
	sessions, err := db.ListTaskAgentSessions(ctx, q.TaskID)
	if err != nil {
		return nil, err
	}
	var s *store.AgentSession
	for i := range sessions {
		if sessions[i].Slot == q.Slot {
			if s != nil {
				return nil, fmt.Errorf("ambiguous slot")
			}
			s = &sessions[i]
		}
	}
	if s == nil || s.ExecutionID != q.ExecutionID || s.WorkflowAttemptID != q.AttemptID || s.NativeOff || s.ChimeraEndpoint == nil || s.ChimeraSessionID == nil {
		return nil, fmt.Errorf("stale target or native messaging unavailable, inspect the exact slot again")
	}
	if mark, err := db.ExecutionEvalMark(ctx, q.ExecutionID); err != nil || mark != "" {
		return nil, fmt.Errorf("cannot verify a non-eval target")
	}
	if q.AttemptID != "" {
		view, err := db.GetWorkflowRun(ctx, s.WorkflowRunID)
		if err != nil {
			return nil, err
		}
		found := false
		for _, a := range view.Attempts {
			if a.ID == q.AttemptID && (a.AgentSessionID == nil || *a.AgentSessionID == s.ID) && (a.Status == "running" || strings.HasPrefix(a.Status, "waiting")) && a.EndedAt == nil {
				found = true
			}
		}
		if !found {
			return nil, fmt.Errorf("workflow attempt no longer active")
		}
	}
	ex, err := db.GetExecution(ctx, q.ExecutionID)
	if err != nil || ex.Status != store.ExecutionRunning || ex.ExecutionTaskID != q.TaskID || ex.AgentSessionID == nil || *ex.AgentSessionID != s.ID {
		return nil, fmt.Errorf("execution no longer owns this target")
	}
	return s, nil
}

// ReeveMessageTag keeps an automated follow-up from closing operator items.
const ReeveMessageTag = "[legato reeve]"

// DispatchExact posts plain text to the verified native binding. Even a
// busy response never switches to the terminal or another session.
func (a *agentService) DispatchExact(ctx context.Context, q ExactMessage) error {
	s, err := q.Resolve(ctx, a.store)
	if err != nil {
		return fmt.Errorf("refused: %w", err)
	}
	client := chimera.NewClient(*s.ChimeraEndpoint)
	text := ReeveMessageTag + " " + q.Content
	err = client.PostMessage(ctx, *s.ChimeraSessionID, text)
	if errors.Is(err, chimera.ErrBusy) {
		current, check := q.Resolve(ctx, a.store)
		if check != nil || current.ID != s.ID || *current.ChimeraEndpoint != *s.ChimeraEndpoint || *current.ChimeraSessionID != *s.ChimeraSessionID {
			return errors.New("refused: target changed")
		}
		err = client.PostMessageAppend(ctx, *s.ChimeraSessionID, text)
	}
	if errors.Is(err, chimera.ErrBusy) {
		return errors.New("refused: agent busy")
	}
	if err != nil {
		return fmt.Errorf("delivery failed (%s), inspect before retrying", clipRunes(oneLine(RedactReeveText(err.Error())), 240))
	}
	return nil
}
