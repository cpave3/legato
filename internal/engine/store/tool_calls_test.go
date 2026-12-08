package store

import (
	"context"
	"testing"
	"time"
)

// Tool calls follow the usage events' retention: those older are pruned
// with them, and the capture record says so.
func TestToolCallsArePrunedWithTheUsageEvents(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := newTestStore(t)
	if err := s.RecordToolCapture(ctx, "ex-1", true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.BeginToolCapture(ctx, "ex-1", ToolCallSourceNative, usageBase.AddDate(0, 0, -100)); err != nil {
		t.Fatal(err)
	}
	old, recent := usageBase.AddDate(0, 0, -100).UnixMilli(), usageBase.UnixMilli()
	if err := s.UpsertToolCalls(ctx, []AgentToolCall{
		{ExecutionID: "ex-1", CallID: "old", Name: "bash", StartedMs: &old},
		{ExecutionID: "ex-1", CallID: "recent", Name: "bash", StartedMs: &recent},
	}); err != nil {
		t.Fatal(err)
	}
	cutoff := usageBase.AddDate(0, 0, -90)
	if err := s.PruneUsage(ctx, cutoff, usageBase.AddDate(0, 0, -365)); err != nil {
		t.Fatal(err)
	}
	calls, err := s.ListToolCalls(ctx, "ex-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 || calls[0].CallID != "recent" {
		t.Fatalf("calls = %+v, want only the recent one", calls)
	}
	capture, err := s.GetToolCapture(ctx, "ex-1")
	if err != nil {
		t.Fatal(err)
	}
	if capture.PrunedMs == nil || time.UnixMilli(*capture.PrunedMs).After(cutoff) {
		t.Fatalf("capture pruned = %v, want the cutoff", capture.PrunedMs)
	}
}
