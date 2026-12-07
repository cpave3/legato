package service

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/hooks"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/storetest"
)

// transcriptAdapter is an adapter of no known tool that declares the
// TranscriptToolCalls capability, or not.
type transcriptAdapter struct {
	fakeAdapter
	reads bool
}

func (a *transcriptAdapter) TranscriptToolCalls() bool { return a.reads }

// importStart is before every line of the tool-call fixture.
var importStart = time.Date(2026, 11, 6, 1, 0, 0, 0, time.UTC)

type importFixture struct {
	db       *store.Store
	home     string
	session  string
	adapters map[string]AIToolAdapter
}

// newImportFixture is a home whose projects hold the tool-call fixture: a
// session's transcript and one sub-agent's.
func newImportFixture(t *testing.T) *importFixture {
	t.Helper()
	f := &importFixture{db: storetest.New(t), home: filepath.Join(t.TempDir(), ".claude"), adapters: map[string]AIToolAdapter{
		"reader": &transcriptAdapter{fakeAdapter: fakeAdapter{name: "reader"}, reads: true},
		"blind":  &transcriptAdapter{fakeAdapter: fakeAdapter{name: "blind"}},
	}}
	f.session = filepath.Join(f.home, "projects", "-work", "session.jsonl")
	from := filepath.Join("..", "engine", "transcript", "testdata", "toolcalls")
	copyFixture(t, filepath.Join(from, "session.jsonl"), f.session)
	copyFixture(t, filepath.Join(from, "session", "subagents", "agent-sub_0001.jsonl"), filepath.Join(f.home, "projects", "-work", "session", "subagents", "agent-sub_0001.jsonl"))
	return f
}

// execution is an execution of an agent of kind, ended unless running,
// whose session the fixture's transcript is.
func (f *importFixture) execution(t *testing.T, id, kind string, running bool) {
	t.Helper()
	ctx := context.Background()
	execution := store.Execution{ID: id, Kind: store.ExecutionInteractive, Status: store.ExecutionSucceeded, AgentKind: kind, StartedAt: importStart}
	if running {
		execution.Status = store.ExecutionRunning
	} else {
		ended := importStart.Add(time.Hour)
		execution.EndedAt = &ended
	}
	if err := f.db.CreateExecution(ctx, execution); err != nil {
		t.Fatal(err)
	}
	if err := NoteUsageTranscript(ctx, f.db, f.session, id, "", importStart); err != nil {
		t.Fatal(err)
	}
}

func (f *importFixture) run(t *testing.T) ToolCallImportReport {
	t.Helper()
	report, err := ImportTranscriptToolCalls(context.Background(), ToolCallImportOptions{Store: f.db, Adapters: f.adapters, Roots: []string{f.home}})
	if err != nil {
		t.Fatal(err)
	}
	return report
}

func (f *importFixture) calls(t *testing.T, execution string) map[string]store.AgentToolCall {
	t.Helper()
	list, err := f.db.ListToolCalls(context.Background(), execution)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]store.AgentToolCall{}
	for _, call := range list {
		out[call.CallID] = call
	}
	return out
}

func msAt(t *testing.T, value string) int64 {
	t.Helper()
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		t.Fatal(err)
	}
	return parsed.UnixMilli()
}

// An imported call carries what a native row of the same call carries: the
// bridge's normalized name, the hash and size of the arguments the bridge
// reports, and a path for a file tool only.
func TestImportFillsAnExecutionsToolCallsAsTheNativeStreamNamesThem(t *testing.T) {
	t.Parallel()
	f := newImportFixture(t)
	f.execution(t, "ex-1", "reader", false)
	report := f.run(t)

	calls := f.calls(t, "ex-1")
	if len(calls) != 6 {
		t.Fatalf("calls = %+v, want the session's 5 and its sub-agent's 1", calls)
	}
	for id, call := range calls {
		if call.Source != store.ToolCallSourceTranscript {
			t.Errorf("%s source = %q", id, call.Source)
		}
	}
	// The hashes are those of the arguments as the bridge sends them, keys
	// sorted: Read's file_path is the bridge's path.
	readHash, readSize := ToolCallArgsDigest([]byte(`{"path":"/work/README.md"}`))
	bashHash, bashSize := ToolCallArgsDigest([]byte(`{"description":"List files","command":"ls"}`))
	agentHash, _ := ToolCallArgsDigest([]byte(`{"purpose":"Explore","prompt":"Look around","agent":"Explore"}`))
	for _, want := range []struct {
		id, raw, name, server, subagent, outcome string
		hash                                     *string
		size                                     *int64
		path                                     string
		started, ended                           int64
	}{
		{id: "toolu_bash", raw: "Bash", name: "bash", outcome: store.ToolCallOK, hash: bashHash, size: bashSize, started: msAt(t, "2026-11-06T02:00:02Z"), ended: msAt(t, "2026-11-06T02:00:03.5Z")},
		{id: "toolu_read", raw: "Read", name: "read", outcome: store.ToolCallError, hash: readHash, size: readSize, path: "/work/README.md", started: msAt(t, "2026-11-06T02:00:04Z"), ended: msAt(t, "2026-11-06T02:00:05Z")},
		{id: "toolu_mcp", raw: "mcp__plugin_legato-tools_legato__report_stage", name: "plugin_legato-tools_legato/report_stage", server: "plugin_legato-tools_legato", outcome: store.ToolCallOK, started: msAt(t, "2026-11-06T02:00:04Z"), ended: msAt(t, "2026-11-06T02:00:06Z")},
		{id: "toolu_agent", raw: "Agent", name: "spawn_agent", outcome: store.ToolCallUnknown, hash: agentHash, started: msAt(t, "2026-11-06T02:00:07Z")},
		{id: "toolu_open", raw: "Edit", name: "edit", outcome: store.ToolCallUnknown, path: "/work/a.go", started: msAt(t, "2026-11-06T02:00:09Z")},
		{id: "toolu_grep", raw: "Grep", name: "grep", subagent: "sub_0001", outcome: store.ToolCallOK, started: msAt(t, "2026-11-06T02:00:07.5Z"), ended: msAt(t, "2026-11-06T02:00:08Z")},
	} {
		got, ok := calls[want.id]
		if !ok {
			t.Errorf("%s was not imported", want.id)
			continue
		}
		if got.RawName != want.raw || got.Name != want.name || got.MCPServer != want.server || got.Subagent != want.subagent || got.Outcome != want.outcome {
			t.Errorf("%s = %+v, want %+v", want.id, got, want)
		}
		if got.StartedMs == nil || *got.StartedMs != want.started {
			t.Errorf("%s started = %v, want %d", want.id, got.StartedMs, want.started)
		}
		if (want.ended == 0) != (got.EndedMs == nil) || (got.EndedMs != nil && *got.EndedMs != want.ended) {
			t.Errorf("%s ended = %v, want %d", want.id, got.EndedMs, want.ended)
		}
		if want.hash != nil && (got.ArgsHash == nil || *got.ArgsHash != *want.hash) {
			t.Errorf("%s args hash = %v, want %s", want.id, got.ArgsHash, *want.hash)
		}
		if want.size != nil && (got.ArgsSize == nil || *got.ArgsSize != *want.size) {
			t.Errorf("%s args size = %v, want %d", want.id, got.ArgsSize, *want.size)
		}
		if gotPath := ""; got.Path != nil {
			gotPath = *got.Path
			if gotPath != want.path {
				t.Errorf("%s path = %q, want %q", want.id, gotPath, want.path)
			}
		} else if want.path != "" {
			t.Errorf("%s has no path, want %q", want.id, want.path)
		}
	}

	capture, err := f.db.GetToolCapture(context.Background(), "ex-1")
	if err != nil {
		t.Fatal(err)
	}
	// The fixture holds a line that is not JSON: what it held is not known.
	if capture.Source != store.ToolCallSourceTranscript || capture.State != store.ToolCapturePartial ||
		capture.Reason != store.ToolCaptureUnreadableLines || capture.BeganMs == nil || *capture.BeganMs != importStart.UnixMilli() {
		t.Fatalf("capture = %+v", capture)
	}
	want := ToolCallImportReport{TranscriptsRead: 2, CallsRead: 6, ExecutionsFilled: 1, CallsImported: 6, CallsAdded: 6, UnreadableLines: 1,
		SkippedTranscripts: map[string]int{}, SkippedExecutions: map[string]int{}, SkippedCalls: map[string]int{}}
	if !reflect.DeepEqual(report, want) {
		t.Fatalf("report = %+v, want %+v", report, want)
	}
}

func TestImportingTwiceChangesNothing(t *testing.T) {
	t.Parallel()
	f := newImportFixture(t)
	f.execution(t, "ex-1", "reader", false)
	f.run(t)
	calls := f.calls(t, "ex-1")
	capture, err := f.db.GetToolCapture(context.Background(), "ex-1")
	if err != nil {
		t.Fatal(err)
	}
	report := f.run(t)
	if report.CallsAdded != 0 || report.ExecutionsFilled != 1 {
		t.Errorf("second report = %+v, want nothing added", report)
	}
	if again := f.calls(t, "ex-1"); !reflect.DeepEqual(again, calls) {
		t.Errorf("calls changed:\n%+v\n%+v", calls, again)
	}
	if again, err := f.db.GetToolCapture(context.Background(), "ex-1"); err != nil || !reflect.DeepEqual(*again, *capture) {
		t.Errorf("capture changed: %+v, %+v (%v)", capture, again, err)
	}
}

// An execution whose calls were captured from its native stream keeps
// them: the import adds no row to it and changes none, even one the stream
// left unsettled.
func TestImportNeverReplacesANativeCapture(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newImportFixture(t)
	f.execution(t, "ex-1", "reader", false)
	if err := f.db.RecordToolCapture(ctx, "ex-1", true); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.BeginToolCapture(ctx, "ex-1", store.ToolCallSourceNative, importStart); err != nil {
		t.Fatal(err)
	}
	native := store.AgentToolCall{ExecutionID: "ex-1", CallID: "toolu_bash", RawName: "Bash", Name: "bash", Outcome: store.ToolCallRunning, Source: store.ToolCallSourceNative}
	if err := f.db.UpsertToolCalls(ctx, []store.AgentToolCall{native}); err != nil {
		t.Fatal(err)
	}
	before := f.calls(t, "ex-1")
	report := f.run(t)
	if after := f.calls(t, "ex-1"); !reflect.DeepEqual(after, before) {
		t.Fatalf("native calls changed:\n%+v\n%+v", before, after)
	}
	capture, err := f.db.GetToolCapture(ctx, "ex-1")
	if err != nil || capture.Source != store.ToolCallSourceNative {
		t.Fatalf("capture = %+v (%v)", capture, err)
	}
	if report.ExecutionsFilled != 0 || report.SkippedExecutions[ToolCallImportNativeCapture] != 1 {
		t.Fatalf("report = %+v", report)
	}
}

// Which executions are read follows their adapter's capability, never a
// tool's name; and one still running is left to its own capture.
func TestImportSkipsExecutionsItMayNotFill(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newImportFixture(t)
	f.execution(t, "ex-blind", "blind", false)
	report := f.run(t)
	if calls := f.calls(t, "ex-blind"); len(calls) != 0 {
		t.Errorf("an adapter without the capability got %d calls", len(calls))
	}
	if _, err := f.db.GetToolCapture(ctx, "ex-blind"); err == nil {
		t.Error("an adapter without the capability got a capture record")
	}
	if report.SkippedExecutions[ToolCallImportNoCapability] != 1 || report.SkippedCalls[ToolCallImportNoCapability] != 6 {
		t.Errorf("report = %+v", report)
	}

	g := newImportFixture(t)
	g.execution(t, "ex-live", "reader", true)
	report = g.run(t)
	if calls := g.calls(t, "ex-live"); len(calls) != 0 {
		t.Errorf("a running execution got %d calls", len(calls))
	}
	if report.SkippedExecutions[ToolCallImportRunning] != 1 {
		t.Errorf("report = %+v", report)
	}
}

func TestImportReadsClaudeCodeByItsCapability(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		adapter AIToolAdapter
		reads   bool
	}{
		{hooks.NewClaudeCodeAdapter("legato"), true},
		{hooks.NewChimeraAdapter("legato"), false},
		{hooks.NewCodexAdapter("legato"), false},
	} {
		if got := readsTranscriptToolCalls(test.adapter); got != test.reads {
			t.Errorf("%s reads transcript tool calls = %v, want %v", test.adapter.Name(), got, test.reads)
		}
	}
}

// A call from before the first execution its transcript was live in is not
// Legato's; a managed hook's own session holds the hook's calls, not the
// agent's.
func TestImportSkipsCallsOfNoExecution(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newImportFixture(t)
	ended := importStart.Add(2 * time.Hour)
	if err := f.db.CreateExecution(ctx, store.Execution{ID: "ex-late", Kind: store.ExecutionInteractive, Status: store.ExecutionSucceeded,
		AgentKind: "reader", StartedAt: time.Date(2026, 11, 6, 2, 0, 8, 500e6, time.UTC), EndedAt: &ended}); err != nil {
		t.Fatal(err)
	}
	if err := NoteUsageTranscript(ctx, f.db, f.session, "ex-late", "", importStart); err != nil {
		t.Fatal(err)
	}
	report := f.run(t)
	calls := f.calls(t, "ex-late")
	// toolu_agent (02:00:07), toolu_open (02:00:09) and the sub-agent's
	// toolu_grep (02:00:07.5); the rest started before it.
	if len(calls) != 3 || report.SkippedCalls[ToolCallImportBeforeExecution] != 3 {
		t.Fatalf("calls = %v, report = %+v", calls, report)
	}

	g := newImportFixture(t)
	g.execution(t, "ex-1", "reader", false)
	hookSession := filepath.Join(g.home, "projects", "-hook", "session.jsonl")
	copyFixture(t, filepath.Join("..", "engine", "transcript", "testdata", "toolcalls", "session.jsonl"), hookSession)
	if err := NoteUsageTranscript(ctx, g.db, hookSession, "ex-1", "codeeval", importStart); err != nil {
		t.Fatal(err)
	}
	report = g.run(t)
	if report.SkippedCalls[ToolCallImportHookSession] != 5 || len(g.calls(t, "ex-1")) != 6 {
		t.Fatalf("report = %+v", report)
	}
}

func TestImportSkipsTranscriptsItCannotRead(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newImportFixture(t)
	f.execution(t, "ex-1", "reader", false)
	outside := filepath.Join(t.TempDir(), "elsewhere", "session.jsonl")
	copyFixture(t, filepath.Join("..", "engine", "transcript", "testdata", "toolcalls", "session.jsonl"), outside)
	if err := NoteUsageTranscript(ctx, f.db, outside, "ex-1", "", importStart); err != nil {
		t.Fatal(err)
	}
	if err := NoteUsageTranscript(ctx, f.db, filepath.Join(f.home, "projects", "-work", "gone.jsonl"), "ex-1", "", importStart); err != nil {
		t.Fatal(err)
	}
	report := f.run(t)
	if report.SkippedTranscripts[ToolCallImportOutsideProjects] != 1 || report.SkippedTranscripts[ToolCallImportMissing] != 1 || report.TranscriptsRead != 2 {
		t.Fatalf("report = %+v", report)
	}
}
