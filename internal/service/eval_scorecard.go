package service

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// The scorecard of an eval (LEG-914, spec LEG-905 § Results surfaces): its
// live scores as observed variant × scorer, at each scorer's current
// digest, with a table by subject version and the cost of the runs read
// from their traces. It is read-only: nothing acts on it in v1.
//
// Only scored rows count. Pending, unknown, error and skipped are counted
// apart, never as fails, and a cell of fewer than MinScorecardN scores is
// thin. A run whose observed variant is not the one its trial assigned,
// or a mixed trial's run, is listed and not counted.

// MinScorecardN is the fewest scores a cell needs to stand on its own; a
// cell with fewer is shown thin (dimmed).
const MinScorecardN = 3

// EvalScorecardMaxRuns is the most runs one scorecard reads, the newest
// first; the scorecard says when it left older ones out.
const EvalScorecardMaxRuns = 300

// EvalSubjectNewest asks for the newest subject version with scored runs,
// the scorecard's default.
const EvalSubjectNewest = "newest"

// The modes a run is scored in: a live run of the subject, or an eval's
// trial (store.EvalTrialRotate, TrialShadow, TrialPure).
const evalModeLive = "live"

// EvalScorecardFilter narrows a scorecard; empty fields match all.
type EvalScorecardFilter struct {
	// Variant is an observed variant's label or an assigned variant's
	// name.
	Variant     string
	AgentTool   string
	ToolVersion string
	// SubjectDigest is the subject version, or EvalSubjectNewest.
	SubjectDigest string
	// Mode is live, rotate, shadow or pure.
	Mode string
	// Stage is a staged pure eval's stage.
	Stage string
	// Since keeps the runs that ended at or after it.
	Since *time.Time
}

// ScorecardScorer is a scorer, a column of the scorecard, at the digest
// its scores are read at.
type ScorecardScorer struct {
	Name   string   `json:"name"`
	Kind   string   `json:"kind"`
	Type   string   `json:"type"`
	Unit   string   `json:"unit,omitempty"`
	At     string   `json:"at,omitempty"`
	Labels []string `json:"labels,omitempty"`
	Digest string   `json:"digest"`
}

// ScorecardVariant is an observed variant: agent tool, tier and model,
// with the account and profile when there are any. Several of one (a run
// whose agents differed) are joined with +. Label is how it is shown.
type ScorecardVariant struct {
	RequestedWindow *int   `json:"requested_window,omitempty"`
	ObservedWindow  int    `json:"observed_window,omitempty"`
	Agent           string `json:"agent,omitempty"`
	Tier            string `json:"tier,omitempty"`
	Model           string `json:"model,omitempty"`
	Account         string `json:"account,omitempty"`
	Profile         string `json:"profile,omitempty"`
	// ReviewPreset is the review preset the run's variant named, which a
	// review-loop eval's rows are split by (LEG-1095).
	ReviewPreset string `json:"review_preset,omitempty"`
	// Stage is the stage of a staged pure eval its trials ran in: each
	// stage's runs are a row of their own.
	Stage string `json:"stage,omitempty"`
	// Observed is false when no agent of the run was seen.
	Observed bool   `json:"observed"`
	Label    string `json:"label"`
}

// ScorecardCell is one scorer's scores in a row: N scored, of which
// Passed and Failed had a pass; a ratio's or an amount's mean, min and
// max; a label's counts; and the rows that did not score, apart.
type ScorecardCell struct {
	Scorer   string         `json:"scorer"`
	N        int            `json:"n"`
	Passed   int            `json:"passed"`
	Failed   int            `json:"failed"`
	PassRate *float64       `json:"pass_rate"`
	Mean     *float64       `json:"mean"`
	Min      *float64       `json:"min"`
	Max      *float64       `json:"max"`
	Labels   map[string]int `json:"labels,omitempty"`
	Pending  int            `json:"pending"`
	Unknown  int            `json:"unknown"`
	Errors   int            `json:"errors"`
	Skipped  int            `json:"skipped"`
	// Thin is N below MinScorecardN.
	Thin bool `json:"thin"`
}

// ScorecardMedian is a cost's median over the runs that captured it: N of
// Of. Partial runs knew only part of it and are left out of the median.
type ScorecardMedian struct {
	Value   *float64 `json:"value"`
	N       int      `json:"n"`
	Partial int      `json:"partial"`
	Of      int      `json:"of"`
}

// ScorecardCost are the cost medians of a row's runs, read from their
// traces (LEG-909): seconds, tokens, US dollars and counts.
type ScorecardCost struct {
	WallS     ScorecardMedian `json:"wall_s"`
	WorkingS  ScorecardMedian `json:"working_s"`
	Tokens    ScorecardMedian `json:"tokens"`
	CostUSD   ScorecardMedian `json:"cost_usd"`
	ToolCalls ScorecardMedian `json:"tool_calls"`
	Retries   ScorecardMedian `json:"retries"`
}

// ScorecardRow is one observed variant's counted runs.
type ScorecardRow struct {
	Variant ScorecardVariant `json:"variant"`
	// Assigned are the variant names its trials were assigned.
	Assigned []string        `json:"assigned,omitempty"`
	Runs     int             `json:"runs"`
	Cells    []ScorecardCell `json:"cells"`
	Cost     ScorecardCost   `json:"cost"`
}

// ScorecardVersion is one subject version's counted runs, every variant
// together.
type ScorecardVersion struct {
	SubjectDigest string          `json:"subject_digest"`
	FirstAt       string          `json:"first_at"`
	LastAt        string          `json:"last_at"`
	Runs          int             `json:"runs"`
	Cells         []ScorecardCell `json:"cells"`
}

// ScorecardRunNote is a run shown and not counted, and why.
type ScorecardRunNote struct {
	RunID    string `json:"run_id"`
	Assigned string `json:"assigned,omitempty"`
	Observed string `json:"observed"`
	Reason   string `json:"reason"`
}

// ScorecardOptions are the values the scorecard's runs offer each filter.
type ScorecardOptions struct {
	Variants     []string `json:"variants"`
	AgentTools   []string `json:"agent_tools"`
	ToolVersions []string `json:"tool_versions"`
	Modes        []string `json:"modes"`
	Stages       []string `json:"stages,omitempty"`
}

// EvalScorecard is an eval's scorecard.
type EvalScorecard struct {
	Eval string `json:"eval"`
	// DefinitionMissing: no evals folder has the eval any more; its
	// scores are kept and shown, each scorer at its newest digest.
	DefinitionMissing bool   `json:"definition_missing"`
	Valid             bool   `json:"valid"`
	Workflow          string `json:"workflow,omitempty"`
	Digest            string `json:"digest,omitempty"`
	// SubjectDigest is the subject version the rows are of, "" for all.
	SubjectDigest string             `json:"subject_digest"`
	Scorers       []ScorecardScorer  `json:"scorers"`
	Rows          []ScorecardRow     `json:"rows"`
	Totals        ScorecardRow       `json:"totals"`
	Versions      []ScorecardVersion `json:"versions"`
	NotCounted    []ScorecardRunNote `json:"not_counted"`
	Options       ScorecardOptions   `json:"options"`
	// ShadowReviews are the eval's scored shadow reviews of real review
	// loops, by variant (LEG-1093; eval_scorecard_shadow.go).
	ShadowReviews []ScorecardShadowReviews `json:"shadow_reviews"`
	// Gates are a staged eval's decided gates, the newest first: which
	// variants each later stage ran, and why the others were dropped.
	Gates []ScorecardGate `json:"gates,omitempty"`
	// Truncated: more runs matched than EvalScorecardMaxRuns.
	Truncated bool `json:"truncated"`
}

// ScorecardGate is one stage's gate as decided for one start of a staged
// eval: each variant of the stage before, whether it went on, and why not.
type ScorecardGate struct {
	DueAt     string                       `json:"due_at"`
	Stage     string                       `json:"stage"`
	After     string                       `json:"after"`
	DecidedMs int64                        `json:"decided_ms"`
	Verdicts  []workflowengine.GateVerdict `json:"verdicts"`
}

// ScorecardGatesShown is how many decided gates a scorecard lists.
const ScorecardGatesShown = 20

// EvalScorecardOptions are what scorecards read.
type EvalScorecardOptions struct {
	// Evals are the evals as loaded now (EvalService.List).
	Evals func(context.Context) []workflowengine.LoadedEval
}

// EvalScorecards reads scorecards; it writes nothing.
type EvalScorecards struct {
	db     *store.Store
	opts   EvalScorecardOptions
	traces *TraceReader
}

// NewEvalScorecards reads db's scores.
func NewEvalScorecards(db *store.Store, opts EvalScorecardOptions) *EvalScorecards {
	return &EvalScorecards{db: db, opts: opts, traces: NewTraceReader(db)}
}

// Trials are an eval's trials, the newest first, at most limit (all when
// 0), with each skip's or unscored trial's reason.
func (c *EvalScorecards) Trials(ctx context.Context, evalName string, limit int) ([]store.EvalTrial, error) {
	return ListEvalTrials(ctx, c.db, evalName, limit)
}

// scorecardRun is a run as the scorecard reads it.
type scorecardRun struct {
	store.EvalScoredRun
	mode       string
	endedAt    string
	assigned   string
	variant    ScorecardVariant
	observed   ObservedVariant
	scores     []store.EvalScore
	versions   []string
	sums       TraceSums
	retries    Signal[int64]
	notCounted string
}

// Scorecard is an eval's scorecard; ErrEvalNotFound when no evals folder
// has it and it has no scores.
func (c *EvalScorecards) Scorecard(ctx context.Context, name string, filter EvalScorecardFilter) (*EvalScorecard, error) {
	card := &EvalScorecard{Eval: name, Rows: []ScorecardRow{}, Versions: []ScorecardVersion{}, NotCounted: []ScorecardRunNote{}}
	loaded, found := c.loaded(ctx, name)
	scores, err := c.db.ListEvalScores(ctx, store.EvalScoreFilter{EvalName: name})
	if err != nil {
		return nil, err
	}
	shadows, anyShadow, err := c.shadowReviews(ctx, name, filter)
	if err != nil {
		return nil, err
	}
	card.ShadowReviews = shadows
	if card.Gates, err = c.gates(ctx, name); err != nil {
		return nil, err
	}
	if !found && len(scores) == 0 && !anyShadow {
		return nil, fmt.Errorf("%w: %s", ErrEvalNotFound, name)
	}
	card.DefinitionMissing = !found
	card.Scorers = scorecardScorers(loaded, found, scores)
	if found {
		card.Valid, card.Digest = loaded.Valid, loaded.Digest
		if loaded.Eval != nil {
			card.Workflow = loaded.Eval.Subject.Workflow
		}
	}
	current := map[string]ScorecardScorer{}
	for _, scorer := range card.Scorers {
		current[scorer.Name] = scorer
	}
	runs, err := c.runs(ctx, name, filter.Since, scores, current)
	if err != nil {
		return nil, err
	}
	card.Truncated = runs.truncated
	card.Options = scorecardOptions(runs.list)

	// Every filter but the subject version, then the table by version,
	// then the version shown.
	var matched []*scorecardRun
	for _, run := range runs.list {
		if run.matches(filter) {
			matched = append(matched, run)
		}
	}
	card.Versions = scorecardVersions(card.Scorers, matched)
	subject := filter.SubjectDigest
	if subject == EvalSubjectNewest {
		subject = ""
		if len(card.Versions) > 0 {
			subject = card.Versions[0].SubjectDigest
		}
	}
	card.SubjectDigest = subject
	var counted []*scorecardRun
	for _, run := range matched {
		if subject != "" && run.DefinitionDigest != subject {
			continue
		}
		if run.notCounted != "" {
			card.NotCounted = append(card.NotCounted, ScorecardRunNote{RunID: run.ID, Assigned: run.assigned, Observed: run.variant.Label, Reason: run.notCounted})
			continue
		}
		counted = append(counted, run)
	}
	card.Rows = scorecardRows(card.Scorers, counted)
	card.Totals = scorecardRow(ScorecardVariant{Label: "All variants"}, card.Scorers, counted)
	return card, nil
}

func (c *EvalScorecards) loaded(ctx context.Context, name string) (workflowengine.LoadedEval, bool) {
	if c.opts.Evals == nil {
		return workflowengine.LoadedEval{}, false
	}
	for _, loaded := range c.opts.Evals(ctx) {
		if loaded.Name == name {
			return loaded, true
		}
	}
	return workflowengine.LoadedEval{}, false
}

// scorecardScorers are the scorecard's columns: the loaded eval's scorers
// at their current digests, or, for an eval no folder has (or one that
// does not decode), each scorer its scores name at its newest digest.
func scorecardScorers(loaded workflowengine.LoadedEval, found bool, scores []store.EvalScore) []ScorecardScorer {
	out := []ScorecardScorer{}
	if found && loaded.Eval != nil && loaded.ScorerDigests != nil {
		for _, s := range loaded.Eval.Scorers {
			out = append(out, ScorecardScorer{Name: s.Name, Kind: s.Kind, Type: s.Type, Unit: s.Unit, At: s.At.String(), Labels: s.Labels, Digest: loaded.ScorerDigests[s.Name]})
		}
		return out
	}
	newest := map[string]store.EvalScore{}
	var order []string
	for _, score := range scores {
		held, ok := newest[score.ScorerName]
		if !ok {
			order = append(order, score.ScorerName)
		}
		if !ok || score.UpdatedMs > held.UpdatedMs || score.UpdatedMs == held.UpdatedMs && score.ID > held.ID {
			newest[score.ScorerName] = score
		}
	}
	sort.Strings(order)
	for _, name := range order {
		s := newest[name]
		out = append(out, ScorecardScorer{Name: name, Kind: s.ScorerKind, Type: s.Type, Unit: s.Unit, Digest: s.ScorerDigest})
	}
	return out
}

// currentScorecardScores are the scores a scorecard counts: each scorer's
// at its current digest, except a human scorer's, which is matched by name
// across digests (the operator scored what the run did, whatever the
// scorer's wording since): the operator's live score where there is one
// (currentHumanScores), else the row waiting at the current digest, else
// one waiting at an older digest.
func currentScorecardScores(scores []store.EvalScore, current map[string]ScorecardScorer) []store.EvalScore {
	var out, human []store.EvalScore
	for _, score := range scores {
		scorer, ok := current[score.ScorerName]
		switch {
		case !ok:
		case scorer.Kind == workflowengine.ScorerKindHuman && score.ScorerKind == workflowengine.ScorerKindHuman:
			human = append(human, score)
		case scorer.Digest == score.ScorerDigest:
			out = append(out, score)
		}
	}
	type runKey struct {
		run string
		key humanKey
	}
	picked := map[runKey]store.EvalScore{}
	var keys []runKey
	for _, score := range currentHumanScores(human) {
		k := runKey{score.RunID, humanKeyOf(score)}
		held, ok := picked[k]
		if !ok {
			keys = append(keys, k)
		}
		if !ok || score.By == store.ScoredByHuman ||
			held.By != store.ScoredByHuman && score.ScorerDigest == current[score.ScorerName].Digest {
			picked[k] = score
		}
	}
	for _, k := range keys {
		out = append(out, picked[k])
	}
	return out
}

type scorecardRuns struct {
	list      []*scorecardRun
	truncated bool
}

// runs are the eval's scored runs since a time, each with its scores at
// the current digests, its observed variant, mode and trace.
func (c *EvalScorecards) runs(ctx context.Context, name string, since *time.Time, scores []store.EvalScore, current map[string]ScorecardScorer) (scorecardRuns, error) {
	stored, truncated, err := c.db.EvalScoredRuns(ctx, name, since, EvalScorecardMaxRuns)
	if err != nil {
		return scorecardRuns{}, err
	}
	byRun := map[string][]store.EvalScore{}
	for _, score := range currentScorecardScores(scores, current) {
		byRun[score.RunID] = append(byRun[score.RunID], score)
	}
	out := scorecardRuns{truncated: truncated}
	for _, s := range stored {
		if len(byRun[s.ID]) == 0 {
			continue
		}
		run := &scorecardRun{EvalScoredRun: s, scores: byRun[s.ID], endedAt: s.EndedAt}
		if run.endedAt == "" {
			run.endedAt = s.CreatedAt
		}
		run.mode = runMode(s)
		run.observed = observedOf(run.scores)
		// codeeval-ignore lost-errors/ignored-error: a bound variant that does not parse is read as none, so the run counts under what was observed; the run's own page shows the column as it is
		bound, _ := parseRunVariant(s.VariantJSON)
		run.variant = withEvalStage(withReviewPreset(scorecardVariantOf(run.observed, bound != nil && bound.Variant.Profile != ""), bound), s.TrialStage)
		run.assigned = s.TrialVariant
		if bound != nil && bound.Variant.Name != "" {
			run.assigned = bound.Variant.Name
		}
		run.notCounted = notCountedReason(s, bound, run.observed)
		c.readTrace(ctx, run)
		out.list = append(out.list, run)
	}
	return out, nil
}

// readTrace reads a run's cost and tool versions from its trace. A run
// whose trace cannot be read has every cost unknown, never zero.
func (c *EvalScorecards) readTrace(ctx context.Context, run *scorecardRun) {
	unknownSum := unknown[int64](CoverageNotCaptured, "no_trace")
	run.sums = TraceSums{WallMS: unknownSum, WorkingMS: unknownSum, Tokens: unknown[TraceTokens](CoverageNotCaptured, "no_trace"),
		CostUSD: unknown[float64](CoverageNotCaptured, "no_trace"), ToolCalls: unknown[TraceToolCalls](CoverageNotCaptured, "no_trace")}
	run.retries = unknownSum
	trace, err := c.traces.Trace(ctx, run.ID)
	if err != nil || len(trace.Steps) == 0 {
		return
	}
	totals := make([]AttemptTrace, len(trace.Steps))
	retries := make([]Signal[int64], len(trace.Steps))
	seen := map[string]bool{}
	for i, step := range trace.Steps {
		totals[i], retries[i] = AttemptTrace{TraceSums: step.Total}, step.Retries
		for _, attempt := range step.Attempts {
			if r := attempt.Session; r != nil {
				run.variant.RequestedWindow = r.Requested
				run.variant.ObservedWindow = r.Observed
				label := "default"
				if r.Requested != nil {
					label = fmt.Sprint(*r.Requested)
				}
				run.variant.Label += fmt.Sprintf(" · window %s requested, %d observed", label, r.Observed)
			}
			if attempt.ToolVersion.Known() && !seen[*attempt.ToolVersion.Value] {
				seen[*attempt.ToolVersion.Value] = true
				run.versions = append(run.versions, *attempt.ToolVersion.Value)
			}
		}
	}
	run.sums = sumAttempts(totals)
	run.retries = sumSignals(retries, func(a, b int64) int64 { return a + b })
}

func runMode(run store.EvalScoredRun) string {
	switch {
	case run.TrialMode != "":
		return run.TrialMode
	case run.TrialRowMode != "":
		return run.TrialRowMode
	}
	return evalModeLive
}

// observedOf is a run's observed variant as its newest score kept it.
func observedOf(scores []store.EvalScore) ObservedVariant {
	var out ObservedVariant
	var newest int64 = -1
	for _, score := range scores {
		var observed ObservedVariant
		if json.Unmarshal([]byte(score.ObservedVariantJSON), &observed) != nil || score.UpdatedMs < newest {
			continue
		}
		out, newest = observed, score.UpdatedMs
	}
	return out
}

// scorecardVariantOf is an observed variant as a row shows it: agent tool
// · tier · model, the account, and the profile only when the run's variant
// named one (withProfile), so a live run under the active profile groups
// with the same tool, tier and model chosen any other way (LEG-924).
func scorecardVariantOf(o ObservedVariant, withProfile bool) ScorecardVariant {
	if o.Executions == 0 {
		return ScorecardVariant{Label: "Not observed"}
	}
	join := func(values []string) string { return strings.Join(values, "+") }
	v := ScorecardVariant{Observed: true, Agent: join(o.Agents), Model: join(o.Models), Account: join(o.Accounts)}
	if withProfile {
		v.Profile = join(o.Profiles)
	}
	tiers := make([]string, len(o.Tiers))
	for i, tier := range o.Tiers {
		tiers[i] = tier
		if tier == "" {
			tiers[i] = "base"
		}
	}
	v.Tier = join(tiers)
	orUnknown := func(s string) string {
		if s == "" {
			return UnknownTier
		}
		return s
	}
	parts := []string{orUnknown(v.Agent), orUnknown(v.Tier), orUnknown(v.Model)}
	if v.Account != "" {
		parts = append(parts, "account "+v.Account)
	}
	if v.Profile != "" {
		parts = append(parts, "profile "+v.Profile)
	}
	v.Label = strings.Join(parts, " · ")
	return v
}

// withReviewPreset adds the review preset a run's variant named to its
// observed variant, so each preset of a review-loop eval is a row of its
// own though its reviewers run the same tool (LEG-1095).
func withReviewPreset(v ScorecardVariant, bound *RunVariant) ScorecardVariant {
	if bound == nil || bound.Variant.ReviewPreset == "" || !v.Observed {
		return v
	}
	v.ReviewPreset = bound.Variant.ReviewPreset
	v.Label += " · preset " + v.ReviewPreset
	return v
}

// withEvalStage puts a staged eval's stage in a row's variant, so each stage's
// runs are a row of their own.
func withEvalStage(v ScorecardVariant, stage string) ScorecardVariant {
	if stage == "" {
		return v
	}
	v.Stage = stage
	v.Label = stage + " · " + v.Label
	return v
}

// gates are a staged eval's decided gates, the newest first.
func (c *EvalScorecards) gates(ctx context.Context, name string) ([]ScorecardGate, error) {
	rows, err := c.db.EvalStageGates(ctx, name, ScorecardGatesShown)
	if err != nil {
		return nil, err
	}
	out := make([]ScorecardGate, 0, len(rows))
	for _, row := range rows {
		gate := ScorecardGate{DueAt: row.DueAt, Stage: row.Stage, After: row.AfterStage, DecidedMs: row.DecidedMs}
		if err := json.Unmarshal([]byte(row.DecisionsJSON), &gate.Verdicts); err != nil {
			return nil, fmt.Errorf("the gate of %s's stage %s: %w", name, row.Stage, err)
		}
		out = append(out, gate)
	}
	return out, nil
}

// notCountedReason says why a run is shown and not counted: a mixed trial
// (with the steps that spawned outside its variant), an unscored one, or a
// variant observed other than the one assigned: another agent tool, tier,
// profile or account, or more than one. "" counts it.
func notCountedReason(run store.EvalScoredRun, bound *RunVariant, observed ObservedVariant) string {
	switch run.TrialStatus {
	case store.EvalTrialMixed:
		if run.TrialReason != "" {
			return "mixed: " + run.TrialReason
		}
		return "mixed: " + strings.TrimSuffix(store.EvalMixedReason, ": ")
	case store.EvalTrialUnscored:
		return strings.TrimSuffix("unscored: "+run.TrialReason, ": ")
	}
	if bound == nil || bound.Variant.IsBaseline() {
		return ""
	}
	v := bound.Variant
	only := func(list []string, want string) bool { return want == "" || len(list) == 1 && list[0] == want }
	if observed.Executions == 0 {
		return "assigned " + v.Name + ", but no agent was observed"
	}
	if v.Profile != "" && !only(observed.Profiles, v.Profile) ||
		!only(observed.Agents, v.Agent) || !only(observed.Tiers, v.Tier) || !only(observed.Accounts, v.Account) {
		return "observed variant differs from the assigned " + v.Name
	}
	return ""
}

// matches says a run passes every filter but the subject version.
func (r *scorecardRun) matches(f EvalScorecardFilter) bool {
	if f.Mode != "" && r.mode != f.Mode {
		return false
	}
	if f.Stage != "" && r.variant.Stage != f.Stage {
		return false
	}
	if f.Variant != "" && r.variant.Label != f.Variant && r.assigned != f.Variant {
		return false
	}
	if f.AgentTool != "" && !slices.Contains(r.observed.Agents, f.AgentTool) {
		return false
	}
	if f.ToolVersion != "" && !slices.Contains(r.versions, f.ToolVersion) {
		return false
	}
	return true
}

func scorecardOptions(runs []*scorecardRun) ScorecardOptions {
	sets := [5]map[string]bool{{}, {}, {}, {}, {}}
	for _, run := range runs {
		sets[0][run.variant.Label] = true
		if run.assigned != "" {
			sets[0][run.assigned] = true
		}
		for _, agent := range run.observed.Agents {
			sets[1][agent] = true
		}
		for _, version := range run.versions {
			sets[2][version] = true
		}
		sets[3][run.mode] = true
		if run.variant.Stage != "" {
			sets[4][run.variant.Stage] = true
		}
	}
	sorted := func(set map[string]bool) []string {
		out := make([]string, 0, len(set))
		for value := range set {
			out = append(out, value)
		}
		sort.Strings(out)
		return out
	}
	options := ScorecardOptions{Variants: sorted(sets[0]), AgentTools: sorted(sets[1]), ToolVersions: sorted(sets[2]), Modes: sorted(sets[3])}
	if len(sets[4]) > 0 {
		options.Stages = sorted(sets[4])
	}
	return options
}

// scorecardRows are the counted runs by observed variant, the most runs
// first.
func scorecardRows(scorers []ScorecardScorer, runs []*scorecardRun) []ScorecardRow {
	groups := map[string][]*scorecardRun{}
	variants := map[string]ScorecardVariant{}
	var order []string
	for _, run := range runs {
		key := run.variant.Label
		if _, ok := groups[key]; !ok {
			order = append(order, key)
			variants[key] = run.variant
		}
		groups[key] = append(groups[key], run)
	}
	out := make([]ScorecardRow, 0, len(order))
	for _, key := range order {
		out = append(out, scorecardRow(variants[key], scorers, groups[key]))
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Runs != out[j].Runs {
			return out[i].Runs > out[j].Runs
		}
		return out[i].Variant.Label < out[j].Variant.Label
	})
	return out
}

func scorecardRow(variant ScorecardVariant, scorers []ScorecardScorer, runs []*scorecardRun) ScorecardRow {
	row := ScorecardRow{Variant: variant, Runs: len(runs), Cells: scorecardCells(scorers, runs), Cost: scorecardCost(runs)}
	seen := map[string]bool{}
	for _, run := range runs {
		if run.assigned != "" && !seen[run.assigned] {
			seen[run.assigned] = true
			row.Assigned = append(row.Assigned, run.assigned)
		}
	}
	sort.Strings(row.Assigned)
	return row
}

// scorecardVersions are the runs by subject version, the newest first.
func scorecardVersions(scorers []ScorecardScorer, runs []*scorecardRun) []ScorecardVersion {
	groups := map[string][]*scorecardRun{}
	var order []string
	for _, run := range runs {
		if run.notCounted != "" {
			continue
		}
		if _, ok := groups[run.DefinitionDigest]; !ok {
			order = append(order, run.DefinitionDigest)
		}
		groups[run.DefinitionDigest] = append(groups[run.DefinitionDigest], run)
	}
	out := make([]ScorecardVersion, 0, len(order))
	for _, digest := range order {
		group := groups[digest]
		v := ScorecardVersion{SubjectDigest: digest, Runs: len(group), Cells: scorecardCells(scorers, group), FirstAt: group[0].endedAt, LastAt: group[0].endedAt}
		for _, run := range group {
			if endedBefore(run.endedAt, v.FirstAt) {
				v.FirstAt = run.endedAt
			}
			if endedBefore(v.LastAt, run.endedAt) {
				v.LastAt = run.endedAt
			}
		}
		out = append(out, v)
	}
	sort.SliceStable(out, func(i, j int) bool { return endedBefore(out[j].LastAt, out[i].LastAt) })
	return out
}

// endedBefore compares two of SQLite's UTC times.
func endedBefore(a, b string) bool {
	ta, okA := parseStoreTime(a)
	tb, okB := parseStoreTime(b)
	if !okA || !okB {
		return a < b
	}
	return ta.Before(tb)
}

// scorecardCells are each scorer's scores over runs.
func scorecardCells(scorers []ScorecardScorer, runs []*scorecardRun) []ScorecardCell {
	out := make([]ScorecardCell, 0, len(scorers))
	for _, scorer := range scorers {
		cell := ScorecardCell{Scorer: scorer.Name}
		var values []float64
		for _, run := range runs {
			for _, score := range run.scores {
				if score.ScorerName != scorer.Name {
					continue
				}
				switch score.Status {
				case workflowengine.ScoreScored:
				case workflowengine.ScorePending:
					cell.Pending++
					continue
				case workflowengine.ScoreUnknown:
					cell.Unknown++
					continue
				case workflowengine.ScoreError:
					cell.Errors++
					continue
				default:
					cell.Skipped++
					continue
				}
				cell.N++
				if score.Pass != nil && *score.Pass {
					cell.Passed++
				} else if score.Pass != nil {
					cell.Failed++
				}
				if score.Value != nil {
					values = append(values, *score.Value)
				}
				if score.Label != "" {
					if cell.Labels == nil {
						cell.Labels = map[string]int{}
					}
					cell.Labels[score.Label]++
				}
			}
		}
		if judged := cell.Passed + cell.Failed; judged > 0 {
			cell.PassRate = ptrTo(float64(cell.Passed) / float64(judged))
		}
		if len(values) > 0 {
			sum := 0.0
			low, high := values[0], values[0]
			for _, v := range values {
				sum += v
				low, high = min(low, v), max(high, v)
			}
			cell.Mean, cell.Min, cell.Max = ptrTo(sum/float64(len(values))), ptrTo(low), ptrTo(high)
		}
		cell.Thin = cell.N < MinScorecardN
		out = append(out, cell)
	}
	return out
}

func ptrTo[T any](v T) *T { return &v }

// scorecardCost are the medians of runs' costs: only a captured value
// counts; a partial one is counted apart, an unknown one not at all.
func scorecardCost(runs []*scorecardRun) ScorecardCost {
	median := func(pick func(*scorecardRun) (float64, Coverage, bool)) ScorecardMedian {
		m := ScorecardMedian{Of: len(runs)}
		var values []float64
		for _, run := range runs {
			value, coverage, known := pick(run)
			switch {
			case known && coverage.State == CoverageCaptured:
				values = append(values, value)
			case known && coverage.State == CoveragePartial:
				m.Partial++
			}
		}
		m.N = len(values)
		if m.N == 0 {
			return m
		}
		sort.Float64s(values)
		mid := len(values) / 2
		if len(values)%2 == 1 {
			m.Value = ptrTo(values[mid])
		} else {
			m.Value = ptrTo((values[mid-1] + values[mid]) / 2)
		}
		return m
	}
	ms := func(s Signal[int64], scale float64) (float64, Coverage, bool) {
		if !s.Known() {
			return 0, s.Coverage, false
		}
		return float64(*s.Value) / scale, s.Coverage, true
	}
	return ScorecardCost{
		WallS:    median(func(r *scorecardRun) (float64, Coverage, bool) { return ms(r.sums.WallMS, 1000) }),
		WorkingS: median(func(r *scorecardRun) (float64, Coverage, bool) { return ms(r.sums.WorkingMS, 1000) }),
		Tokens: median(func(r *scorecardRun) (float64, Coverage, bool) {
			if !r.sums.Tokens.Known() {
				return 0, r.sums.Tokens.Coverage, false
			}
			return float64(r.sums.Tokens.Value.Total), r.sums.Tokens.Coverage, true
		}),
		CostUSD: median(func(r *scorecardRun) (float64, Coverage, bool) {
			if !r.sums.CostUSD.Known() {
				return 0, r.sums.CostUSD.Coverage, false
			}
			return *r.sums.CostUSD.Value, r.sums.CostUSD.Coverage, true
		}),
		ToolCalls: median(func(r *scorecardRun) (float64, Coverage, bool) {
			if !r.sums.ToolCalls.Known() {
				return 0, r.sums.ToolCalls.Coverage, false
			}
			return float64(r.sums.ToolCalls.Value.Total), r.sums.ToolCalls.Coverage, true
		}),
		Retries: median(func(r *scorecardRun) (float64, Coverage, bool) { return ms(r.retries, 1) }),
	}
}
