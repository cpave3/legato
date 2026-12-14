package service

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

// Shadow review outcomes (LEG-1093): once the real loop closes, each
// shadow finding gets the first label that holds, and each real finding is
// matched or missed.

func capturedShadowPass(t *testing.T, pass int, findings ...SubmittedFinding) store.ReviewShadowPass {
	t.Helper()
	review := encodeShadow(shadowCapturedReview{Verdict: VerdictChanges, Findings: findings})
	return store.ReviewShadowPass{ID: "rsp-" + string(rune('0'+pass)), TrialID: "et-1", LoopID: "rl-1", Pass: pass, VariantName: "scoped",
		State: store.ReviewShadowCaptured, Review: &review}
}

func placed(path string, start, line int) SubmittedFinding {
	return SubmittedFinding{PR: 7, Severity: SeverityNit, Title: path, Body: "b", Place: &ReviewPlace{Path: path, Line: line, StartLine: start}}
}

func realFinding(id string, pass int, path string, start, line int) store.ReviewLoopFinding {
	return store.ReviewLoopFinding{LoopID: "rl-1", ID: id, Pass: pass, PR: 7, Severity: SeverityBlocking, Title: id, Path: path, Line: line, StartLine: start}
}

// shadowOutcomeHistory is a loop of three passes with known findings:
//
//   - pass 1's shadow finds a.go 11 (the real reviewer's r1 at pass 1:
//     confirmed), d.go 20-22 (the real r4 at pass 3, later: confirmed, though
//     the next push changed it too), h.go 30 (the push after pass 1 changed
//     h.go 29-31: fixed), e.go 3 (a person's comment: raised), f.go 9 (only a
//     bot's comment: unconfirmed), and one with no place (unconfirmed);
//   - pass 2's shadow pass was skipped;
//   - pass 3's finds c.go 6, which the real reviewer raised at pass 2, before
//     it: unconfirmed;
//   - of the real findings r1 (pass 1) and r4 (pass 3, after the shadow's
//     pass 1) are matched; r2 (b.go, pass 2) and r3 (c.go, pass 2, which the
//     shadow found only at pass 3) are missed.
func shadowOutcomeHistory(t *testing.T) shadowReviewHistory {
	noPlace := SubmittedFinding{PR: 7, Severity: SeverityNit, Title: "general", Body: "b"}
	skipped := store.ReviewShadowPass{ID: "rsp-2", TrialID: "et-1", LoopID: "rl-1", Pass: 2, VariantName: "scoped",
		State: store.ReviewShadowSkipped, Reason: EvalSkipMaxConcurrent}
	return shadowReviewHistory{
		Passes: []store.ReviewShadowPass{
			capturedShadowPass(t, 1, placed("a.go", 0, 11), placed("./d.go", 20, 22), placed("h.go", 0, 30), placed("e.go", 0, 3),
				placed("f.go", 0, 9), noPlace),
			skipped,
			capturedShadowPass(t, 3, placed("c.go", 0, 6)),
		},
		RealPasses: []int{1, 2, 3},
		Findings: []store.ReviewLoopFinding{
			realFinding("r1", 1, "a.go", 10, 12), realFinding("r2", 2, "b.go", 0, 40), realFinding("r3", 2, "c.go", 5, 6),
			realFinding("r4", 3, "d.go", 0, 22),
		},
		Comments: []store.ReviewLoopItem{
			{ID: "c1", Kind: "comment", PR: 7, Path: "e.go", Line: 3, Author: "alice"},
			{ID: "c2", Kind: "comment", PR: 7, Path: "f.go", Line: 9, Author: "cubic-dev-ai[bot]"},
			{ID: "c3", Kind: "blocking", PR: 7, Path: "f.go", Line: 9, Author: "alice"},
		},
		Pushes: []store.ReviewShadowPush{
			{LoopID: "rl-1", Pass: 1, Changed: `{"7":{"h.go":[[29,31]],"d.go":[[21,21]]}}`, Unread: `["#8: bad object"]`},
		},
	}
}

// Acceptance: a fixture loop history with known findings gives the
// expected labels and counts.
func TestAShadowReviewIsScoredFromTheLoopsHistory(t *testing.T) {
	t.Parallel()
	got := scoreShadowReview(shadowOutcomeHistory(t))
	want := ShadowReviewCounts{ConfirmedByReviewer: 2, FixedByAuthor: 1, RaisedByPerson: 1, Unconfirmed: 3, Matched: 2, Missed: 2}
	if got.Counts != want {
		t.Fatalf("counts %+v, want %+v", got.Counts, want)
	}
	var labels []string
	for _, f := range got.Evidence.ShadowFindings {
		labels = append(labels, f.Path+":"+f.Label)
	}
	wantLabels := []string{"a.go:confirmed_by_reviewer", "d.go:confirmed_by_reviewer", "h.go:fixed_by_author", "e.go:raised_by_person",
		"f.go:unconfirmed", ":unconfirmed", "c.go:unconfirmed"}
	if !reflect.DeepEqual(labels, wantLabels) {
		t.Fatalf("shadow labels %v, want %v", labels, wantLabels)
	}
	var real []string
	for _, f := range got.Evidence.RealFindings {
		real = append(real, f.ID+":"+f.Label)
	}
	if want := []string{"r1:matched", "r2:missed", "r3:missed", "r4:matched"}; !reflect.DeepEqual(real, want) {
		t.Fatalf("real labels %v, want %v", real, want)
	}
	ev := got.Evidence
	if ev.ShadowFindings[0].Finding != "r1" || ev.ShadowFindings[1].Finding != "r4" || ev.ShadowFindings[1].RealPass != 3 ||
		ev.ShadowFindings[2].PushAfterPass != 1 || ev.ShadowFindings[3].Comment != "c1" || ev.ShadowFindings[3].Author != "alice" {
		t.Fatalf("what gave each label: %+v", ev.ShadowFindings)
	}
	if ev.RealFindings[0].ShadowPass != 1 || ev.RealFindings[3].ShadowPass != 1 || ev.RealFindings[3].ShadowIndex != 1 {
		t.Fatalf("what matched each real finding: %+v", ev.RealFindings)
	}
	if !reflect.DeepEqual(ev.UnreadPushes, []string{"pass 1: #8: bad object"}) || !reflect.DeepEqual(ev.UnknownPushes, []int{2}) {
		t.Fatalf("pushes unread %v, unknown %v", ev.UnreadPushes, ev.UnknownPushes)
	}
	if len(ev.Passes) != 3 || ev.Passes[1].State != store.ReviewShadowSkipped || ev.Passes[1].Reason != EvalSkipMaxConcurrent || ev.Passes[0].Findings != 6 {
		t.Fatalf("passes %+v", ev.Passes)
	}
	if _, err := json.Marshal(ev); err != nil {
		t.Fatal(err)
	}
}

// With no shadow pass captured, every real finding is missed and the
// shadow has no findings to label.
func TestAShadowReviewThatCapturedNothingMissesEveryRealFinding(t *testing.T) {
	t.Parallel()
	h := shadowOutcomeHistory(t)
	h.Passes = []store.ReviewShadowPass{{Pass: 1, State: store.ReviewShadowFailed, Reason: ReviewShadowFailedReviewerExited}}
	got := scoreShadowReview(h)
	if got.Counts != (ShadowReviewCounts{Missed: 4}) || len(got.Evidence.ShadowFindings) != 0 {
		t.Fatalf("got %+v", got)
	}
}

var _ ReviewLoopShadowsClosed = (*ReviewShadows)(nil)

// realPass records real pass n of the fixture's loop, ended, at head.
func (f *reviewShadowFixture) realPass(t *testing.T, n int, head string) {
	t.Helper()
	err := f.db.InsertHandoffReviewPass(context.Background(), store.HandoffReviewPass{TaskID: "task-wr-1", Pass: n, State: "posted",
		StartedAt: time.Now().UTC().Format(time.RFC3339)}, []store.HandoffReviewPR{{TaskID: "task-wr-1", Pass: n, Repo: "acme/widget", Number: 7, HeadSHA: head}})
	if err != nil {
		t.Fatal(err)
	}
}

// Through the store: the push before pass 2 is read from the checkout when
// pass 2 starts, and once the loop closes and its shadow passes settle the
// shadow review is scored once, a pass still reviewing waited for until
// ReviewShadowSettleWait.
func TestAClosedLoopsShadowReviewIsScoredOnceItsPassesSettle(t *testing.T) {
	t.Parallel()
	f := newReviewShadowFixture(t)
	ctx := context.Background()
	now := time.Now()
	f.shadows.opts.Now = func() time.Time { return now }
	f.realPass(t, 1, "h1")
	f.shadows.PassStarted(ctx, f.start(1, 0, "h1"))
	review := encodeShadow(shadowCapturedReview{Verdict: VerdictChanges, Findings: []SubmittedFinding{placed("b.go", 0, 10), placed("a.go", 0, 5),
		placed("c.go", 0, 3)}})
	if err := f.db.CaptureReviewShadowReview(ctx, f.pass(t, "scoped", 1).ID, review); err != nil {
		t.Fatal(err)
	}
	if err := f.db.ReplaceHandoffReviewFindings(ctx, "task-wr-1", 1, []store.HandoffReviewFinding{{ID: "r1", TaskID: "task-wr-1", Pass: 1, PR: 7,
		Severity: SeverityBlocking, Title: "r1", Body: "b", Path: "b.go", Line: 10}}); err != nil {
		t.Fatal(err)
	}
	if err := f.db.UpsertReviewLoopItem(ctx, store.ReviewLoopItem{LoopID: f.loopID, ID: "c1", Kind: "comment", Pass: 1, PR: 7, Path: "c.go", Line: 3,
		Author: "bob"}); err != nil {
		t.Fatal(err)
	}

	f.realPass(t, 2, "h2")
	second := f.start(2, 1, "h2")
	var asked []string
	second.changed = func(_ context.Context, from, to string) (map[string][][2]int, error) {
		asked = append(asked, from+".."+to)
		return map[string][][2]int{"a.go": {{5, 5}}}, nil
	}
	f.shadows.PassStarted(ctx, second)
	if !reflect.DeepEqual(asked, []string{"h2..h1"}) {
		t.Fatalf("the push was read as %v; want from this head to the last one", asked)
	}
	if _, _, err := f.db.CloseReviewLoop(ctx, f.loopID, ReviewOutcomeApproved, now.UTC().Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}

	f.shadows.LoopClosed(ctx, f.loopID)
	if got, err := f.db.ReviewShadowOutcomesOfEval(ctx, "presets"); err != nil || len(got) != 0 {
		t.Fatalf("scored while shadow pass 2 still reviews: %+v, %v", got, err)
	}
	now = now.Add(ReviewShadowSettleWait)
	// Score, not Watch: Watch would fail pass 2, whose fake reviewer runs no
	// execution, as reviewer_exited.
	if err := f.shadows.Score(ctx); err != nil {
		t.Fatal(err)
	}
	got, err := f.db.ReviewShadowOutcomesOfEval(ctx, "presets")
	if err != nil || len(got) != 1 {
		t.Fatalf("outcomes %+v, %v", got, err)
	}
	o := got[0]
	if o.VariantName != "scoped" || o.LoopID != f.loopID || o.LoopOutcome != ReviewOutcomeApproved || o.ConfirmedByReviewer != 1 ||
		o.FixedByAuthor != 1 || o.RaisedByPerson != 1 || o.Unconfirmed != 0 || o.Matched != 1 || o.Missed != 0 {
		t.Fatalf("outcome %+v", o)
	}
	var ev ShadowReviewEvidence
	if err := json.Unmarshal([]byte(o.EvidenceJSON), &ev); err != nil || len(ev.Passes) != 2 || ev.Passes[1].State != store.ReviewShadowReviewing {
		t.Fatalf("evidence %s, %v", o.EvidenceJSON, err)
	}
	if err := f.shadows.Watch(ctx); err != nil {
		t.Fatal(err)
	}
	if again, _ := f.db.ReviewShadowOutcomesOfEval(ctx, "presets"); len(again) != 1 || again[0].ScoredMs != o.ScoredMs {
		t.Fatalf("scored again: %+v", again)
	}
}
