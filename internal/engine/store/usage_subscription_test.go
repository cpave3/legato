package store

import (
	"context"
	"fmt"
	"math"
	"path/filepath"
	"testing"
	"time"
)

func TestEachRequestIsAttributedToTheSubscriptionThatServedIt(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := newTestStore(t)
	for i, c := range []struct{ name, tool, account, model, want string }{
		{"Claude personal", "claude-code", "", "claude-opus-5-5", "claude"},
		{"Claude's default account by name", "claude-code", "default", "claude-opus-5-5", "claude"},
		{"Claude Work", "claude-code", "work", "claude-opus-5-5", "claude:work"},
		{"Codex CLI", "codex", "", "gpt-5", "codex"},
		{"Chimera on Codex", "chimera", "", "codex/gpt-5", "codex"},
		{"Chimera on OpenCode Go", "chimera", "", "opencode-go/glm-5", "opencode"},
		{"Chimera through Manticore, before it says", "chimera", "", "manticore/gpt", ""},
		{"Chimera on a provider no meter is of", "chimera", "", "local/qwen", ""},
		{"Chimera keeps no Claude account", "chimera", "work", "manticore/gpt", ""},
	} {
		exec := "ex-" + string(rune('a'+i))
		usageExecution(t, s, Execution{ID: exec, AgentKind: c.tool})
		if err := s.AddUsageSpan(ctx, UsageSpan{ExecutionID: exec, StartedAt: usageBase, Account: c.account}); err != nil {
			t.Fatal(err)
		}
		event := usageEvent(exec, exec, usageBase.Add(time.Minute), 1, 1)
		event.Tool, event.Model = c.tool, c.model
		recordUsage(t, s, event)
		spans, err := s.UsageSpans(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range usageRows(t, s) {
			if spans[row.SpanID].ExecutionID == exec && row.Subscription != c.want {
				t.Errorf("%s: %q, want %q", c.name, row.Subscription, c.want)
			}
		}
	}
	// Daily sums keep it.
	if err := s.PruneUsage(ctx, usageBase.AddDate(0, 0, 2), usageBase.AddDate(0, 0, -365)); err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	for _, row := range usageRows(t, s) {
		got[row.Subscription] += row.Requests
	}
	if got["claude"] != 2 || got["claude:work"] != 1 || got["codex"] != 2 || got["opencode"] != 1 || got[""] != 3 {
		t.Fatalf("rolled up = %v", got)
	}
}

func TestAMetersRisesAreKeptAsMoves(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	at := func(minutes int) time.Time { return usageBase.Add(time.Duration(minutes) * time.Minute) }
	reset := at(60)
	type reading struct {
		minute  int
		percent float64
		resets  time.Time
	}
	for _, c := range []struct {
		name     string
		readings []reading
		want     []UsageMeterMove
	}{
		{"the first reading says nothing of who used it", []reading{{0, 40, reset}}, nil},
		{"a rise is of all the time since the last change", []reading{{0, 10, reset}, {5, 10, reset}, {10, 12, reset}, {15, 13, reset}},
			[]UsageMeterMove{{FromMS: at(0).UnixMilli(), ToMS: at(10).UnixMilli(), Points: 2}, {FromMS: at(10).UnixMilli(), ToMS: at(15).UnixMilli(), Points: 1}}},
		{"a new window counts from the last one's end", []reading{{0, 90, reset}, {70, 4, reset.Add(5 * time.Hour)}},
			[]UsageMeterMove{{FromMS: reset.UnixMilli(), ToMS: at(70).UnixMilli(), Points: 4}}},
		{"the old window, still read after its end, is no new one", []reading{{0, 90, reset}, {61, 91, reset}, {66, 1, reset.Add(5 * time.Hour)}},
			[]UsageMeterMove{{FromMS: at(0).UnixMilli(), ToMS: at(61).UnixMilli(), Points: 1}, {FromMS: reset.UnixMilli(), ToMS: at(66).UnixMilli(), Points: 1}}},
		{"a reset time that drifts is no new window", []reading{{0, 10, reset}, {5, 10, reset.Add(5 * time.Minute)}, {10, 11, reset.Add(10 * time.Minute)}},
			[]UsageMeterMove{{FromMS: at(0).UnixMilli(), ToMS: at(10).UnixMilli(), Points: 1}}},
		{"a fall (a rolling window, an early reset) only starts again", []reading{{0, 10, reset}, {5, 6, reset}, {10, 8, reset}},
			[]UsageMeterMove{{FromMS: at(5).UnixMilli(), ToMS: at(10).UnixMilli(), Points: 2}}},
		{"an older or repeated reading is none", []reading{{5, 10, reset}, {5, 12, reset}, {0, 20, reset}}, nil},
	} {
		s := newTestStore(t)
		for _, r := range c.readings {
			if err := s.RecordUsageMeters(ctx, "claude", at(r.minute), []UsageMeterReading{{Meter: "five_hour", Percent: r.percent, ResetsAt: r.resets}}); err != nil {
				t.Fatal(err)
			}
		}
		moves, err := s.UsageMeterMoves(ctx, usageBase, usageBase.AddDate(0, 0, 1))
		if err != nil || len(moves) != len(c.want) {
			t.Errorf("%s: %+v, %v", c.name, moves, err)
			continue
		}
		for i, m := range moves {
			c.want[i].ID, c.want[i].Provider, c.want[i].Meter = m.ID, "claude", "five_hour"
			if m != c.want[i] {
				t.Errorf("%s: move %d = %+v, want %+v", c.name, i, m, c.want[i])
			}
		}
	}
}

func TestAMetersRiseIsSharedByWeightAmongTheSubscriptionsRequests(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := newTestStore(t)
	for exec, account := range map[string]string{"personal": "", "work-a": "work", "work-b": "work"} {
		usageExecution(t, s, Execution{ID: exec, AgentKind: "claude-code"})
		if err := s.AddUsageSpan(ctx, UsageSpan{ExecutionID: exec, StartedAt: usageBase, Account: account}); err != nil {
			t.Fatal(err)
		}
	}
	at := func(minutes int) time.Time { return usageBase.Add(time.Duration(minutes) * time.Minute) }
	meters := func(minute int, fiveHour, weekly, opus float64) {
		t.Helper()
		if err := s.RecordUsageMeters(ctx, "claude:work", at(minute), []UsageMeterReading{
			{Meter: "five_hour", Percent: fiveHour}, {Meter: "weekly", Percent: weekly}, {Meter: "weekly_opus", Percent: opus}}); err != nil {
			t.Fatal(err)
		}
	}
	meters(0, 10, 50, 20)
	// Weights: 100 output is 500, 5000 read from the cache is 500, and 1000
	// input is 1000.
	out := usageEvent("work-a", "out", at(2), 0, 100)
	read := usageEvent("work-b", "read", at(3), 0, 0)
	read.CacheReadTokens = 5000
	sonnet := usageEvent("work-b", "sonnet", at(4), 1000, 0)
	sonnet.Model = "claude-sonnet-5-5"
	recordUsage(t, s, out, read, sonnet, usageEvent("personal", "other", at(3), 9000, 0), usageEvent("work-a", "before", at(0), 9000, 0))
	meters(5, 18, 51, 22)
	recordUsage(t, s, usageEvent("work-a", "unread", at(9), 9000, 0))

	shares, err := s.UsageShares(ctx, usageBase, usageBase.AddDate(0, 0, 1))
	if err != nil {
		t.Fatal(err)
	}
	spans, err := s.UsageSpans(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]float64{}
	for _, share := range shares {
		got[spans[share.SpanID].ExecutionID+" "+share.Meter] += share.Points
	}
	for key, want := range map[string]float64{"work-a five_hour": 2, "work-b five_hour": 6, "work-a weekly": 0.25, "work-b weekly": 0.75,
		"work-a weekly_opus": 1, "work-b weekly_opus": 1} {
		if math.Abs(got[key]-want) > 1e-9 {
			t.Errorf("%s = %g, want %g", key, got[key], want)
		}
	}
	if len(got) != 6 {
		t.Errorf("shares = %v: the personal subscription's and the not yet read have none", got)
	}
	// A range with part of a move keeps the whole move's divisor.
	shares, err = s.UsageShares(ctx, at(4), at(5))
	points := 0.0
	for _, share := range shares {
		if share.Meter == "five_hour" {
			points += share.Points
		}
	}
	if err != nil || points != 4 {
		t.Errorf("five_hour in part of the move = %g, %v", points, err)
	}
}

// Not parallel: NewBefore swaps the migrations every store opens with.
func TestUsageFromBeforeSubscriptionsIsAttributedByItsAccount(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "legato.db")
	old, err := NewBefore(path, "_usage_subscriptions.sql")
	if err != nil {
		t.Fatal(err)
	}
	at := usageBase.UnixMilli()
	for _, q := range []string{
		`INSERT INTO usage_spans (id, execution_id, started_ms, tool, account) VALUES (1, 'a', 0, 'claude-code', ''), (2, 'b', 0, 'claude-code', 'work'), (3, 'c', 0, 'chimera', '')`,
		fmt.Sprintf(`INSERT INTO usage_events (execution_id, span_id, at_ms, tool, model, request_id, input_tokens) VALUES
			('a', 1, %[1]d, 'claude-code', 'm', '1', 1), ('b', 2, %[1]d, 'claude-code', 'm', '2', 1), ('c', 3, %[1]d, 'chimera', 'manticore/gpt', '3', 1),
			('c', 3, %[1]d, 'chimera', 'codex/gpt', '4', 1), ('c', 3, %[1]d, 'chimera', 'opencode-go/glm', '5', 1), ('c', 3, %[1]d, 'chimera', 'opencode/glm', '6', 1), ('c', 3, %[1]d, 'codex', 'gpt-5', '7', 1)`, at),
		`INSERT INTO usage_rollups (day, span_id, tool, model, subagent, compaction, estimated, requests, unpriced, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, cost_microusd) VALUES
			('2026-08-01', 2, 'claude-code', 'm', 0, 0, 0, 7, 0, 70, 1, 2, 3, 4), ('2026-08-01', 3, 'chimera', 'manticore/gpt', 0, 0, 0, 5, 5, 50, 0, 0, 0, 0), ('2026-08-01', 3, 'chimera', 'codex/gpt', 0, 0, 0, 20, 20, 1, 0, 0, 0, 0)`,
	} {
		if _, err := old.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	got := map[string]int{}
	rows, err := s.QueryUsage(ctx, usageBase.AddDate(-1, 0, 0), usageBase.AddDate(0, 0, 1))
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		got[row.Subscription] += row.Requests
		if row.Requests == 7 && (row.InputTokens != 70 || row.OutputTokens != 1 || row.CacheReadTokens != 2 || row.CacheWriteTokens != 3 || row.CostMicroUSD != 4) {
			t.Errorf("daily sum = %+v", row)
		}
	}
	if got["claude"] != 1 || got["claude:work"] != 8 || got["codex"] != 22 || got["opencode"] != 2 || got[""] != 6 {
		t.Fatalf("requests by subscription = %v", got)
	}
}

func TestAShareIsNeverOfAMoveWhoseRequestsWerePruned(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := newTestStore(t)
	usageExecution(t, s, Execution{ID: "ex", AgentKind: "claude-code"})
	local := usageBase.Local()
	midnight := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.Local)
	meter := func(name string, at time.Time, percent float64) {
		t.Helper()
		if err := s.RecordUsageMeters(ctx, "claude", at, []UsageMeterReading{{Meter: name, Percent: percent}}); err != nil {
			t.Fatal(err)
		}
	}
	points := func() float64 {
		t.Helper()
		shares, err := s.UsageShares(ctx, midnight, midnight.Add(24*time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		sum := 0.0
		for _, share := range shares {
			sum += share.Points
		}
		return sum
	}
	meter("weekly", midnight.Add(-2*time.Hour), 10)
	meter("five_hour", midnight.Add(-2*time.Hour), 1)
	recordUsage(t, s, usageEvent("ex", "before", midnight.Add(-time.Hour), 100, 0), usageEvent("ex", "after", midnight.Add(time.Hour), 100, 0))
	meter("weekly", midnight.Add(2*time.Hour), 20)
	if got := points(); got != 5 {
		t.Fatalf("before pruning: %g points", got)
	}
	if err := s.PruneUsage(ctx, midnight.Add(time.Hour), midnight.AddDate(-1, 0, 0)); err != nil {
		t.Fatal(err)
	}
	if got := points(); got != 0 {
		t.Errorf("after pruning: %g points, of a move whose other request is gone", got)
	}
	// A rise since counts; one whose time reaches into what was pruned does
	// not, though it was read after.
	recordUsage(t, s, usageEvent("ex", "later", midnight.Add(3*time.Hour), 100, 0))
	meter("weekly", midnight.Add(4*time.Hour), 23)
	meter("five_hour", midnight.Add(4*time.Hour), 9)
	if got := points(); got != 3 {
		t.Errorf("a new rise: %g points, want 3", got)
	}
}
