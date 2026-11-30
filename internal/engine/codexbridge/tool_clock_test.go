package codexbridge

import (
	"testing"
	"time"

	"github.com/cpave3/legato/internal/leaf/toolclock"
)

// The native events a bridge publishes tell the clock of each tool call, and
// a run that finished ends those that still run.
func TestPublishedToolCallsAreFollowed(t *testing.T) {
	now := time.Date(2026, 11, 30, 5, 0, 0, 0, time.UTC)
	var last toolclock.Report
	clock := newToolClock(func(r toolclock.Report) { last = r })
	at := func(minutes int, events ...nativeEvent) {
		followTools(clock, events, now.Add(time.Duration(minutes)*time.Minute))
	}
	at(0, nativeEvent{"type": "assistant_text_done"}, nativeEvent{"type": "tool_call_start", "callId": "a"})
	if !last.Since.Equal(now) {
		t.Fatalf("%+v, want a since then", last)
	}
	at(1, nativeEvent{"type": "tool_call_result", "callId": "a"})
	if !last.Since.IsZero() || !last.At.Equal(now.Add(time.Minute)) {
		t.Fatalf("%+v, want none that runs", last)
	}
	at(2, nativeEvent{"type": "tool_call_start", "callId": "b"})
	at(3, nativeEvent{"type": "run_finished"})
	if !last.Since.IsZero() {
		t.Fatalf("%+v, want none after the run", last)
	}
	followTools(nil, []nativeEvent{{"type": "run_finished"}}, now)
}
