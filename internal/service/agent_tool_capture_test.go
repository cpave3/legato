package service

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/hooks"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/storetest"
)

// streamingAdapter is an adapter of no known tool that reports the
// ToolCallStream capability, or not.
type streamingAdapter struct {
	fakeAdapter
	streams bool
}

func (a *streamingAdapter) ToolCallStream() bool { return a.streams }

// Every execution starts with a capture record that follows its adapter's
// capability, whatever the tool: one that reports tool calls is waiting for
// its stream, one that cannot is not captured, for that reason.
func TestSpawnRecordsTheToolCallCaptureByTheAdaptersCapability(t *testing.T) {
	claudeWithBridge := hooks.NewClaudeCodeAdapter("legato")
	claudeWithBridge.SetModDir(t.TempDir())
	for _, test := range []struct {
		name    string
		adapter AIToolAdapter
		reason  string
	}{
		{"an adapter reporting ToolCallStream", &streamingAdapter{fakeAdapter: fakeAdapter{name: "streamer"}, streams: true}, store.ToolCaptureNotAttached},
		{"an adapter that does not", &streamingAdapter{fakeAdapter: fakeAdapter{name: "silent"}}, store.ToolCaptureNoCapability},
		{"claude code with its bridge", claudeWithBridge, store.ToolCaptureNotAttached},
		{"claude code without it", hooks.NewClaudeCodeAdapter("legato"), store.ToolCaptureNoCapability},
		{"chimera", hooks.NewChimeraAdapter("legato"), store.ToolCaptureNotAttached},
		{"codex", hooks.NewCodexAdapter("legato"), store.ToolCaptureNoCapability},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			s, err := storetest.Open(t, filepath.Join(t.TempDir(), "capture.db"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { s.Close() })
			svc := NewAgentService(s, newMockTmux(), t.TempDir(), AgentServiceOptions{
				Adapter: test.adapter, DisablePeerAwareness: true, BriefKickoffDelay: time.Millisecond,
			})
			svc.(*agentService).nativeBindTimeout = time.Millisecond
			ctx := context.Background()
			createTask(t, s, "task-t")
			if err := svc.SpawnAgent(ctx, "task-t", 0, 0, AgentSpawnOptions{AgentKind: test.adapter.Name(), WorkingDir: t.TempDir()}); err != nil {
				t.Fatal(err)
			}
			session, err := s.GetAgentSessionByTaskID(ctx, "task-t")
			if err != nil {
				t.Fatal(err)
			}
			capture, err := s.GetToolCapture(ctx, session.ExecutionID)
			if err != nil {
				t.Fatal(err)
			}
			if capture.State != store.ToolCaptureNotCaptured || capture.Reason != test.reason {
				t.Fatalf("capture = %s (%s), want not_captured (%s)", capture.State, capture.Reason, test.reason)
			}
		})
	}
}
