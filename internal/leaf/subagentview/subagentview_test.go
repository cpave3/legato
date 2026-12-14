package subagentview

import (
	"encoding/json"
	"fmt"
	"testing"
)

func TestASubagentIsSpawnedRunning(t *testing.T) {
	t.Parallel()
	view := New("agent-7", "Look", 100)
	if !view.Running() {
		t.Fatal("a new subagent runs")
	}
	got := mustJSON(t, view.Spawned("call-1"))
	if want := `{"parentCallId":"call-1","purpose":"Look","startedAt":100,"subagentId":"agent-7","type":"subagent_spawned"}`; got != want {
		t.Errorf("spawned = %s", got)
	}
}

func TestItsEventsAreWrappedAndOnlyTheNewestKept(t *testing.T) {
	t.Parallel()
	view := New("agent-7", "Look", 0)
	var last map[string]any
	for i := 0; i < EventLimit+5; i++ {
		last = view.Add(map[string]any{"type": "assistant_text_done", "text": fmt.Sprintf("step %d", i)})
	}
	if got := mustJSON(t, last); got != fmt.Sprintf(`{"event":{"text":"step %d","type":"assistant_text_done"},"subagentId":"agent-7","type":"subagent_event"}`, EventLimit+4) {
		t.Errorf("wrapped = %s", got)
	}
	if len(view.Events) != EventLimit || view.Events[0]["text"] != "step 5" {
		t.Errorf("kept %d, first %v", len(view.Events), view.Events[0])
	}
}

func TestATurnsEndSaysHowItEnded(t *testing.T) {
	t.Parallel()
	for reason, status := range map[string]string{"stop": "finished", "interrupted": "interrupted", "error": "error", "max_tokens": "error"} {
		view := New("a", "", 0)
		got := mustJSON(t, view.Finish(reason, 9))
		if view.Status != status || view.Reason != reason || view.EndedAt != 9 || view.Running() {
			t.Errorf("%s: %+v", reason, view)
		}
		if want := fmt.Sprintf(`{"endedAt":9,"reason":%q,"subagentId":"a","type":"subagent_finished"}`, reason); got != want {
			t.Errorf("%s: finished = %s", reason, got)
		}
	}
}

func TestASnapshotIsACopy(t *testing.T) {
	t.Parallel()
	var none *View
	if none.Snapshot() != nil {
		t.Error("no subagent, no snapshot")
	}
	view := New("a", "Look", 1)
	empty := view.Snapshot()
	if got := mustJSON(t, empty); got != `{"subagentId":"a","purpose":"Look","status":"running","startedAt":1,"events":[]}` {
		t.Errorf("snapshot = %s", got)
	}
	view.Add(map[string]any{"type": "x"})
	if len(empty.Events) != 0 {
		t.Error("a snapshot changed with its subagent")
	}
}

func mustJSON(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
