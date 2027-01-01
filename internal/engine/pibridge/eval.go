package pibridge

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/cpave3/legato/internal/leaf/evalsession"
)

// Only the event reader updates observations, under Bridge.mu. The settled
// goroutine must release it before each RPC so the reader can make progress.
type evalState struct {
	report        evalsession.Report
	compactStart  time.Time
	awaitingUsage bool
	inFlight      int
	failed        bool
	settling      bool
}

func (b *Bridge) checkEvalModel(model *piModel) error {
	p := b.opts.Eval
	if b.opts.OnEval == nil || model == nil || model.LegatoCapacity <= 0 || model.MaxTokens <= 0 {
		return errors.New("controlled session needs the Legato extension and known model limits")
	}
	window := model.LegatoCapacity
	if p.ContextWindow != nil {
		window = *p.ContextWindow
	}
	reserve := max(8192, model.MaxTokens) + 2048
	if window <= reserve || window > model.LegatoCapacity || window != model.ContextWindow {
		return fmt.Errorf("eval window %d, observed %d, capacity %d, required reserve %d", window, model.ContextWindow, model.LegatoCapacity, reserve)
	}
	return nil
}

// Check idle state again immediately before compact (which implicitly aborts)
// and after switching back to the same saved file.
func (b *Bridge) evalIdle(ctx context.Context) error {
	var state struct {
		Model                     *piModel
		SessionID, SessionFile    string
		IsStreaming, IsCompacting bool
		PendingMessageCount       int
	}
	if err := b.conn.call(ctx, "get_state", nil, &state); err != nil {
		return err
	}
	if state.IsStreaming || state.IsCompacting || state.PendingMessageCount != 0 || state.SessionID != b.SessionID() || state.SessionFile != b.SessionFile() {
		return errors.New("trial session changed or not idle")
	}
	if err := b.checkEvalModel(state.Model); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if state.Model.ref() != b.session.model.ref() || state.Model.ContextWindow != b.eval.report.Observed || b.eval.inFlight != 0 || len(b.session.held) != 0 || len(b.session.pending) != 0 || b.eval.failed {
		return errors.New("trial model changed, pending work or failed checkpoint")
	}
	return nil
}

func (b *Bridge) evalCheckpoint() (string, error) {
	ctx, cancel := context.WithTimeout(b.ctx, 5*time.Minute)
	defer cancel()
	if err := b.evalIdle(ctx); err != nil {
		return "", err
	}
	b.mu.Lock()
	i := b.eval.report.Turns
	b.eval.report.Turns++
	r := b.eval.report
	b.mu.Unlock()
	if i == len(b.opts.Eval.Checkpoints) {
		return "", b.opts.OnEval(r)
	}
	cp := b.opts.Eval.Checkpoints[i]
	if cp.Compact {
		if err := b.conn.call(ctx, "compact", nil, nil); err != nil {
			return "", fmt.Errorf("forced compaction: %w", err)
		}
		b.mu.Lock()
		ok := len(b.eval.report.Compactions) == len(r.Compactions)+1
		b.mu.Unlock()
		if !ok {
			return "", errors.New("no confirmed compaction")
		}
		if err := b.evalIdle(ctx); err != nil {
			return "", err
		}
	}
	if cp.Reopen {
		if b.SessionFile() == "" {
			return "", errors.New("no saved trial session")
		}
		if err := b.conn.call(ctx, "abort", nil, nil); err != nil {
			return "", err
		}
		var result struct{ Cancelled bool }
		if err := b.conn.call(ctx, "switch_session", map[string]any{"sessionPath": b.SessionFile()}, &result); err != nil {
			return "", err
		}
		if result.Cancelled {
			return "", errors.New("trial reopen cancelled")
		}
		if err := b.evalIdle(ctx); err != nil {
			return "", err
		}
		if _, err := b.extensionCommands(ctx); err != nil {
			return "", err
		}
		b.mu.Lock()
		b.eval.report.Reopens++
		b.mu.Unlock()
	}
	return cp.Prompt, nil
}

func estimateSize(tokens int) *evalsession.Size {
	if tokens <= 0 {
		return nil
	}
	return &evalsession.Size{Tokens: tokens, Source: "estimate"}
}
