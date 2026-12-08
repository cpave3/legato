package cli

import (
	"context"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"
)

// An ACP agent's managed hooks (LEG-979): the bridge runs the bundle's
// canary when the session opens, the turn reset as each turn starts, and the
// stop hooks at each clean turn end, holding the stop with its host first.
// A block is sent back to the agent, which carries on.
func TestRunACPBridgeRunsTheAgentsManagedStopHooks(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	bundle := writeEventBundle(t, "antigravity", eventHook{name: "gate", scripts: map[string]string{
		"stop": `if [ -f seen ]; then exit 0; fi; touch seen; echo "fix the lint" >&2; exit 2`,
	}})
	host := &fakeBridgeHost{}
	agent, start, _ := startScripted(t, false)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- RunACPBridge(ctx, nil, ACPBridgeOptions{
			Tool: "antigravity", TaskID: "task-1", RuntimeDir: t.TempDir(), Command: []string{"agy", "acp"}, CWD: "/work",
			Host: host, Transcript: io.Discard, StartAgent: start, HooksBundle: bundle.dir, HooksStateRoot: bundle.stateRoot,
		})
	}()
	<-agent.newParams
	waitUntil(t, "binding", func() bool { return host.read(func(h *fakeBridgeHost) bool { return h.endpoint != "" }) })
	waitUntil(t, "canary", func() bool { return host.read(func(h *fakeBridgeHost) bool { return len(h.reports) == 1 }) })

	resp, err := http.Post(host.endpoint+"/v1/sessions/task-1/messages", "application/json", strings.NewReader(`{"content":"do it"}`))
	if err != nil || resp.StatusCode != http.StatusAccepted {
		t.Fatalf("message: %v %v", resp, err)
	}
	resp.Body.Close()
	waitUntil(t, "two stops", func() bool { return host.read(func(h *fakeBridgeHost) bool { return len(h.reports) == 3 }) })
	waitUntil(t, "idle", func() bool {
		return host.read(func(h *fakeBridgeHost) bool { return len(h.activities) > 0 && h.activities[len(h.activities)-1] == "" })
	})

	prompts := agent.promptTexts()
	if len(prompts) != 2 || !reflect.DeepEqual(prompts[0], []string{"do it"}) || !reflect.DeepEqual(prompts[1], []string{"[legato hook gate] fix the lint"}) {
		t.Errorf("prompts = %q", prompts)
	}
	host.read(func(h *fakeBridgeHost) bool {
		var got []string
		for _, report := range h.reports {
			outcome := ""
			if len(report.Runs) > 0 {
				outcome = report.Runs[0].Outcome
			}
			got = append(got, report.Event+":"+outcome)
			if report.Tool != "antigravity" {
				t.Errorf("report tool = %q", report.Tool)
			}
		}
		if want := []string{"canary:canary", "stop:block", "stop:pass"}; !reflect.DeepEqual(got, want) {
			t.Errorf("reports = %v, want %v", got, want)
		}
		if len(h.holds) != 2 || h.holds[0] == h.holds[1] || h.holds[0] != h.reports[1].StopID || h.holds[1] != h.reports[2].StopID {
			t.Errorf("holds = %v, reports' stops %q %q", h.holds, h.reports[1].StopID, h.reports[2].StopID)
		}
		if want := []string{"working", ""}; !reflect.DeepEqual(h.activities, want) {
			t.Errorf("activities = %q, want %q: the block keeps the turn going", h.activities, want)
		}
		if len(h.operator) != 1 {
			t.Errorf("operator turns = %q: a hook's reason is not the operator's", h.operator)
		}
		return true
	})
	if report := host.reports[2]; report.Turn != 1 {
		t.Errorf("the turn's stops are counted in turn %d, want 1 (the turn reset ran)", report.Turn)
	}

	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the bridge did not stop")
	}
}
