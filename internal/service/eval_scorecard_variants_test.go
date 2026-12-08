package service

import (
	"context"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
)

// Observed-variant rows (LEG-924, spec LEG-905 § Variants and rotate): a
// row is agent tool · tier · model, plus the account, and the profile only
// when the variant named one; a trial that ran other than it was assigned,
// a mixed one or an unscored one is shown and not counted.

const profiledVariant = `{"agents":["tool-a"],"tiers":["fast"],"models":["model-1"],"profiles":["Fallback"],"executions":1}`
const preTierVariant = `{"agents":["tool-a"],"tiers":["?"],"models":["model-1"],"executions":1}`

// bind binds a variant to a run as an eval's start does.
func (f *scorecardFixture) bind(t *testing.T, runID, variantJSON string) {
	t.Helper()
	if _, err := f.db.DB().Exec(`UPDATE workflow_runs SET variant_json = ? WHERE id = ?`, variantJSON, runID); err != nil {
		t.Fatal(err)
	}
}

// trialOf records a rotate trial of a run in a state.
func (f *scorecardFixture) trialOf(t *testing.T, id, runID, variant, status, reason string) {
	t.Helper()
	ctx := context.Background()
	if err := f.db.InsertEvalTrial(ctx, store.EvalTrial{ID: id, EvalName: "health", Mode: store.EvalTrialRotate, VariantName: variant, Status: store.EvalTrialPending}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.SetEvalTrialRun(ctx, id, runID); err != nil {
		t.Fatal(err)
	}
	if status != store.EvalTrialApplied {
		if err := f.db.SetEvalTrialStatus(ctx, id, status, reason); err != nil {
			t.Fatal(err)
		}
	}
}

func TestARowShowsTheProfileOnlyWhenTheVariantNamedIt(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newScorecardFixture(t)
	issues := f.digest(t, "issues")
	// A live run under the active profile: the profile is not the row's.
	f.score(t, f.run(t, "").Run.ID, issues, profiledVariant, "scored", ptr(true), ptr(1.0))
	named := f.run(t, "").Run.ID
	f.bind(t, named, `{"eval":"health","variant":{"name":"fallback","profile":"Fallback"},"steps":["check"]}`)
	f.score(t, named, issues, profiledVariant, "scored", ptr(true), ptr(1.0))
	// A run from before tiers were recorded shows ? for its tier.
	f.score(t, f.run(t, "").Run.ID, issues, preTierVariant, "scored", ptr(false), ptr(0.0))

	card, err := f.cards.Scorecard(ctx, "health", EvalScorecardFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if row := rowOf(t, card, "tool-a · fast · model-1"); row.Runs != 1 || row.Variant.Profile != "" {
		t.Fatalf("the live run's row = %+v", row)
	}
	if row := rowOf(t, card, "tool-a · fast · model-1 · profile Fallback"); row.Runs != 1 || len(row.Assigned) != 1 || row.Assigned[0] != "fallback" {
		t.Fatalf("the profile variant's row = %+v", row)
	}
	rowOf(t, card, "tool-a · ? · model-1")
}

func TestATrialThatRanAnotherAccountOrWasUnscoredIsNotCounted(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newScorecardFixture(t)
	issues := f.digest(t, "issues")
	// Assigned tool-b at deep on account personal; observed on work too.
	accounts := f.run(t, "").Run.ID
	f.bind(t, accounts, `{"eval":"health","variant":{"name":"deep-b","agent":"tool-b","tier":"deep","account":"personal"},"steps":["check"]}`)
	f.score(t, accounts, issues, `{"agents":["tool-b"],"tiers":["deep"],"models":["model-2"],"accounts":["personal","work"],"executions":2}`, "scored", ptr(true), ptr(1.0))
	unscored := f.run(t, "").Run.ID
	f.trialOf(t, "trial-infra", unscored, "baseline", store.EvalTrialUnscored, "infra: spawn_refused")
	f.score(t, unscored, issues, fastVariant, "unknown", nil, nil)
	mixed := f.run(t, "").Run.ID
	f.trialOf(t, "trial-mixed", mixed, "baseline", store.EvalTrialMixed, store.EvalMixedReason+"post")
	f.score(t, mixed, issues, fastVariant, "scored", ptr(true), ptr(1.0))

	card, err := f.cards.Scorecard(ctx, "health", EvalScorecardFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(card.Rows) != 0 {
		t.Fatalf("rows = %+v; want none counted", card.Rows)
	}
	reasons := map[string]string{}
	for _, note := range card.NotCounted {
		reasons[note.RunID] = note.Reason
	}
	if !strings.Contains(reasons[accounts], "deep-b") {
		t.Fatalf("accounts: %q", reasons[accounts])
	}
	if !strings.Contains(reasons[unscored], "unscored") || !strings.Contains(reasons[unscored], "spawn_refused") {
		t.Fatalf("unscored: %q", reasons[unscored])
	}
	if !strings.Contains(reasons[mixed], "mixed") || !strings.Contains(reasons[mixed], "post") {
		t.Fatalf("mixed: %q", reasons[mixed])
	}
}

// scoreEvery scores each of the eval's scorers on a run, all passing or
// all failing.
func (f *scorecardFixture) scoreEvery(t *testing.T, runID, variant string, pass bool) {
	t.Helper()
	view, err := f.db.GetWorkflowRun(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"issues", "noted", "posted", "staged", "quick", "operator"} {
		if _, err := f.db.PutEvalScore(context.Background(), store.EvalScore{RunID: runID, ScorerName: name, ScorerDigest: f.digest(t, name), ScorerKind: "check",
			EvalName: "health", SubjectDigest: view.Run.DefinitionDigest, Status: "scored", Type: "pass", Pass: ptr(pass), ObservedVariantJSON: variant}); err != nil {
			t.Fatal(err)
		}
	}
}

// Meets (story 89): whether a variant's counted scores at the newest
// subject version reach a sample size and a pass rate on every scorer that
// judged a pass; a scorer with no score on them falls short, since unknown
// is never a pass. Nothing acts on it in v1.
func TestMeetsAnswersFromTheScorecard(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newScorecardFixture(t)
	issues := f.digest(t, "issues")
	for _, pass := range []bool{true, true, true, false} {
		f.scoreEvery(t, f.run(t, "").Run.ID, fastVariant, pass)
	}
	// Unknown never helps a variant meet a bar.
	for range 3 {
		f.score(t, f.run(t, "").Run.ID, issues, slowVariant, "unknown", nil, nil)
	}
	fast := "tool-a · fast · model-1"

	met, err := f.cards.Meets(ctx, "health", fast, "", MeetsCriteria{MinN: 4, MinPass: 0.75})
	if err != nil {
		t.Fatal(err)
	}
	if !met.Meets || len(met.Scorers) != 6 || met.Scorers[0].Scorer != "issues" || met.Scorers[0].N != 4 {
		t.Fatalf("meets = %+v", met)
	}
	for _, tc := range []struct {
		name     string
		variant  string
		criteria MeetsCriteria
		reason   string
	}{
		{"too few", fast, MeetsCriteria{MinN: 5, MinPass: 0.5}, "issues"},
		{"pass rate", fast, MeetsCriteria{MinN: 4, MinPass: 0.8}, "issues"},
		{"only unknown", "tool-b · deep · model-2 · account work", MeetsCriteria{MinN: 1, MinPass: 0}, "issues"},
		{"no such variant", "tool-z · fast · model-9", MeetsCriteria{MinN: 1, MinPass: 0}, "no counted"},
		{"another tool version", fast, MeetsCriteria{MinN: 1, MinPass: 0}, "no counted"},
	} {
		version := ""
		if tc.name == "another tool version" {
			version = "9.9.9"
		}
		got, err := f.cards.Meets(ctx, "health", tc.variant, version, tc.criteria)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if got.Meets || !strings.Contains(got.Reason, tc.reason) {
			t.Fatalf("%s: meets = %+v; want not met, naming %q", tc.name, got, tc.reason)
		}
	}
	for _, bad := range []MeetsCriteria{{MinN: -1}, {MinPass: 1.5}, {MinPass: -0.1}} {
		if _, err := f.cards.Meets(ctx, "health", fast, "", bad); err == nil {
			t.Fatalf("criteria %+v were taken", bad)
		}
	}
	if _, err := f.cards.Meets(ctx, "health", "", "", MeetsCriteria{}); err == nil {
		t.Fatal("no variant was taken")
	}
	// min_n 0 is MinScorecardN.
	if got, _ := f.cards.Meets(ctx, "health", fast, "", MeetsCriteria{MinPass: 0.5}); !got.Meets || got.Criteria.MinN != MinScorecardN {
		t.Fatalf("default min_n: %+v", got)
	}
}
