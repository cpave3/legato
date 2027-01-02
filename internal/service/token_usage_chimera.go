package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/cpave3/legato/internal/engine/store"
)

// ChimeraUsage is one model request as Legato's Chimera mod reports it, with
// AI SDK's counts: InputTokens includes those read from the cache.
type ChimeraUsage struct {
	RequestID         string    `json:"requestId"`
	At                time.Time `json:"at"`
	Model             string    `json:"model"`
	InputTokens       int64     `json:"inputTokens"`
	OutputTokens      int64     `json:"outputTokens"`
	CachedInputTokens int64     `json:"cachedInputTokens"`
	Subagent          bool      `json:"subagent,omitempty"`
	// Compaction is the request that compacted the conversation, estimated
	// from its size before and after: Chimera does not report its usage.
	Compaction bool `json:"compaction,omitempty"`
	// Hook names the managed hook whose own session made it.
	Hook string `json:"hook,omitempty"`
}

const (
	maxUsageRequests = 100
	maxUsageTokens   = 100_000_000
	maxUsageText     = 200
)

// ErrUsageRefused is a usage report that cannot be a Chimera agent's.
var ErrUsageRefused = errors.New("usage refused")

// RecordChimeraUsage keeps model requests a Chimera agent's mod reported for
// its own execution. A time outside the execution is moved into it: a
// report never reaches into another's.
func RecordChimeraUsage(ctx context.Context, s *store.Store, executionID string, reports []ChimeraUsage, now time.Time) error {
	execution, err := s.GetExecution(ctx, executionID)
	if err != nil {
		return err
	}
	if execution.AgentKind != "chimera" && !isPiAgentKind(execution.AgentKind) {
		return fmt.Errorf("%w: execution %s is no Chimera or Pi agent", ErrUsageRefused, executionID)
	}
	if len(reports) > maxUsageRequests {
		return fmt.Errorf("%w: at most %d requests at a time", ErrUsageRefused, maxUsageRequests)
	}
	var events []store.UsageEvent
	for _, r := range reports {
		r.Model, r.RequestID = strings.TrimSpace(r.Model), strings.TrimSpace(r.RequestID)
		if err := r.check(); err != nil {
			return err
		}
		at := r.At
		if at.Before(execution.StartedAt) {
			at = execution.StartedAt
		}
		if at.After(now) {
			at = now
		}
		cached := min(r.CachedInputTokens, r.InputTokens)
		events = append(events, store.UsageEvent{ExecutionID: executionID, At: at, Tool: execution.AgentKind, Model: r.Model,
			// An agent's IDs are its own execution's: it cannot name another's.
			RequestID:   executionID + ":" + r.RequestID,
			InputTokens: r.InputTokens - cached, OutputTokens: r.OutputTokens, CacheReadTokens: cached,
			Subagent: r.Subagent, Compaction: r.Compaction, Estimated: r.Compaction, Hook: r.Hook != ""})
	}
	if err := noteChimeraRequest(ctx, s, execution, len(events), now); err != nil {
		return err
	}
	return s.RecordUsageEvents(ctx, events)
}

// noteChimeraRequest takes a model request for a tool call of the progress
// clock: Chimera's mod reports none, and one request follows another only
// over one.
func noteChimeraRequest(ctx context.Context, s *store.Store, execution *store.Execution, requests int, now time.Time) error {
	session, err := s.GetRunningAgentSession(ctx, execution.ExecutionTaskID, execution.ID)
	if err != nil || session.ExecutionID != execution.ID || requests == 0 {
		return ignoreNotFound(err)
	}
	return s.TouchAgentTool(ctx, session.ID, now)
}

func (r ChimeraUsage) check() error {
	if !usageText(r.Model) || !usageText(r.RequestID) {
		return fmt.Errorf("%w: a model and a request ID are required", ErrUsageRefused)
	}
	for _, n := range []int64{r.InputTokens, r.OutputTokens, r.CachedInputTokens} {
		if n < 0 || n > maxUsageTokens {
			return fmt.Errorf("%w: %d tokens", ErrUsageRefused, n)
		}
	}
	return nil
}

func usageText(s string) bool {
	return s != "" && len(s) <= maxUsageText && !strings.ContainsFunc(s, unicode.IsControl)
}
