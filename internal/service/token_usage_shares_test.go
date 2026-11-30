package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/storetest"
)

// shareFixture is agents' usage beside the readings of the subscriptions'
// meters, as the poller reads them.
type shareFixture struct {
	*usageReports
	now     time.Time
	readers map[string]*fakeUsageReader
	meters  *SubscriptionUsageService
}

func newShareFixture(t *testing.T) *shareFixture {
	t.Helper()
	f := &shareFixture{usageReports: &usageReports{t: t, db: storetest.New(t)}, now: reportDay, readers: map[string]*fakeUsageReader{}}
	var readers []SubscriptionUsageReader
	for _, provider := range []string{"claude", "claude:work", "codex"} {
		f.readers[provider] = &fakeUsageReader{provider: provider}
		readers = append(readers, f.readers[provider])
	}
	f.meters = NewSubscriptionUsageService(SubscriptionUsageOptions{Store: f.db, Readers: readers, Now: func() time.Time { return f.now }})
	return f
}

// read polls the meters at a minute, each subscription's 5-hour and weekly.
func (f *shareFixture) read(minute int, percents map[string][2]float64) {
	f.t.Helper()
	f.now = reportDay.Add(time.Duration(minute) * time.Minute)
	for provider, reader := range f.readers {
		p := percents[provider]
		reader.set(ProviderUsage{Windows: []UsageWindow{
			{Meter: UsageMeterFiveHour, UsedPercent: p[0], ResetsAt: reportDay.Add(4 * time.Hour)},
			{Meter: UsageMeterWeekly, UsedPercent: p[1], ResetsAt: reportDay.AddDate(0, 0, 4)}}}, nil)
	}
	f.meters.Poll(context.Background())
}

func (f *shareFixture) use(minute int, weight int64, span store.UsageSpan, model string) {
	f.t.Helper()
	f.usageReports.use(span, weight, reportDay.Add(time.Duration(minute)*time.Minute), model)
}

// shareWords are the subscriptions of totals with what was used of each.
func shareWords(totals UsageTotals) string {
	var parts []string
	for _, sub := range totals.Subscriptions {
		words := fmt.Sprintf("%s %d", sub.Name, sub.Tokens)
		for _, w := range sub.Windows {
			words += fmt.Sprintf(" %s:%.4g", w.Meter, w.Percent)
		}
		parts = append(parts, words)
	}
	return strings.Join(parts, ", ")
}

func newSharedUsage(t *testing.T) *shareFixture {
	t.Helper()
	f := newShareFixture(t)
	work := store.UsageSpan{Role: "author", Tool: "claude-code", Account: "work", RunID: "wr-1", Workflow: "deliver", StepPath: "build"}
	personal := store.UsageSpan{Role: "reeve", Tool: "claude-code"}
	other := work
	other.RunID = "wr-2"
	f.read(0, map[string][2]float64{"claude": {1, 1}, "claude:work": {10, 50}, "codex": {0, 20}})
	f.use(2, 3, work, "claude-opus-5-5")
	f.use(3, 1, other, "claude-opus-5-5")
	f.use(4, 2, personal, "claude-opus-5-5")
	f.use(4, 5, store.UsageSpan{Role: "reviewer", Tool: "chimera", RunID: "wr-1", Workflow: "deliver", StepPath: "review"}, "codex/gpt")
	f.use(4, 7, store.UsageSpan{Role: "reviewer", Tool: "chimera", RunID: "wr-1", Workflow: "deliver", StepPath: "review"}, "manticore/gpt")
	f.read(6, map[string][2]float64{"claude": {1, 1}, "claude:work": {18, 54}, "codex": {0, 21}})
	return f
}

func TestAReportSaysWhatEachCutUsedOfEachSubscription(t *testing.T) {
	t.Parallel()
	f := newSharedUsage(t)
	rows := map[string]string{}
	for _, row := range f.report(UsageByRun).Rows {
		rows[row.Key] = shareWords(row.UsageTotals)
	}
	want := map[string]string{
		// 3 of the 4 Work requests' weight; Codex's 5-hour window did not move.
		"wr-1": "Unknown subscription 700, Codex 500 weekly:1, Claude · work 300 five_hour:6 weekly:3",
		"wr-2": "Claude · work 100 five_hour:2 weekly:1",
		// The personal meters did not move, so nothing is said of them.
		"": "Claude 200",
	}
	for key, words := range want {
		if rows[key] != words {
			t.Errorf("run %q: %s, want %s", key, rows[key], words)
		}
	}
	report := f.report(UsageBySubscription)
	if got := weights(report.Rows); got != "=7 codex=5 claude:work=4 claude=2" {
		t.Errorf("by subscription: %s", got)
	}
	if got := shareWords(f.report(UsageByRole, filter(UsageBySubscription, "claude:work")).Totals); got != "Claude · work 400 five_hour:8 weekly:4" {
		t.Errorf("one subscription's: %s", got)
	}
	if got := f.report(UsageByRole, filter(UsageBySubscription, "none")).Totals.Tokens; got != 700 {
		t.Errorf("unknown = %d tokens", got)
	}
	// A run on its own is measured against everything that shared the rise.
	if got := shareWords(f.report(UsageByStep, filter(UsageByRun, "wr-2")).Totals); got != "Claude · work 100 five_hour:2 weekly:1" {
		t.Errorf("wr-2 alone: %s", got)
	}
}

func TestASubscriptionIsNamedAsItsAccountIs(t *testing.T) {
	t.Parallel()
	f := newSharedUsage(t)
	report, err := NewTokenUsageReports(f.db, config.ClaudeAccount{Name: "work", Label: "Work"}).Report(context.Background(),
		UsageQuery{From: reportMidnight, To: reportMidnight.AddDate(0, 0, 1), GroupBy: UsageBySubscription, Filter: map[string][]string{UsageBySubscription: {"claude:work"}}})
	if err != nil || len(report.Rows) != 1 || report.Rows[0].Label != "Claude · Work" || report.Totals.Subscriptions[0].Name != "Claude · Work" {
		t.Fatalf("%v: %+v", err, report)
	}
}

func TestAReportHasNoDollarsUnlessAsked(t *testing.T) {
	t.Parallel()
	f := newUsageReports(t)
	data, err := json.Marshal(f.report(UsageByModel))
	if err != nil {
		t.Fatal(err)
	}
	for _, word := range []string{"usd", "cost", "price"} {
		if strings.Contains(string(data), word) {
			t.Errorf("the report says %q: %s", word, data)
		}
	}
	// Asked for, it is only where every request has a price: never a sum
	// that leaves some out.
	event := store.UsageEvent{ExecutionID: "ex-unpriced", At: reportDay, Tool: "chimera", Model: "manticore/gpt", RequestID: "unpriced", InputTokens: 1}
	if err := f.db.RecordUsageEvents(context.Background(), []store.UsageEvent{event}); err != nil {
		t.Fatal(err)
	}
	report := f.report(UsageByModel, func(q *UsageQuery) { q.APIEquivalent = true })
	if report.Totals.APIEquivalentUSD != nil {
		t.Errorf("a total with an unpriced request = %v", *report.Totals.APIEquivalentUSD)
	}
	for _, row := range report.Rows {
		switch priced := row.Key != "manticore/gpt"; {
		case priced != (row.APIEquivalentUSD != nil):
			t.Errorf("%s: %v", row.Key, row.APIEquivalentUSD)
		case row.Key == "claude-opus-5-5" && *row.APIEquivalentUSD != 7:
			t.Errorf("%s = %g", row.Key, *row.APIEquivalentUSD)
		}
	}
}
