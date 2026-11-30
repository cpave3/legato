package cli_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/cli"
	"github.com/cpave3/legato/internal/engine/broker"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

func usageOf(t *testing.T, s *store.Store) []store.UsageSum {
	t.Helper()
	now := time.Now()
	rows, err := s.QueryUsage(context.Background(), now.AddDate(-10, 0, 0), now.AddDate(10, 0, 0))
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

// The mod's records, as a sandboxed Chimera sends them: through the broker,
// for the session's own execution, each counted once.
func TestChimeraUsageReachesItsExecutionThroughTheBroker(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := newTestStore(t)
	seedChimeraLinkAgent(t, s)
	const token = "lgb_chimera_usage"
	if err := s.SetExecutionBrokerToken(ctx, "native-link-task", service.HashBrokerToken(token)); err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp("", "cu")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	socket := filepath.Join(dir, "b.sock")
	srv, err := broker.Listen(socket, cli.NewBrokerHandler(s, cli.BrokerDeps{}))
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	at := time.Now().UTC().Format(time.RFC3339Nano)
	step := `{"requestId":"run:1","at":"` + at + `","model":"manticore/gpt-5","inputTokens":1000,"outputTokens":50,"cachedInputTokens":900}`
	input := strings.Join([]string{step, step, "not json",
		`{"requestId":"run:2","at":"` + at + `","model":"manticore/gpt-5","inputTokens":-5,"outputTokens":0}`,
		`{"requestId":"run:3","at":"` + at + `","model":"manticore/gpt-5","inputTokens":10,"outputTokens":1,"subagent":true}`,
		`{"requestId":"run:4","at":"` + at + `","model":"manticore/gpt-5","inputTokens":700,"outputTokens":70,"compaction":true}`, ""}, "\n")
	if err := cli.RunChimeraUsage(ctx, cli.BrokerBridgeHost(socket, token), "link-task", "native-link-task", strings.NewReader(input)); err != nil {
		t.Fatal(err)
	}
	got := map[string]store.UsageSum{}
	for _, row := range usageOf(t, s) {
		key := "main"
		if row.Subagent {
			key = "subagent"
		}
		if row.Compaction {
			key = "compaction"
		}
		got[key] = row
	}
	main := got["main"]
	if len(got) != 3 || main.Requests != 1 || main.InputTokens != 100 || main.CacheReadTokens != 900 || main.OutputTokens != 50 {
		t.Fatalf("usage = %+v", got)
	}
	if got["subagent"].Requests != 1 || !got["compaction"].Estimated {
		t.Fatalf("usage = %+v", got)
	}
}

func TestOnlyAChimeraAgentReportsChimeraUsage(t *testing.T) {
	t.Parallel()
	a := newHookAgent(t)
	err := service.RecordChimeraUsage(context.Background(), a.s, a.execution, []service.ChimeraUsage{{RequestID: "r", Model: "m", InputTokens: 1}}, time.Now())
	if err == nil || len(usageOf(t, a.s)) != 0 {
		t.Fatalf("err = %v, usage %v", err, usageOf(t, a.s))
	}
}

// A hook names the session's file, which is noted for the execution the
// hook came from; a tool call's hooks and a subagent's do not.
func TestClaudeHooksNoteTheSessionsTranscript(t *testing.T) {
	t.Parallel()
	a := newHookAgent(t)
	a.send([]byte(`{"hook_event_name":"PostToolUse","tool_name":"Bash","transcript_path":"/h/.claude/projects/p/tool.jsonl"}`))
	a.send([]byte(`{"hook_event_name":"SessionStart","transcript_path":"/h/.claude/projects/p/s.jsonl"}`))
	a.send([]byte(`{"hook_event_name":"Stop","transcript_path":"/h/.claude/projects/p/s.jsonl"}`))
	live, err := a.s.LiveUsageTranscripts(context.Background(), time.Time{})
	if err != nil || len(live) != 1 || live[0].Path != "/h/.claude/projects/p/s.jsonl" || len(live[0].Runs) != 1 || live[0].Runs[0].ExecutionID != a.execution {
		t.Fatalf("transcripts = %+v, %v", live, err)
	}
}
