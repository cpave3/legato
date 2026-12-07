package transcript

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func readToolCalls(t *testing.T, path string) ToolCallRead {
	t.Helper()
	read, err := ReadToolCalls(path)
	if err != nil {
		t.Fatal(err)
	}
	return read
}

func at(t *testing.T, value string) time.Time {
	t.Helper()
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		t.Fatal(err)
	}
	return parsed
}

// The fixture is written by hand in the layout Claude Code 2.1 writes: a
// tool_use block per assistant line, answered by a user line's tool_result,
// one block written twice, a line that is not JSON and a last line still
// being written.
func TestReadToolCallsReadsEachCallOfATranscriptOnceWithItsResult(t *testing.T) {
	t.Parallel()
	read := readToolCalls(t, filepath.Join("testdata", "toolcalls", "session.jsonl"))
	if read.Unreadable != 1 {
		t.Errorf("unreadable lines = %d, want 1 (the half line still being written is not one)", read.Unreadable)
	}
	byID := map[string]ToolCall{}
	var order []string
	for _, call := range read.Calls {
		if _, twice := byID[call.ID]; twice {
			t.Errorf("call %s read twice", call.ID)
		}
		byID[call.ID] = call
		order = append(order, call.ID)
	}
	want := []string{"toolu_bash", "toolu_read", "toolu_mcp", "toolu_agent", "toolu_open"}
	if len(order) != len(want) {
		t.Fatalf("calls = %v, want %v", order, want)
	}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("calls = %v, want %v", order, want)
		}
	}

	bash := byID["toolu_bash"]
	if bash.Name != "Bash" || !bash.StartedAt.Equal(at(t, "2026-11-06T02:00:02Z")) || !bash.EndedAt.Equal(at(t, "2026-11-06T02:00:03.5Z")) ||
		!bash.Answered || bash.Failed || bash.Subagent != "" {
		t.Errorf("bash = %+v", bash)
	}
	var input map[string]any
	if err := json.Unmarshal(bash.Input, &input); err != nil || input["command"] != "ls" {
		t.Errorf("bash input = %s (%v)", bash.Input, err)
	}
	if read := byID["toolu_read"]; !read.Answered || !read.Failed {
		t.Errorf("read = %+v, want answered with an error", read)
	}
	if mcp := byID["toolu_mcp"]; mcp.Name != "mcp__plugin_legato-tools_legato__report_stage" || !mcp.Answered || mcp.Failed {
		t.Errorf("mcp = %+v", mcp)
	}
	if open := byID["toolu_open"]; open.Answered || !open.EndedAt.IsZero() {
		t.Errorf("an unanswered call = %+v", open)
	}
}

func TestReadToolCallsNamesTheSubagentOfASubagentsTranscript(t *testing.T) {
	t.Parallel()
	read := readToolCalls(t, filepath.Join("testdata", "toolcalls", "session", "subagents", "agent-sub_0001.jsonl"))
	if len(read.Calls) != 1 {
		t.Fatalf("calls = %+v", read.Calls)
	}
	if call := read.Calls[0]; call.ID != "toolu_grep" || call.Subagent != "sub_0001" || !call.Answered {
		t.Fatalf("call = %+v", call)
	}
}

func TestReadToolCallsOfAMissingTranscriptIsNotFound(t *testing.T) {
	t.Parallel()
	if _, err := ReadToolCalls(filepath.Join(t.TempDir(), "gone.jsonl")); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}
