package service

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
	"github.com/cpave3/legato/internal/storetest"
)

// Eval budgets (LEG-920, spec LEG-905 § Budgets): trials and tokens per
// local day and week, and meter_ceiling, checked before each shadow (and
// each pure cell and judgement). A shadow over budget is skipped at once;
// work that can wait stays pending until the next local day and expires
// after 7 days. --over-budget lifts only the eval's token and trial caps.

// budgetZone is the operator's zone in these tests: not UTC, so a local day
// is not a UTC one.
var budgetZone = time.FixedZone("UTC-8", -8*60*60)

// budgetClock is a clock the tests move.
type budgetClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *budgetClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *budgetClock) set(at time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = at
}

// nextLocalMidnight is the start of the local day after at's.
func nextLocalMidnight(at time.Time) time.Time {
	local := at.In(budgetZone)
	return time.Date(local.Year(), local.Month(), local.Day()+1, 0, 0, 0, 0, budgetZone)
}

// fakeQuota is the shared quota as tests seed it: each draw's meters.
type fakeQuota struct {
	mu     sync.Mutex
	meters map[EvalDraw][]EvalMeter
	err    error
	asked  []EvalDraw
}

func (q *fakeQuota) Meters(_ context.Context, draw EvalDraw) ([]EvalMeter, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.asked = append(q.asked, draw)
	return q.meters[draw], q.err
}

func (q *fakeQuota) set(draw EvalDraw, meters ...EvalMeter) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.meters == nil {
		q.meters = map[EvalDraw][]EvalMeter{}
	}
	q.meters[draw] = meters
}

const budgetShadowEval = `name: morning
kind: live
subject: { workflow: morning, step: post }
mode: shadow
variants: [{ name: baseline }, { name: fallback, profile: Fallback }]
budget: BUDGET
scorers:
  - { name: posted, kind: check, at: run, type: pass, check: { field: "steps.post.effects[0].payload.text", empty: false } }
`

type budgetShadowFixture struct {
	*shadowStartFixture
	budgets *EvalBudgets
	clock   *budgetClock
	quota   *fakeQuota
}

func newBudgetShadowFixture(t *testing.T, budget string) *budgetShadowFixture {
	t.Helper()
	b := &budgetShadowFixture{clock: &budgetClock{now: time.Now()}, quota: &fakeQuota{}}
	b.shadowStartFixture = newShadowStartFixtureWith(t, true, func(f *shadowStartFixture) []EvalTrialCheck {
		b.budgets = NewEvalBudgets(f.db, EvalBudgetOptions{Quota: b.quota, Location: budgetZone, Now: b.clock.Now})
		return []EvalTrialCheck{b.budgets.ShadowCheck()}
	})
	b.writeEval(t, strings.Replace(budgetShadowEval, "BUDGET", budget, 1))
	return b
}

// latest is the newest trial.
func (f *budgetShadowFixture) latest(t *testing.T) store.EvalTrial {
	t.Helper()
	trials := f.trials(t)
	if len(trials) == 0 {
		t.Fatal("no trial was made")
	}
	return trials[0]
}

// spend records tokens of a trial's run, at a time.
func (f *budgetShadowFixture) spend(t *testing.T, trial store.EvalTrial, tokens int64, at time.Time) {
	t.Helper()
	ctx := context.Background()
	execution := "ex-" + trial.ID
	if err := f.db.AddUsageSpan(ctx, store.UsageSpan{ExecutionID: execution, StartedAt: at.Add(-time.Minute), RunID: *trial.RunID, Tool: "claude-code"}); err != nil {
		t.Fatal(err)
	}
	if err := f.db.RecordUsageEvents(ctx, []store.UsageEvent{{ExecutionID: execution, At: at, Tool: "claude-code", Model: "m",
		RequestID: execution + at.String(), InputTokens: tokens / 2, OutputTokens: tokens - tokens/2}}); err != nil {
		t.Fatal(err)
	}
}

// AC 23: a shadow is skipped with its reason when the eval's trials for the
// local day are spent, and starts again the next local day.
func TestAShadowIsSkippedOnceTheDaysTrialsAreSpent(t *testing.T) {
	t.Parallel()
	f := newBudgetShadowFixture(t, "{ trials_per_day: 1 }")
	ctx := context.Background()
	at := time.Date(2026, 11, 23, 9, 0, 0, 0, time.UTC)

	f.due(t, at)
	f.shadows.StartPending(ctx)
	if first := f.latest(t); first.Status != store.EvalTrialApplied {
		t.Fatalf("first trial = %s %q, want applied", first.Status, first.Reason)
	}
	f.due(t, at.Add(time.Hour))
	second := f.latest(t)
	if second.Status != store.EvalTrialSkipped || !strings.HasPrefix(second.Reason, EvalBudgetSpent+": trials_per_day") {
		t.Fatalf("second trial = %s %q, want skipped on trials_per_day", second.Status, second.Reason)
	}

	f.clock.set(nextLocalMidnight(time.Now()).Add(time.Hour))
	f.due(t, at.Add(24*time.Hour))
	if third := f.latest(t); third.Status != store.EvalTrialPending || third.Reason != "" {
		t.Fatalf("next day's trial = %s %q, want pending", third.Status, third.Reason)
	}
}

// AC 23: the tokens of the eval's trial runs count against tokens_per_day,
// by the operator's local day; the week counts the last 7 local days.
func TestAShadowIsSkippedOnceTheEvalsTokensAreSpent(t *testing.T) {
	t.Parallel()
	f := newBudgetShadowFixture(t, "{ tokens_per_day: 1000, tokens_per_week: 1500 }")
	ctx := context.Background()
	at := time.Date(2026, 11, 23, 9, 0, 0, 0, time.UTC)
	// Late on a local day that is already the next UTC day.
	day := time.Date(2026, 11, 23, 22, 0, 0, 0, budgetZone)
	f.clock.set(day)

	f.due(t, at)
	f.shadows.StartPending(ctx)
	first := f.latest(t)
	f.spend(t, first, 999, day.Add(-time.Hour))
	f.due(t, at.Add(time.Hour))
	if second := f.latest(t); second.Status != store.EvalTrialPending {
		t.Fatalf("under the cap, trial = %s %q, want pending", second.Status, second.Reason)
	}
	f.shadows.StartPending(ctx)
	f.spend(t, f.latest(t), 1, day.Add(-time.Minute))
	f.due(t, at.Add(2*time.Hour))
	third := f.latest(t)
	if third.Status != store.EvalTrialSkipped || !strings.HasPrefix(third.Reason, EvalBudgetSpent+": tokens_per_day") {
		t.Fatalf("at the cap, trial = %s %q, want skipped on tokens_per_day", third.Status, third.Reason)
	}

	// The next local day the day's tokens start again, but the week holds
	// the 1000 spent.
	f.clock.set(nextLocalMidnight(day).Add(time.Hour))
	f.due(t, at.Add(24*time.Hour))
	fourth := f.latest(t)
	if fourth.Status != store.EvalTrialPending {
		t.Fatalf("next day, trial = %s %q, want pending", fourth.Status, fourth.Reason)
	}
	f.shadows.StartPending(ctx)
	f.spend(t, f.latest(t), 500, nextLocalMidnight(day).Add(30*time.Minute))
	f.due(t, at.Add(25*time.Hour))
	if fifth := f.latest(t); fifth.Status != store.EvalTrialSkipped || !strings.HasPrefix(fifth.Reason, EvalBudgetSpent+": tokens_per_week") {
		t.Fatalf("over the week, trial = %s %q, want skipped on tokens_per_week", fifth.Status, fifth.Reason)
	}
}

// AC 23: a shadow is skipped while a meter its variant draws on is at or
// over meter_ceiling, or a usage rule on it is latched; a meter with no
// reading does not block, and a quota that cannot be read skips it.
func TestAShadowIsSkippedOverTheMeterCeilingOrALatchedRule(t *testing.T) {
	t.Parallel()
	draw := EvalDraw{Profile: "Fallback"}
	for _, tc := range []struct {
		name   string
		meters []EvalMeter
		err    error
		want   string
	}{
		{name: "over the ceiling", meters: []EvalMeter{{Meter: "claude.five_hour", Percent: 70, Read: true}}, want: EvalSkipMeterCeiling},
		{name: "latched", meters: []EvalMeter{{Meter: "claude.weekly", Percent: 10, Read: true, Latched: "save weekly"}}, want: EvalSkipRuleLatched},
		{name: "unread but latched", meters: []EvalMeter{{Meter: "claude.weekly", Latched: "save weekly"}}, want: EvalSkipRuleLatched},
		{name: "unread", meters: []EvalMeter{{Meter: "claude.five_hour"}}},
		{name: "under", meters: []EvalMeter{{Meter: "claude.five_hour", Percent: 69, Read: true}}},
		{name: "quota unreadable", err: errors.New("no database"), want: EvalSkipCheckFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newBudgetShadowFixture(t, "{ meter_ceiling: 70 }")
			f.quota.set(draw, tc.meters...)
			f.quota.err = tc.err
			f.due(t, time.Date(2026, 11, 23, 9, 0, 0, 0, time.UTC))
			trial := f.latest(t)
			if tc.want == "" {
				if trial.Status != store.EvalTrialPending {
					t.Fatalf("trial = %s %q, want pending", trial.Status, trial.Reason)
				}
				return
			}
			if trial.Status != store.EvalTrialSkipped || !strings.HasPrefix(trial.Reason, tc.want) {
				t.Fatalf("trial = %s %q, want skipped on %s", trial.Status, trial.Reason, tc.want)
			}
		})
	}
}

// budgetEval is an eval with a model scorer, for checks made directly.
func budgetEval(t *testing.T, budget string) *workflowengine.Eval {
	t.Helper()
	e, diagnostics := workflowengine.CheckEval("nightly.eval.yaml", []byte(`name: nightly
kind: live
subject: { workflow: morning, step: post }
variants: [{ name: baseline }, { name: thrifty, agent: codex, tier: small, account: work }]
budget: `+budget+`
scorers:
  - { name: posted, kind: check, at: run, type: pass, check: { field: "outputs.x", empty: false } }
  - { name: judged, kind: model, at: run, type: pass, rubric: "Is it good?", sees: [outputs], judge: { agent: claude-code, tier: big } }
`))
	if e == nil {
		t.Fatalf("the eval does not decode: %+v", diagnostics)
	}
	for _, d := range diagnostics {
		if d.Severity == workflowengine.SeverityError {
			t.Fatalf("the eval is invalid: %+v", d)
		}
	}
	return e
}

func newDirectBudgets(t *testing.T, opts EvalBudgetOptions) (*EvalBudgets, *budgetClock, *fakeQuota) {
	t.Helper()
	clock := &budgetClock{now: time.Date(2026, 11, 23, 22, 0, 0, 0, budgetZone)}
	quota := &fakeQuota{}
	opts.Quota, opts.Location, opts.Now = quota, budgetZone, clock.Now
	return NewEvalBudgets(storetest.New(t), opts), clock, quota
}

// --over-budget lifts the eval's token and trial caps only: never
// meter_ceiling or a latched usage rule.
func TestOverBudgetLiftsOnlyTheEvalsOwnCaps(t *testing.T) {
	t.Parallel()
	e := budgetEval(t, "{ scorer_tokens_per_day: 1000, meter_ceiling: 50 }")
	judge := EvalDraw{Agent: "claude-code"}
	var spent int64 = 1000
	budgets, _, quota := newDirectBudgets(t, EvalBudgetOptions{ScorerTokens: func(context.Context, string, time.Time, time.Time) (int64, error) { return spent, nil }})
	ctx := context.Background()
	ask := func(over bool) string {
		t.Helper()
		reason, err := budgets.Check(ctx, EvalBudgetAsk{Eval: e, Spend: EvalSpendJudgement, Draws: []EvalDraw{judge}, OverBudget: over})
		if err != nil {
			t.Fatal(err)
		}
		return reason
	}
	if reason := ask(false); !strings.HasPrefix(reason, EvalBudgetSpent+": scorer_tokens_per_day") {
		t.Fatalf("spent judge budget: reason %q", reason)
	}
	if reason := ask(true); reason != "" {
		t.Fatalf("--over-budget over the judge's tokens: reason %q, want none", reason)
	}
	quota.set(judge, EvalMeter{Meter: "claude.five_hour", Percent: 50, Read: true})
	if reason := ask(true); !strings.HasPrefix(reason, EvalSkipMeterCeiling) {
		t.Fatalf("--over-budget at the ceiling: reason %q, want meter_ceiling", reason)
	}
	quota.set(judge, EvalMeter{Meter: "claude.five_hour", Percent: 1, Read: true, Latched: "save it"})
	if reason := ask(true); !strings.HasPrefix(reason, EvalSkipRuleLatched) {
		t.Fatalf("--over-budget on a latched rule: reason %q, want usage_rule_latched", reason)
	}
	if len(quota.asked) == 0 || quota.asked[0] != judge {
		t.Fatalf("the quota was asked about %+v, want the judge's tool", quota.asked)
	}
}

// A model score over the judge budget waits pending until the next local
// day; other scorers cost nothing and are never held.
func TestAModelScoreOverBudgetWaitsForTheNextLocalDay(t *testing.T) {
	t.Parallel()
	e := budgetEval(t, "{ scorer_tokens_per_day: 1000 }")
	var dayStart time.Time
	budgets, clock, _ := newDirectBudgets(t, EvalBudgetOptions{ScorerTokens: func(_ context.Context, name string, from, _ time.Time) (int64, error) {
		dayStart = from
		if name != "nightly" {
			t.Errorf("judge tokens asked of %q", name)
		}
		if from.Before(time.Date(2026, 11, 24, 0, 0, 0, 0, budgetZone)) {
			return 1200, nil
		}
		return 0, nil
	}})
	ctx := context.Background()
	loaded := workflowengine.LoadedEval{Name: "nightly", Eval: e, Valid: true}
	req := func(scorer int) EvalScoreRequest { return EvalScoreRequest{Eval: loaded, Scorer: e.Scorers[scorer]} }

	if ok, reason := budgets.ScoreBudget(ctx, req(0), false); !ok {
		t.Fatalf("a check score was held: %q", reason)
	}
	ok, reason := budgets.ScoreBudget(ctx, req(1), false)
	if ok || !IsEvalBudgetWait(reason) {
		t.Fatalf("over the judge budget: %v %q, want held on the budget", ok, reason)
	}
	if want := time.Date(2026, 11, 23, 0, 0, 0, 0, budgetZone); !dayStart.Equal(want) {
		t.Fatalf("the day began at %s, want the local midnight %s", dayStart, want)
	}
	clock.set(time.Date(2026, 11, 24, 0, 30, 0, 0, budgetZone))
	if ok, reason := budgets.ScoreBudget(ctx, req(1), false); !ok {
		t.Fatalf("the next local day: held, %q", reason)
	}
}

// AC 40 (the mechanism): pending work waiting on a budget expires after 7
// days as skipped (budget_expired), a threshold waiting on a token capture
// as unknown (token_capture_expired); other pending work, and work pending
// for less, is left alone.
func TestBudgetWaitsExpireAfterSevenDays(t *testing.T) {
	t.Parallel()
	db := storetest.New(t)
	ctx := context.Background()
	clock := &budgetClock{now: time.Now()}
	scoring := NewEvalScoring(db, EvalScoringOptions{})
	budgets := NewEvalBudgets(db, EvalBudgetOptions{Location: budgetZone, Now: clock.Now, Work: []EvalBudgetWork{EvalTrialWaits(db), scoring}})

	put := func(run, reason string) {
		t.Helper()
		if _, err := db.PutEvalScore(ctx, store.EvalScore{RunID: run, ScorerName: "judged", ScorerDigest: "d", ScorerKind: "model", EvalName: "nightly",
			EvalDigest: "e", Status: workflowengine.ScorePending, Type: "pass", Reason: reason}); err != nil {
			t.Fatal(err)
		}
	}
	put("r-budget", EvalBudgetSpent+": scorer_tokens_per_day 1200 of 1000 tokens today")
	put("r-meter", EvalSkipMeterCeiling+": m at 90% (ceiling 80%)")
	put("r-capture", EvalAwaitingTokenCapture)
	trial := func(id, reason string, created time.Time) {
		t.Helper()
		if err := db.InsertEvalTrial(ctx, store.EvalTrial{ID: id, EvalName: "nightly", EvalJSON: "{}", EvalDigest: "e", Mode: store.TrialPure,
			Status: store.EvalTrialPending, Reason: reason, CreatedMs: created.UnixMilli()}); err != nil {
			t.Fatal(err)
		}
	}
	trial("t-old", EvalBudgetSpent+": trials_per_day 2 of 2 trials today", time.Now().Add(-time.Hour))
	trial("t-new", EvalBudgetSpent+": trials_per_day 2 of 2 trials today", time.Now().Add(time.Hour))
	trial("t-queued", "", time.Now().Add(-time.Hour))

	clock.set(time.Now().Add(6 * 24 * time.Hour))
	if err := budgets.ExpireWaits(ctx); err != nil {
		t.Fatal(err)
	}
	if score, _ := db.GetEvalScore(ctx, store.EvalScoreKey{RunID: "r-budget", ScorerName: "judged", Digest: "d"}); score.Status != workflowengine.ScorePending {
		t.Fatalf("after 6 days, the score is %s", score.Status)
	}

	// Seven days and a minute on: the scores and t-old have waited 7 days,
	// t-new an hour less.
	clock.set(time.Now().Add(7*24*time.Hour + time.Minute))
	if err := budgets.ExpireWaits(ctx); err != nil {
		t.Fatal(err)
	}
	for run, want := range map[string]string{"r-budget": workflowengine.ScoreSkipped, "r-meter": workflowengine.ScoreSkipped} {
		score, err := db.GetEvalScore(ctx, store.EvalScoreKey{RunID: run, ScorerName: "judged", Digest: "d"})
		if err != nil {
			t.Fatal(err)
		}
		if score.Status != want || (want == workflowengine.ScoreSkipped && score.Reason != EvalBudgetExpired) {
			t.Errorf("score of %s = %s %q, want %s", run, score.Status, score.Reason, want)
		}
	}
	// A threshold no token capture ever came for is unknown, never a fail,
	// so a re-score with --retry-errors may score it later.
	if score, err := db.GetEvalScore(ctx, store.EvalScoreKey{RunID: "r-capture", ScorerName: "judged", Digest: "d"}); err != nil ||
		score.Status != workflowengine.ScoreUnknown || score.Pass != nil || !strings.HasPrefix(score.Reason, EvalTokenCaptureExpired) {
		t.Errorf("score of r-capture = %+v, %v; want unknown (%s)", score, err, EvalTokenCaptureExpired)
	}
	for id, want := range map[string]string{"t-old": store.EvalTrialSkipped, "t-new": store.EvalTrialPending, "t-queued": store.EvalTrialPending} {
		got, err := db.GetEvalTrial(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if got.Status != want || (want == store.EvalTrialSkipped && got.Reason != EvalBudgetExpired) {
			t.Errorf("trial %s = %s %q, want %s", id, got.Status, got.Reason, want)
		}
	}
}

// The quota reads the kept readings and the usage policy, never a
// provider: a draw's meters are its subscription's, each with its reading
// and the latched rule on it.
func TestTheUsageQuotaReadsKeptReadingsAndLatchedRules(t *testing.T) {
	t.Parallel()
	asOf := time.Date(2026, 11, 23, 9, 0, 0, 0, time.UTC)
	order := 1
	rule := config.UsageRule{Name: "save weekly", Order: &order, Meter: "claude.weekly", AtLeast: 60, Profile: "Fallback"}
	cfg := config.UsageConfig{Profiles: []config.UsageProfile{{Name: "Fallback", Agent: "codex"}}, Rules: []config.UsageRule{rule}}
	quota := NewUsageQuota(UsageQuotaOptions{
		Config: func(context.Context) (config.UsageConfig, error) { return cfg, nil },
		Readings: func(context.Context) (SubscriptionUsage, error) {
			return SubscriptionUsage{Providers: []ProviderUsage{
				{Provider: "claude", State: UsageOK, AsOf: &asOf, Windows: []UsageWindow{{Meter: "five_hour", UsedPercent: 42}, {Meter: "weekly", UsedPercent: 61}}},
				{Provider: "codex", State: UsageUnavailable, Reason: UsageReasonNotRead},
			}}, nil
		},
		Policy: func(context.Context) (*UsagePolicySnapshot, error) {
			return &UsagePolicySnapshot{Active: UsageProfileState{Latch: UsageRuleLatch{Rule: usageRuleIdentity(rule)}}}, nil
		},
		DefaultAgent: func(context.Context) string { return "claude-code" },
	})
	ctx := context.Background()
	meters, err := quota.Meters(ctx, EvalDraw{})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]EvalMeter{
		"claude.five_hour":     {Meter: "claude.five_hour", Percent: 42, Read: true},
		"claude.weekly":        {Meter: "claude.weekly", Percent: 61, Read: true, Latched: "save weekly"},
		"claude.weekly_opus":   {Meter: "claude.weekly_opus"},
		"claude.weekly_sonnet": {Meter: "claude.weekly_sonnet"},
	}
	if len(meters) != len(want) {
		t.Fatalf("meters = %+v", meters)
	}
	for _, m := range meters {
		if want[m.Meter] != m {
			t.Errorf("meter %+v, want %+v", m, want[m.Meter])
		}
	}
	// A profile's tool draws on its subscription, here never read.
	meters, err = quota.Meters(ctx, EvalDraw{Profile: "fallback"})
	if err != nil {
		t.Fatal(err)
	}
	if len(meters) != 2 || meters[0].Meter != "codex.five_hour" || meters[0].Read {
		t.Fatalf("a profile's meters = %+v", meters)
	}
	// A tool whose subscription only its model would tell draws on none.
	if meters, err := quota.Meters(ctx, EvalDraw{Agent: "chimera"}); err != nil || len(meters) != 0 {
		t.Fatalf("an unknown subscription's meters = %+v, %v", meters, err)
	}
}

// Load warns when meter_ceiling is not below a usage rule's threshold on
// the meters: the rule would switch the operator's work first.
func TestMeterCeilingAtOrAboveAUsageRuleWarnsOnLoad(t *testing.T) {
	t.Parallel()
	order := 1
	cfg := &config.Config{Usage: config.UsageConfig{Rules: []config.UsageRule{{Name: "save weekly", Order: &order, Meter: "claude.weekly", AtLeast: 75, Profile: "P"}}}}
	check := MeterCeilingCheck(func() (*config.Config, error) { return cfg, nil })
	for budget, warns := range map[string]bool{"{ meter_ceiling: 70 }": false, "{ meter_ceiling: 75 }": true, "{ trials_per_day: 1 }": true} {
		diagnostics := check(budgetEval(t, budget))
		if got := len(diagnostics) > 0; got != warns {
			t.Errorf("%s: diagnostics %+v, want warning %v", budget, diagnostics, warns)
		}
		for _, d := range diagnostics {
			if d.Severity != workflowengine.SeverityWarning || !strings.Contains(d.Message, "save weekly") {
				t.Errorf("%s: %+v, want a warning naming the rule", budget, d)
			}
		}
	}
}

// A shadow pass of several review parts starts as many trials at once
// (LEG-1100): trials_per_day must have room for every part, less those
// the eval's count holds already (the shadow pass's own row).
func TestTrialsPerDayMustHaveRoomForEveryPart(t *testing.T) {
	t.Parallel()
	e := budgetEval(t, "{ trials_per_day: 3 }")
	budgets, _, _ := newDirectBudgets(t, EvalBudgetOptions{})
	ctx := context.Background()
	for _, c := range []struct {
		trials, held int
		spent        bool
	}{{0, 0, false}, {3, 0, false}, {4, 0, true}, {4, 1, false}, {5, 1, true}} {
		reason, err := budgets.Check(ctx, EvalBudgetAsk{Eval: e, Spend: EvalSpendTrial, Trials: c.trials, Held: c.held})
		if err != nil {
			t.Fatal(err)
		}
		if spent := strings.HasPrefix(reason, EvalBudgetSpent+": trials_per_day"); spent != c.spent {
			t.Errorf("%d trials, %d held: reason %q, want spent %v", c.trials, c.held, reason, c.spent)
		}
	}
}
