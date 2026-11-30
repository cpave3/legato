package service

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/storetest"
)

// fixtureStart is before every request of the recorded session.
var fixtureStart = time.Date(2026, 11, 6, 0, 0, 0, 0, time.UTC)

type captureFixture struct {
	db         *store.Store
	home       string
	transcript string
}

// newCaptureFixture is a home with the recorded session (a main transcript
// with a compaction and an API error, and two subagents') in its projects.
func newCaptureFixture(t *testing.T) *captureFixture {
	t.Helper()
	f := &captureFixture{db: storetest.New(t), home: filepath.Join(t.TempDir(), ".claude")}
	f.transcript = filepath.Join(f.home, "projects", "-work", "session.jsonl")
	from := filepath.Join("..", "engine", "transcript", "testdata", "usage", "main")
	copyFixture(t, filepath.Join(from, "session.jsonl"), f.transcript)
	for _, agent := range []string{"agent-agent_0001.jsonl", "agent-agent_0002.jsonl"} {
		copyFixture(t, filepath.Join(from, "session", "subagents", agent), filepath.Join(f.home, "projects", "-work", "session", "subagents", agent))
	}
	return f
}

func copyFixture(t *testing.T, from, to string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
		t.Fatal(err)
	}
	in, err := os.Open(from)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := os.Create(to)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	if _, err := io.Copy(out, in); err != nil {
		t.Fatal(err)
	}
}

func (f *captureFixture) execution(t *testing.T, id string, started time.Time) {
	t.Helper()
	if err := f.db.CreateExecution(context.Background(), store.Execution{ID: id, Kind: store.ExecutionInteractive, Status: store.ExecutionRunning,
		AgentKind: "claude-code", StartedAt: started}); err != nil {
		t.Fatal(err)
	}
}

func (f *captureFixture) note(t *testing.T, path, execution, hook string) {
	t.Helper()
	if err := NoteUsageTranscript(context.Background(), f.db, path, execution, hook, fixtureStart); err != nil {
		t.Fatal(err)
	}
}

// read runs one pass of a capture that knows nothing from before, as one
// after a restart.
func (f *captureFixture) read(t *testing.T) {
	t.Helper()
	capture := NewTokenUsageCapture(TokenUsageCaptureOptions{Store: f.db, Price: config.UsageConfig{}.Price, Roots: []string{f.home}})
	if err := capture.Read(context.Background()); err != nil {
		t.Fatal(err)
	}
}

type usageTotals struct {
	requests, subagent, compactions, unpriced int
	cost                                      int64
	byExecution                               map[string]int
}

func (f *captureFixture) totals(t *testing.T) usageTotals {
	t.Helper()
	ctx := context.Background()
	rows, err := f.db.QueryUsage(ctx, fixtureStart.AddDate(-1, 0, 0), fixtureStart.AddDate(1, 0, 0))
	if err != nil {
		t.Fatal(err)
	}
	spans, err := f.db.UsageSpans(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := usageTotals{byExecution: map[string]int{}}
	for _, row := range rows {
		got.requests += row.Requests
		got.unpriced += row.Unpriced
		got.cost += row.CostMicroUSD
		if row.Subagent {
			got.subagent += row.Requests
		}
		if row.Compaction {
			got.compactions += row.Requests
		}
		got.byExecution[spans[row.SpanID].ExecutionID] += row.Requests
	}
	return got
}

func TestCaptureReadsASessionAndItsSubagentsOnceAcrossRestarts(t *testing.T) {
	t.Parallel()
	f := newCaptureFixture(t)
	f.execution(t, "ex-1", fixtureStart)
	f.note(t, f.transcript, "ex-1", "")
	f.read(t)
	first := f.totals(t)
	if first.requests-first.subagent != 9 || first.subagent == 0 || first.compactions != 1 || first.unpriced != 0 || first.cost == 0 {
		t.Fatalf("totals = %+v", first)
	}
	f.read(t)
	if again := f.totals(t); again.requests != first.requests || again.cost != first.cost {
		t.Fatalf("read again: %+v, was %+v", again, first)
	}
	// A transcript written anew (shorter, then longer) is read from its
	// start, and nothing counts twice.
	raw, _ := os.ReadFile(f.transcript)
	_ = os.WriteFile(f.transcript, raw[:len(raw)/2], 0o600)
	f.read(t)
	_ = os.WriteFile(f.transcript, raw, 0o600)
	f.read(t)
	if again := f.totals(t); again.requests != first.requests || again.cost != first.cost {
		t.Fatalf("after a rewrite: %+v, was %+v", again, first)
	}
}

// A resumed session goes on in the same file under another execution: each
// request is the execution's that ran when it was made, and the history a
// resume begins with, from before Legato knew the session, is no one's.
func TestCaptureSplitsAResumedSessionBetweenItsExecutions(t *testing.T) {
	t.Parallel()
	whole := newCaptureFixture(t)
	whole.execution(t, "ex-1", fixtureStart)
	whole.note(t, whole.transcript, "ex-1", "")
	whole.read(t)
	all := whole.totals(t).requests

	f := newCaptureFixture(t)
	mid := fixtureMiddle(t, f.transcript)
	f.execution(t, "ex-1", fixtureStart)
	f.execution(t, "ex-2", mid)
	f.note(t, f.transcript, "ex-1", "")
	f.note(t, f.transcript, "ex-2", "")
	f.read(t)
	got := f.totals(t)
	if got.requests != all || got.byExecution["ex-1"] == 0 || got.byExecution["ex-2"] == 0 {
		t.Fatalf("totals = %+v, want %d split between both", got, all)
	}

	late := newCaptureFixture(t)
	late.execution(t, "ex-2", mid)
	late.note(t, late.transcript, "ex-2", "")
	late.read(t)
	if only := late.totals(t); only.byExecution["ex-2"] != got.byExecution["ex-2"] || only.requests != only.byExecution["ex-2"] {
		t.Fatalf("a session Legato met at its resume: %+v, want only ex-2's %d", only, got.byExecution["ex-2"])
	}
}

// A forked session's file begins with a copy of the first one's requests.
func TestCaptureCountsAForksCopiedRequestsOnce(t *testing.T) {
	t.Parallel()
	f := newCaptureFixture(t)
	f.execution(t, "ex-1", fixtureStart)
	f.execution(t, "ex-2", fixtureStart)
	f.note(t, f.transcript, "ex-1", "")
	f.read(t)
	before := f.totals(t)
	fork := filepath.Join(f.home, "projects", "-work", "fork.jsonl")
	copyFixture(t, f.transcript, fork)
	f.note(t, fork, "ex-2", "")
	f.read(t)
	if after := f.totals(t); after.requests != before.requests || after.byExecution["ex-2"] != 0 {
		t.Fatalf("after the fork: %+v, was %+v", after, before)
	}
}

// An agent names the path, so only a session file in a Claude Code folder
// Legato knows is ever opened.
func TestCaptureOpensNoFileOutsideClaudesProjects(t *testing.T) {
	t.Parallel()
	f := newCaptureFixture(t)
	f.execution(t, "ex-1", fixtureStart)
	outside := filepath.Join(t.TempDir(), "projects", "x", "s.jsonl")
	copyFixture(t, f.transcript, outside)
	link := filepath.Join(f.home, "projects", "-work", "link.jsonl")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{outside, link, filepath.Join(f.home, "projects", "..", "..", "x.jsonl"), "relative.jsonl", f.transcript + "\n.jsonl", filepath.Join(f.home, "settings.json")} {
		f.note(t, path, "ex-1", "")
	}
	f.read(t)
	if got := f.totals(t); got.requests != 0 {
		t.Fatalf("read %d requests of files outside Claude's projects", got.requests)
	}
}

func TestCapturePricesWhatHadNoPriceOnceOneIsKnown(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newCaptureFixture(t)
	f.execution(t, "ex-1", fixtureStart)
	if err := f.db.RecordUsageEvents(ctx, []store.UsageEvent{{ExecutionID: "ex-1", At: fixtureStart.Add(time.Minute), Tool: "chimera", Model: "manticore/gpt-5", RequestID: "r",
		InputTokens: 1000, OutputTokens: 100, CacheReadTokens: 10}}); err != nil {
		t.Fatal(err)
	}
	f.read(t)
	if got := f.totals(t); got.unpriced != 1 || got.cost != 0 {
		t.Fatalf("without a price: %+v", got)
	}
	priced := config.UsageConfig{Prices: []config.UsagePrice{{Model: "gpt-5", Input: 1, Output: 10, CacheRead: 0.5}}}
	capture := NewTokenUsageCapture(TokenUsageCaptureOptions{Store: f.db, Price: priced.Price, Roots: []string{f.home}})
	if err := capture.Read(ctx); err != nil {
		t.Fatal(err)
	}
	if got := f.totals(t); got.unpriced != 0 || got.cost != 2005 {
		t.Fatalf("with a price: %+v", got)
	}
}

func fixtureMiddle(t *testing.T, path string) time.Time {
	t.Helper()
	capture := newCaptureFixture(t)
	capture.execution(t, "ex", fixtureStart)
	capture.note(t, capture.transcript, "ex", "")
	capture.read(t)
	times, err := capture.db.UsageEventTimes(context.Background(), "ex")
	if err != nil || len(times) < 4 {
		t.Fatalf("times = %v, %v", times, err)
	}
	return times[len(times)/2].Add(-time.Millisecond)
}
