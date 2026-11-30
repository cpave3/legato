package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/manticore"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/storetest"
)

// fakeManticore serves the requests a test sets, and counts its reads.
type fakeManticore struct {
	requests []manticore.Request
	err      error
	reads    int
}

func (f *fakeManticore) Requests(_ context.Context, from, to time.Time) ([]manticore.Request, error) {
	f.reads++
	var out []manticore.Request
	for _, r := range f.requests {
		if !r.At.Before(from) && !r.At.After(to) {
			out = append(out, r)
		}
	}
	return out, f.err
}

type upstreamFixture struct {
	t       *testing.T
	db      *store.Store
	now     time.Time
	source  *fakeManticore
	capture *TokenUsageCapture
	n       int
}

func newUpstreamFixture(t *testing.T) *upstreamFixture {
	t.Helper()
	f := &upstreamFixture{t: t, db: storetest.New(t), now: reportDay, source: &fakeManticore{}}
	f.capture = NewTokenUsageCapture(TokenUsageCaptureOptions{Store: f.db, Price: config.UsageConfig{}.Price, Upstreams: f.source, Now: func() time.Time { return f.now }})
	if err := f.db.AddUsageSpan(context.Background(), store.UsageSpan{ExecutionID: "ex", StartedAt: reportDay.Add(-time.Hour), Tool: "chimera"}); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *upstreamFixture) use(model string, ago time.Duration, input, cached, output int64) {
	f.t.Helper()
	f.n++
	if err := f.db.RecordUsageEvents(context.Background(), []store.UsageEvent{{ExecutionID: "ex", At: f.now.Add(-ago), Tool: "chimera", Model: model,
		RequestID: string(rune('a' + f.n)), InputTokens: input, CacheReadTokens: cached, OutputTokens: output}}); err != nil {
		f.t.Fatal(err)
	}
}

func (f *upstreamFixture) tokens() map[string]int64 {
	f.t.Helper()
	if err := f.capture.Read(context.Background()); err != nil {
		f.t.Fatal(err)
	}
	report, err := NewTokenUsageReports(f.db).Report(context.Background(), UsageQuery{From: reportDay.AddDate(0, 0, -2), To: reportDay.AddDate(0, 0, 2), GroupBy: UsageBySubscription})
	if err != nil {
		f.t.Fatal(err)
	}
	got := map[string]int64{}
	for _, row := range report.Rows {
		got[row.Label] = row.Tokens
	}
	return got
}

func TestARequestThroughManticoreIsItsUpstreamsSubscription(t *testing.T) {
	t.Parallel()
	f := newUpstreamFixture(t)
	served := func(model, upstream string, ago time.Duration, prompt, completion int64) {
		f.source.requests = append(f.source.requests, manticore.Request{At: f.now.Add(-ago), Model: model, Upstream: upstream, PromptTokens: prompt, CompletionTokens: completion})
	}
	// One model two upstreams served at once: the tokens tell them apart.
	f.use("manticore/gpt", time.Minute, 100, 0, 10)
	f.use("manticore/gpt", time.Minute, 2000, 0, 20)
	served("gpt", "codex", 80*time.Second, 100, 10)
	served("gpt", "opencode-go", 60*time.Second, 2000, 20)
	f.use("manticore/glm-5.3-flash", 2*time.Minute, 10, 30, 1)
	served("glm-5.3-flash", "synthetic", 2*time.Minute, 0, 0)
	f.use("manticore/astra", time.Minute, 7, 0, 0)
	served("astra", "codex", 20*time.Minute, 7, 0) // too long before to be it
	f.use("local/qwen", time.Minute, 3, 0, 0)

	got := f.tokens()
	want := map[string]int64{"Codex": 110, "OpenCode Go": 2020, "synthetic (Manticore)": 41, "Unknown subscription": 10}
	if len(got) != len(want) {
		t.Errorf("tokens = %v", got)
	}
	for name, tokens := range want {
		if got[name] != tokens {
			t.Errorf("%s = %d, want %d", name, got[name], tokens)
		}
	}
}

func TestManticoreIsAskedAgainForAWhileOnly(t *testing.T) {
	t.Parallel()
	f := newUpstreamFixture(t)
	f.source.err = errors.New("unreachable")
	f.use("manticore/gpt", 0, 5, 0, 0)
	if got := f.tokens(); got["Unknown subscription"] != 5 {
		t.Fatalf("tokens = %v", got)
	}
	f.tokens()
	if f.source.reads != 1 {
		t.Errorf("asked %d times in the same minute", f.source.reads)
	}
	f.now = f.now.Add(2 * time.Minute)
	f.source.err, f.source.requests = nil, []manticore.Request{{At: reportDay, Model: "gpt", Upstream: "Codex", PromptTokens: 5}}
	if got := f.tokens(); got["Codex"] != 5 {
		t.Fatalf("tokens = %v, after Manticore answered", got)
	}
	f.use("manticore/gpt", 0, 9, 0, 0)
	f.source.requests = nil
	for range 40 {
		f.now = f.now.Add(time.Minute)
		f.tokens()
	}
	reads := f.source.reads
	f.now = f.now.Add(time.Minute)
	f.tokens()
	if f.source.reads != reads {
		t.Error("a request Manticore does not know of is asked for forever")
	}
}

// An outage of Manticore's, at the start or later, loses no request: once it
// answers it is asked about all that came since it last did.
func TestManticoreIsAskedAboutWhatAnOutageHid(t *testing.T) {
	t.Parallel()
	f := newUpstreamFixture(t)
	served := func(at time.Time, tokens int64) {
		f.source.requests = append(f.source.requests, manticore.Request{At: at, Model: "gpt", Upstream: "codex", PromptTokens: tokens})
	}
	outage := func(wait time.Duration) {
		t.Helper()
		f.source.err = errors.New("unreachable")
		f.tokens()
		f.now = f.now.Add(wait)
		f.source.err = nil
	}
	f.use("manticore/gpt", time.Hour, 5, 0, 0)
	served(f.now.Add(-time.Hour), 5)
	outage(2 * time.Minute)
	if got := f.tokens(); got["Codex"] != 5 {
		t.Fatalf("tokens = %v, after an outage at the start", got)
	}
	f.now = f.now.Add(2 * time.Minute)
	f.use("manticore/gpt", 0, 9, 0, 0)
	served(f.now, 9)
	outage(time.Hour)
	if got := f.tokens(); got["Codex"] != 14 {
		t.Fatalf("tokens = %v, after an hour's outage", got)
	}
}
