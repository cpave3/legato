package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// Eval budgets (LEG-920, spec LEG-905 § Budgets). Per eval: trials_per_day,
// tokens_per_day, tokens_per_week (the last 7 local days), meter_ceiling
// (default 80) and scorer_tokens_per_day, in tokens and trials only, by the
// operator's local days. The budget is checked before each shadow (and each
// pure cell, LEG-927, and judgement, LEG-932); a running trial is never
// stopped, so late tokens may overshoot by one trial.
//
// meter_ceiling holds back a trial while a meter its variant draws on is at
// or above the ceiling, or a usage rule on that meter is latched; a meter
// with no reading does not block. --over-budget lifts the eval's token and
// trial caps only: never meter_ceiling or a latched rule, which protect the
// operator's shared quota.
//
// A shadow over budget is skipped at once (it cannot wait). Work that can
// wait (pure cells, model scores) stays pending with the reason and is
// asked again; the caps are per local day, so it goes on the next local day
// at the latest. After EvalBudgetExpiry pending it is skipped
// (budget_expired) by ExpireWaits.
//
// The operator's settings (EvalBudgetOptions.Settings, read on each check)
// sit over every eval's: evals.budgets off lifts every eval's own caps and
// the global caps; evals.trials_per_day and evals.tokens_per_day cap every
// eval's trials together, on top of each eval's own, and --over-budget does
// not lift them. A pure cell made with --over-budget, or released with
// `legato eval release`, carries OverBudget on its row. Neither ever lifts
// meter_ceiling or a latched rule.

// Why eval work is held by its budget: a reason is one of these codes, or
// one followed by ": " and the details.
const (
	// EvalBudgetSpent: one of the eval's own caps (trials, tokens, judge
	// tokens) is spent. --over-budget lifts it.
	EvalBudgetSpent = "budget"
	// EvalSkipMeterCeiling: a meter the work draws on is at or above the
	// eval's meter_ceiling. Never lifted.
	EvalSkipMeterCeiling = "meter_ceiling"
	// EvalSkipRuleLatched: a usage rule on a meter the work draws on is
	// latched. Never lifted.
	EvalSkipRuleLatched = "usage_rule_latched"
	// EvalBudgetExpired: work waited on its budget for EvalBudgetExpiry.
	EvalBudgetExpired = "budget_expired"
	// EvalTokenCaptureExpired: a threshold waited EvalBudgetExpiry for a
	// token usage capture pass that never came: unknown, never a fail.
	EvalTokenCaptureExpired = "token_capture_expired"
)

// EvalBudgetExpiry is how long work waits pending on its budget before it
// is skipped (budget_expired).
const EvalBudgetExpiry = 7 * 24 * time.Hour

// EvalBudgetSweepEvery is how often the expiry sweep runs.
const EvalBudgetSweepEvery = time.Hour

// evalBudgetWaits are the reason codes of work waiting on its budget.
var evalBudgetWaits = []string{EvalBudgetSpent, EvalSkipMeterCeiling, EvalSkipRuleLatched}

// IsEvalBudgetWait says a pending reason is a budget's: the work goes on
// when the budget allows, and expires after EvalBudgetExpiry.
func IsEvalBudgetWait(reason string) bool {
	code, _, _ := strings.Cut(reason, ":")
	return slices.Contains(evalBudgetWaits, code)
}

// EvalDraw is an agent selection eval work draws on: its agent tool (""
// for the new-work default), account and usage profile (which names the
// tool and account in place of them).
type EvalDraw struct {
	Agent   string `json:"agent,omitempty"`
	Account string `json:"account,omitempty"`
	Profile string `json:"profile,omitempty"`
}

// EvalMeter is one meter a draw draws on: its qualified name, its kept
// reading (Read false when there is none) and the name of the usage rule on
// it that is latched, "" for none.
type EvalMeter struct {
	Meter   string  `json:"meter"`
	Percent float64 `json:"percent"`
	Read    bool    `json:"read"`
	Latched string  `json:"latched,omitempty"`
}

// EvalQuota is what budgets read of the operator's shared quota: the
// subscription usage readings and the usage policy, never a provider.
// UsageQuota is the service's; tests give a fake.
type EvalQuota interface {
	Meters(ctx context.Context, draw EvalDraw) ([]EvalMeter, error)
}

// What eval work spends.
const (
	// EvalSpendTrial is a trial's run: trials and tokens.
	EvalSpendTrial = "trial"
	// EvalSpendJudgement is a model scorer's judgement: judge tokens.
	EvalSpendJudgement = "judgement"
)

// EvalBudgetAsk is one piece of eval work about to start: its eval (the
// snapshot it runs under), what it spends, the agent selections it draws
// on, and whether --over-budget lifts the eval's own caps.
type EvalBudgetAsk struct {
	Eval       *workflowengine.Eval
	Spend      string
	Draws      []EvalDraw
	OverBudget bool
	// Trials is how many trials the work starts at once (0 is one), of
	// which Held are counted in the eval's use already: a shadow pass of
	// several review parts, whose own row counts (LEG-1100). trials_per_day
	// must have room for them all.
	Trials, Held int
}

// EvalBudgetWork is a kind of eval work that waits pending on a budget:
// trials (pure cells) and scores (judgements). Expire skips what has waited
// since before a time, with EvalBudgetExpired.
type EvalBudgetWork interface {
	ExpireBudgetWaits(ctx context.Context, before time.Time) error
}

// EvalBudgetOptions are what budgets read.
type EvalBudgetOptions struct {
	// Quota is the shared quota; nil knows no meter (none blocks).
	Quota EvalQuota
	// ScorerTokens are the tokens an eval's judges spent in [from, to):
	// role scorer spans (LEG-932 sets it). Nil counts none.
	ScorerTokens func(ctx context.Context, evalName string, from, to time.Time) (int64, error)
	// Work are the kinds of waiting work ExpireWaits expires.
	Work []EvalBudgetWork
	// Settings are the operator's evals.* settings (evals.budgets and the
	// global caps), read on each check; nil enforces every eval's own caps
	// with no global caps.
	Settings func(ctx context.Context) config.EvalsConfig
	// Location is the operator's zone, whose days the caps count; time.Local
	// when nil.
	Location *time.Location
	Now      func() time.Time
}

// EvalBudgets checks eval work against its eval's budget and the shared
// quota, and expires work that waited too long.
type EvalBudgets struct {
	db   *store.Store
	opts EvalBudgetOptions
}

// NewEvalBudgets makes the budget checker.
func NewEvalBudgets(db *store.Store, opts EvalBudgetOptions) *EvalBudgets {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Location == nil {
		opts.Location = time.Local
	}
	return &EvalBudgets{db: db, opts: opts}
}

// localDay is the start of the local day of at, and of the next.
func (b *EvalBudgets) localDay(at time.Time) (time.Time, time.Time) {
	local := at.In(b.opts.Location)
	start := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, b.opts.Location)
	return start, time.Date(local.Year(), local.Month(), local.Day()+1, 0, 0, 0, 0, b.opts.Location)
}

// EvalBudgetUse is what an eval spent of its budget: trials and tokens
// today, tokens in the last 7 local days, and judge tokens today.
type EvalBudgetUse struct {
	TrialsToday       int   `json:"trials_today"`
	TokensToday       int64 `json:"tokens_today"`
	TokensWeek        int64 `json:"tokens_week"`
	ScorerTokensToday int64 `json:"scorer_tokens_today"`
}

// Use is what an eval spent of its budget now.
func (b *EvalBudgets) Use(ctx context.Context, evalName string) (EvalBudgetUse, error) {
	var use EvalBudgetUse
	start, end := b.localDay(b.opts.Now())
	weekStart := time.Date(start.Year(), start.Month(), start.Day()-6, 0, 0, 0, 0, b.opts.Location)
	var err error
	if use.TrialsToday, err = b.db.EvalTrialsStartedBetween(ctx, evalName, start, end); err != nil {
		return use, err
	}
	if use.TokensToday, err = b.db.EvalTrialTokensBetween(ctx, evalName, start, end); err != nil {
		return use, err
	}
	if use.TokensWeek, err = b.db.EvalTrialTokensBetween(ctx, evalName, weekStart, end); err != nil {
		return use, err
	}
	if b.opts.ScorerTokens != nil {
		if use.ScorerTokensToday, err = b.opts.ScorerTokens(ctx, evalName, start, end); err != nil {
			return use, err
		}
	}
	return use, nil
}

// Check says whether eval work may start now: "" when it may, else the
// reason (IsEvalBudgetWait). An error says the budget could not be read:
// the caller holds the work (it fails closed). The meters are checked
// first, whatever the settings; then, unless evals.budgets is off, the
// eval's own caps (unless ask.OverBudget) and the global caps.
func (b *EvalBudgets) Check(ctx context.Context, ask EvalBudgetAsk) (string, error) {
	if ask.Eval == nil {
		return "", errors.New("no eval to check the budget of")
	}
	budget := ask.Eval.Budget
	if reason, err := b.meters(ctx, budget.Ceiling(), ask.Draws); reason != "" || err != nil {
		return reason, err
	}
	var settings config.EvalsConfig
	if b.opts.Settings != nil {
		settings = b.opts.Settings(ctx)
	}
	if settings.BudgetsOff() {
		return "", nil
	}
	if budget != nil && !ask.OverBudget {
		if reason, err := b.ownCaps(ctx, ask, budget); reason != "" || err != nil {
			return reason, err
		}
	}
	if ask.Spend == EvalSpendJudgement {
		return "", nil
	}
	return b.globalCaps(ctx, ask, settings)
}

func budgetSpent(cap string, used, limit int64, unit string) string {
	return fmt.Sprintf("%s: %s %d of %d %s", EvalBudgetSpent, cap, used, limit, unit)
}

// ownCaps is the reason the eval's own budget holds the work back, "" for
// none.
func (b *EvalBudgets) ownCaps(ctx context.Context, ask EvalBudgetAsk, budget *workflowengine.EvalBudget) (string, error) {
	use, err := b.Use(ctx, ask.Eval.Name)
	if err != nil {
		return "", err
	}
	switch ask.Spend {
	case EvalSpendJudgement:
		if budget.ScorerTokensPerDay > 0 && use.ScorerTokensToday >= int64(budget.ScorerTokensPerDay) {
			return budgetSpent("scorer_tokens_per_day", use.ScorerTokensToday, int64(budget.ScorerTokensPerDay), "judge tokens today"), nil
		}
	default:
		switch {
		case budget.TrialsPerDay > 0 && use.TrialsToday-ask.Held+max(ask.Trials, 1) > budget.TrialsPerDay:
			return budgetSpent("trials_per_day", int64(use.TrialsToday), int64(budget.TrialsPerDay), "trials today"), nil
		case budget.TokensPerDay > 0 && use.TokensToday >= int64(budget.TokensPerDay):
			return budgetSpent("tokens_per_day", use.TokensToday, int64(budget.TokensPerDay), "tokens today"), nil
		case budget.TokensPerWeek > 0 && use.TokensWeek >= int64(budget.TokensPerWeek):
			return budgetSpent("tokens_per_week", use.TokensWeek, int64(budget.TokensPerWeek), "tokens in the last 7 days"), nil
		}
	}
	return "", nil
}

// globalCaps is the reason evals.trials_per_day or evals.tokens_per_day
// holds a trial back, "" for none: every eval's trials of the local day
// together.
func (b *EvalBudgets) globalCaps(ctx context.Context, ask EvalBudgetAsk, settings config.EvalsConfig) (string, error) {
	if settings.TrialsPerDay <= 0 && settings.TokensPerDay <= 0 {
		return "", nil
	}
	start, end := b.localDay(b.opts.Now())
	if settings.TrialsPerDay > 0 {
		trials, err := b.db.EvalTrialsStartedBetween(ctx, "", start, end)
		if err != nil {
			return "", err
		}
		if trials-ask.Held+max(ask.Trials, 1) > settings.TrialsPerDay {
			return budgetSpent("evals.trials_per_day", int64(trials), int64(settings.TrialsPerDay), "trials of every eval today"), nil
		}
	}
	if settings.TokensPerDay > 0 {
		tokens, err := b.db.EvalTrialTokensBetween(ctx, "", start, end)
		if err != nil {
			return "", err
		}
		if tokens >= int64(settings.TokensPerDay) {
			return budgetSpent("evals.tokens_per_day", tokens, int64(settings.TokensPerDay), "tokens of every eval today"), nil
		}
	}
	return "", nil
}

// meters is the reason a meter holds the work back, "" for none: one at or
// above the ceiling, or a latched rule on one. A meter with no reading
// holds nothing back unless a rule on it is latched.
func (b *EvalBudgets) meters(ctx context.Context, ceiling int, draws []EvalDraw) (string, error) {
	if b.opts.Quota == nil {
		return "", nil
	}
	for _, draw := range draws {
		meters, err := b.opts.Quota.Meters(ctx, draw)
		if err != nil {
			return "", fmt.Errorf("reading the meters: %w", err)
		}
		for _, m := range meters {
			if m.Latched != "" {
				return fmt.Sprintf("%s: rule %q on %s", EvalSkipRuleLatched, m.Latched, m.Meter), nil
			}
			if m.Read && m.Percent >= float64(ceiling) {
				return fmt.Sprintf("%s: %s at %g%% (ceiling %d%%)", EvalSkipMeterCeiling, m.Meter, m.Percent, ceiling), nil
			}
		}
	}
	return "", nil
}

// ShadowCheck is the budget's pre-start check of a shadow trial
// (EvalShadowOptions.PreStart): its eval's caps (never lifted) and the
// meters its variant draws on. A shadow over budget is skipped at once.
func (b *EvalBudgets) ShadowCheck() EvalTrialCheck {
	return func(ctx context.Context, candidate EvalTrialCandidate) (string, error) {
		bound, err := parseRunVariant(candidate.Trial.VariantJSON)
		if err != nil {
			return "", err
		}
		var draws []EvalDraw
		if bound != nil && !bound.Variant.IsBaseline() {
			draws = append(draws, VariantDraw(bound.Variant))
		}
		return b.Check(ctx, EvalBudgetAsk{Eval: candidate.Eval.Eval, Spend: EvalSpendTrial, Draws: draws, Trials: candidate.Parts, Held: candidate.Held})
	}
}

// RotateCheck is the budget's check of a rotate trial's variant (LEG-925,
// EvalRotateOptions.Hold): rotate adds no runs, so the eval's own caps do
// not apply, nor the global caps, only the meters the variant draws on (meter_ceiling and
// latched usage rules), which force the baseline. The baseline is never
// held: it is the run as it would have run.
func (b *EvalBudgets) RotateCheck() EvalTrialCheck {
	return func(ctx context.Context, candidate EvalTrialCandidate) (string, error) {
		bound, err := parseRunVariant(candidate.Trial.VariantJSON)
		if err != nil || bound == nil || bound.Variant.IsBaseline() {
			return "", err
		}
		if candidate.Eval.Eval == nil {
			return "", errors.New("no eval to check the budget of")
		}
		return b.meters(ctx, candidate.Eval.Eval.Budget.Ceiling(), []EvalDraw{VariantDraw(bound.Variant)})
	}
}

// VariantDraw is what a variant's agents draw on.
func VariantDraw(v workflowengine.Variant) EvalDraw {
	return EvalDraw{Agent: v.Agent, Account: v.Account, Profile: v.Profile}
}

// ScoreBudget is the budget of a score (EvalScoringOptions.Budget): a
// model scorer's judgement is held back by scorer_tokens_per_day (lifted by
// --over-budget) and the judge tool's meter; other scorers spend nothing.
// A budget that cannot be read holds the judgement (fails closed).
func (b *EvalBudgets) ScoreBudget(ctx context.Context, req EvalScoreRequest, overBudget bool) (bool, string) {
	if req.Scorer.Kind != workflowengine.ScorerKindModel {
		return true, ""
	}
	var draws []EvalDraw
	if req.Scorer.Judge != nil {
		draws = append(draws, EvalDraw{Agent: req.Scorer.Judge.Agent})
	}
	reason, err := b.Check(ctx, EvalBudgetAsk{Eval: req.Eval.Eval, Spend: EvalSpendJudgement, Draws: draws, OverBudget: overBudget})
	if err != nil {
		return false, EvalSkipCheckFailed + ": " + err.Error()
	}
	return reason == "", reason
}

// ExpireWaits skips the work that has waited on its budget for
// EvalBudgetExpiry, of every kind given. It goes on past a kind that fails
// and returns the errors joined.
func (b *EvalBudgets) ExpireWaits(ctx context.Context) error {
	before := b.opts.Now().Add(-EvalBudgetExpiry)
	var errs []error
	for _, work := range b.opts.Work {
		if err := work.ExpireBudgetWaits(ctx, before); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// evalTrialWaits are the trials (pure cells) that wait on a budget.
type evalTrialWaits struct{ db *store.Store }

// EvalTrialWaits is the trials' waiting work, for ExpireWaits.
func EvalTrialWaits(db *store.Store) EvalBudgetWork { return evalTrialWaits{db: db} }

func (w evalTrialWaits) ExpireBudgetWaits(ctx context.Context, before time.Time) error {
	expired, err := w.db.ExpirePendingEvalTrials(ctx, before, evalBudgetWaits, EvalBudgetExpired)
	for _, trial := range expired {
		since := trial.CreatedMs
		if trial.WaitingSinceMs != nil {
			since = *trial.WaitingSinceMs
		}
		log.Printf("evals: trial %s of %s waited on its budget since %s: skipped (%s)", trial.ID, trial.EvalName,
			time.UnixMilli(since).UTC().Format(time.RFC3339), EvalBudgetExpired)
	}
	return err
}

// ExpireBudgetWaits skips the scores that have waited on a budget since
// before a time (EvalBudgetWork), ends as unknown the thresholds that have
// waited as long for a token usage capture that never came
// (EvalTokenCaptureExpired: a re-score with retry errors may score them
// later), and tells of them.
func (s *EvalScoring) ExpireBudgetWaits(ctx context.Context, before time.Time) error {
	written := &scoresWritten{}
	defer func() { s.Changed(written.payload()) }()
	var errs []error
	for _, expiry := range []struct {
		codes          []string
		status, reason string
	}{
		{evalBudgetWaits, workflowengine.ScoreSkipped, EvalBudgetExpired},
		{[]string{EvalAwaitingTokenCapture}, workflowengine.ScoreUnknown,
			fmt.Sprintf("%s: no token usage capture ran within %d days of the run's end", EvalTokenCaptureExpired, int(EvalBudgetExpiry.Hours()/24))},
	} {
		expired, err := s.db.ExpirePendingEvalScores(ctx, before, expiry.codes, expiry.status, expiry.reason)
		if err != nil {
			errs = append(errs, err)
		}
		for _, score := range expired {
			written.add(score.RunID, score.EvalName)
		}
	}
	return errors.Join(errs...)
}

// MeterCeilingCheck is the eval check that warns when an eval's
// meter_ceiling is not below a usage rule's threshold: the rule would
// switch the operator's new work before the eval stops.
func MeterCeilingCheck(cfg func() (*config.Config, error)) workflowengine.EvalCheck {
	return func(e *workflowengine.Eval) []workflowengine.Diagnostic {
		if cfg == nil {
			return nil
		}
		c, err := cfg()
		if err != nil || c == nil {
			return nil
		}
		ceiling := e.Budget.Ceiling()
		var at []string
		for _, rule := range c.Usage.Rules {
			if float64(ceiling) >= rule.AtLeast {
				at = append(at, fmt.Sprintf("%q (%s at %g%%)", rule.Name, rule.Meter, rule.AtLeast))
			}
		}
		if len(at) == 0 {
			return nil
		}
		path := "budget.meter_ceiling"
		if e.Budget == nil || e.Budget.MeterCeiling == 0 {
			path = "budget"
			if e.Budget == nil {
				path = "name"
			}
		}
		return []workflowengine.Diagnostic{e.Diagnostic(workflowengine.SeverityWarning, path,
			fmt.Sprintf("meter_ceiling %d%% is not below the usage rule %s: the rule switches new work before the eval stops; set meter_ceiling lower",
				ceiling, strings.Join(at, ", ")))}
	}
}
