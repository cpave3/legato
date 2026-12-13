package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

// shadowCompareFixture is a real loop of two posted passes with one shadow
// variant (scoped, of the eval presets) that captured both (LEG-1094):
//
//   - pass 1: the real reviewer found a.go 10-12 (blocking) and b.go 40
//     (nit); the shadow found a.go 11 (blocking, overlapping the first) and
//     z.go 1 (nit, which the real review has nothing on);
//   - pass 2: the real reviewer found c.go 5 (nit), and the shadow c.go 4-6
//     (nit, overlapping it).
//
// The real reviewer used 1500 tokens in pass 1 (and 9000 outside the
// pass's window, which are not its); the shadow 700 in its pass 1.
func shadowCompareFixture(t *testing.T) (*shippingFixture, string) {
	t.Helper()
	f := newShippingFixture(t)
	f.task("card")
	f.run("wr-1", "card", "")
	rec := store.ReviewLoop{RunID: "wr-1", HostTask: "own-wr-1", LinkedTask: "card"}
	rec.FreezePreset(store.ReviewLoopPreset{Name: "legato-v1", Digest: "sha256:v1", Resolved: "{}"})
	loop := f.loop(rec, store.ReviewLoopPR{Number: 7})
	f.exec(`INSERT INTO review_loop_passes (loop_id, pass, state, verdict, execution_id, prompt, started_at, ended_at)
		VALUES (?, 1, 'posted', 'changes', 'ex-r1', 'Review pass 1.', '2026-11-30T05:01:00Z', '2026-11-30T05:03:00Z')`, loop)
	f.exec(`INSERT INTO review_loop_passes (loop_id, pass, state, verdict, execution_id, prompt, started_at, ended_at)
		VALUES (?, 2, 'posted', 'clean', 'ex-r2', 'Review pass 2, since 1.', '2026-11-30T05:10:00Z', '2026-11-30T05:11:00Z')`, loop)
	for _, row := range []struct {
		id, severity, path string
		pass, start, line  int
	}{{"r1", SeverityBlocking, "a.go", 1, 10, 12}, {"r2", SeverityNit, "b.go", 1, 0, 40}, {"r3", SeverityNit, "c.go", 2, 0, 5}} {
		f.exec(`INSERT INTO review_loop_findings (loop_id, id, pass, pr, severity, title, body, path, line, start_line, status)
			VALUES (?, ?, ?, 7, ?, ?, 'b', ?, ?, ?, 'open')`, loop, row.id, row.pass, row.severity, "real "+row.id, row.path, row.line, row.start)
	}
	at := func(s string) int64 {
		tm, err := time.Parse(time.RFC3339, s)
		f.ok(err)
		return tm.UnixMilli()
	}
	usage := func(execution, request string, atMS int64, tokens int) {
		f.exec(`INSERT INTO usage_events (execution_id, span_id, at_ms, tool, model, request_id, input_tokens, output_tokens)
			VALUES (?, 1, ?, 'claude-code', 'm', ?, ?, ?)`, execution, atMS, request, tokens-100, 100)
	}
	usage("ex-r1", "q1", at("2026-11-30T05:02:00Z"), 1500)
	usage("ex-r1", "q2", at("2026-11-30T06:00:00Z"), 9000)
	usage("ex-s1", "q3", at("2026-11-30T05:02:30Z"), 700)

	ctx := context.Background()
	f.ok(f.db.InsertEvalTrial(ctx, store.EvalTrial{ID: "et-1", EvalName: "presets", Mode: store.EvalTrialReviewShadow, VariantName: "scoped",
		Status: "applied", ReviewPreset: "scoped", ReviewPresetDigest: "sha256:scoped", ReviewLoopID: loop}))
	shadow := func(pass int, execution string, from, to string, prompt string, findings ...SubmittedFinding) {
		review := encodeShadow(shadowCapturedReview{Verdict: VerdictChanges, Findings: findings})
		f.ok(f.db.InsertReviewShadowPass(ctx, store.ReviewShadowPass{ID: "rsp-" + execution, TrialID: "et-1", LoopID: loop, Pass: pass,
			VariantName: "scoped", State: store.ReviewShadowCaptured, Pins: "[]", Prompt: &prompt, Review: &review, ExecutionID: execution,
			CreatedMs: at(from)}))
		f.exec(`UPDATE review_shadow_passes SET updated_ms = ? WHERE id = ?`, at(to), "rsp-"+execution)
	}
	blocking := placed("a.go", 0, 11)
	blocking.Severity = SeverityBlocking
	shadow(1, "ex-s1", "2026-11-30T05:01:00Z", "2026-11-30T05:05:00Z", "Shadow pass 1, longer.", blocking, placed("z.go", 0, 1))
	shadow(2, "ex-s2", "2026-11-30T05:10:00Z", "2026-11-30T05:10:30Z", "Shadow 2.", placed("c.go", 4, 6))
	return f, loop
}

// Acceptance: a loop with one shadow variant over two passes shows both
// passes side by side, with matched findings aligned.
func TestAShadowVariantShowsEachPassBesideTheRealReview(t *testing.T) {
	t.Parallel()
	f, loop := shadowCompareFixture(t)
	got, err := NewReviewLoopLookup(f.db).ShadowReviews(context.Background(), loop)
	f.ok(err)
	if len(got.Shadows) != 1 || got.Shadows[0] != (ReviewShadowColumn{Eval: "presets", Variant: "scoped", Preset: "scoped"}) {
		t.Fatalf("shadows %+v", got.Shadows)
	}
	if len(got.Passes) != 2 {
		t.Fatalf("passes %+v", got.Passes)
	}
	one, two := got.Passes[0], got.Passes[1]

	if one.Pass != 1 || one.Real.Verdict != VerdictChanges || one.Real.Findings != 2 || one.Real.Blocking != 1 ||
		deref(one.Real.Tokens) != 1500 || deref(one.Real.WallS) != 120 || deref(one.Real.PromptChars) != len("Review pass 1.") {
		t.Errorf("pass 1 real %+v", one.Real)
	}
	s := one.Shadows[0]
	if s.State != store.ReviewShadowCaptured || s.Verdict != VerdictChanges || s.Findings != 2 || s.Blocking != 1 ||
		deref(s.Tokens) != 700 || deref(s.WallS) != 240 || deref(s.PromptChars) != len("Shadow pass 1, longer.") {
		t.Errorf("pass 1 shadow %+v", s)
	}
	// Matched findings share a row; the rest have one of their own.
	wantRows := [][2]string{{"real r1", "a.go"}, {"real r2", ""}, {"", "z.go"}}
	if !rowsAre(one.Rows, wantRows) {
		t.Errorf("pass 1 rows %s", rowsOf(one.Rows))
	}
	if two.Real.Verdict != VerdictClean || two.Real.Tokens != nil || two.Shadows[0].Findings != 1 ||
		!rowsAre(two.Rows, [][2]string{{"real r3", "c.go"}}) {
		t.Errorf("pass 2 real %+v shadow %+v rows %s", two.Real, two.Shadows[0], rowsOf(two.Rows))
	}
	if r := two.Rows[0].Shadows[0]; r.Path != "c.go" || r.Start != 4 || r.End != 6 || r.Severity != SeverityNit {
		t.Errorf("pass 2 shadow finding %+v", r)
	}
}

// The run page's loop says how many shadow reviews ride it, so the page
// asks for them only then.
func TestTheRunPageCountsTheShadowReviewsRidingTheLoop(t *testing.T) {
	t.Parallel()
	f, _ := shadowCompareFixture(t)
	d, ok := f.caller.details(context.Background(), "own-wr-1").(ReviewRunDetails)
	if !ok || d.ShadowReviews != 1 {
		t.Fatalf("details %+v", d)
	}
	f.exec(`DELETE FROM review_shadow_passes`)
	if d, _ := f.caller.details(context.Background(), "own-wr-1").(ReviewRunDetails); d.ShadowReviews != 0 {
		t.Errorf("without shadow passes: %d", d.ShadowReviews)
	}
}

// A skipped shadow pass shows its reason, and no findings; a real pass
// with no shadow pass shows the shadow as not there.
func TestASkippedShadowPassShowsItsReason(t *testing.T) {
	t.Parallel()
	f, loop := shadowCompareFixture(t)
	f.exec(`UPDATE review_shadow_passes SET state = 'skipped', reason = 'max_concurrent', review = NULL WHERE pass = 2`)
	f.exec(`INSERT INTO review_loop_passes (loop_id, pass, state, started_at) VALUES (?, 3, 'reviewing', '2026-11-30T05:20:00Z')`, loop)
	got, err := NewReviewLoopLookup(f.db).ShadowReviews(context.Background(), loop)
	f.ok(err)
	if len(got.Passes) != 3 {
		t.Fatalf("passes %+v", got.Passes)
	}
	two := got.Passes[1].Shadows[0]
	if two.State != store.ReviewShadowSkipped || two.Reason != "max_concurrent" || two.Findings != 0 || two.WallS != nil {
		t.Errorf("pass 2 shadow %+v", two)
	}
	if !rowsAre(got.Passes[1].Rows, [][2]string{{"real r3", ""}}) {
		t.Errorf("pass 2 rows %s", rowsOf(got.Passes[1].Rows))
	}
	if three := got.Passes[2]; three.Shadows[0].State != "" || three.Real.WallS != nil {
		t.Errorf("pass 3 %+v", three)
	}
}

// A loop no shadow rides along has nothing to show; one that is not there
// is not found.
func TestALoopWithoutShadowsShowsNone(t *testing.T) {
	t.Parallel()
	f, loop := shadowCompareFixture(t)
	f.exec(`DELETE FROM review_shadow_passes`)
	f.exec(`DELETE FROM eval_trials`)
	got, err := NewReviewLoopLookup(f.db).ShadowReviews(context.Background(), loop)
	f.ok(err)
	if len(got.Shadows) != 0 || len(got.Passes) != 0 {
		t.Errorf("%+v", got)
	}
	if _, err := NewReviewLoopLookup(f.db).ShadowReviews(context.Background(), "rl-gone"); !errors.Is(err, ErrReviewPassNotFound) {
		t.Errorf("gone: %v", err)
	}
}

func deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}

// rowsAre says each row holds the real finding titled and the shadow
// finding at the path given ("" for none).
func rowsAre(rows []ReviewShadowRow, want [][2]string) bool {
	if len(rows) != len(want) {
		return false
	}
	for i, row := range rows {
		real, shadow := "", ""
		if row.Real != nil {
			real = row.Real.Title
		}
		if row.Shadows[0] != nil {
			shadow = row.Shadows[0].Path
		}
		if real != want[i][0] || shadow != want[i][1] {
			return false
		}
	}
	return true
}

func rowsOf(rows []ReviewShadowRow) string {
	out := ""
	for _, row := range rows {
		real, shadow := "-", "-"
		if row.Real != nil {
			real = row.Real.Title
		}
		if row.Shadows[0] != nil {
			shadow = row.Shadows[0].Path
		}
		out += "[" + real + " | " + shadow + "]"
	}
	return out
}
