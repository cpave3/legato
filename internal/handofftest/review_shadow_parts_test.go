package handofftest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// LEG-1100: a shadow variant whose preset partitions reviews in parts, as
// a real pass does: one shadow reviewer per part in its own slot
// (review-shadow-<variant>-<hash>-<n>), every part counted to the eval's budget,
// started all or none, and the parts' submissions merged into the one
// review the capture Publisher records.

// newPartedShadowed is a handoff reviewed under legato-v1 whose #7 changes
// api/a.go and web/b.ts, with a live shadow eval whose variant grouped
// reviews under legato-v1 with the directory-groups Partition.
func newPartedShadowed(t *testing.T, max int) *shadowed {
	t.Helper()
	spec := service.LegatoV1ReviewPreset()
	spec.Name = "grouped"
	spec.Stages[service.ReviewPartitionStage] = []service.ReviewModuleChoice{{Module: service.ReviewPartitionDirectoryGroups}}
	return newShadowedUnder(t, max, func(agents service.AgentService) service.ShadowReviewer {
		return service.NewShadowReviewer(agents.(service.ShadowReviewerAgents))
	}, spec, func(r reviewed) {
		for _, head := range []string{"aaa111", "bbb222"} {
			r.worker.Checkout.Stat(head, "api/a.go", 10, 1, false)
			r.worker.Checkout.Stat(head, "web/b.ts", 12, 2, false)
		}
		r.worker.Checkout.File("api/a.go", 30)
		r.worker.Checkout.File("web/b.ts", 30)
	})
}

// partReviewer is the running shadow reviewer of part n of grouped.
func (s *shadowed) partReviewer(t *testing.T, n int) *store.AgentSession {
	t.Helper()
	session, err := s.worker.Store.GetAgentSessionInSlot(context.Background(), s.card, service.ReviewShadowPartSlot("presets", "grouped", n))
	if err != nil {
		t.Fatalf("no shadow reviewer of part %d runs: %v", n, err)
	}
	return session
}

func (s *shadowed) submitShadowPart(t *testing.T, n int, sub service.ReviewSubmission) (service.ReviewSubmitResult, error) {
	t.Helper()
	result, err := s.worker.Reviews.Submit(context.Background(), s.card, s.partReviewer(t, n).ExecutionID, sub)
	s.worker.Settle()
	return result, err
}

func (s *shadowed) shadowParts(t *testing.T, p store.ReviewShadowPass) []store.ReviewShadowPassPart {
	t.Helper()
	parts, err := s.worker.Store.ReviewShadowPassParts(context.Background(), p.ID)
	if err != nil {
		t.Fatal(err)
	}
	return parts
}

var webFinding = service.SubmittedFinding{PR: 7, Severity: "blocking", Title: "The web drops an error", Body: "The error is swallowed.",
	FailureScenario: "A failed save shows success.", Place: &service.ReviewPlace{Path: "web/b.ts", Line: 5}}

// Acceptance: beside a legato-v1 loop, the partitioning variant's shadow
// pass has a part per directory, each reviewed in its own shadow slot,
// marked shadow; their submissions merge into one captured review, and the
// real pass is untouched.
func TestAPartitioningShadowVariantReviewsInParts(t *testing.T) {
	t.Parallel()
	s := newPartedShadowed(t, 4)
	ctx := context.Background()
	s.finish(t)
	if parts, err := s.worker.Store.ReviewPassParts(ctx, s.card, 1); err != nil || len(parts) != 0 {
		t.Fatalf("the real legato-v1 pass has parts %+v, %v", parts, err)
	}
	passes := s.shadowPasses(t)
	if len(passes) != 1 || passes[0].State != store.ReviewShadowReviewing {
		t.Fatalf("shadow passes %+v", passes)
	}
	parts := s.shadowParts(t, passes[0])
	if len(parts) != 2 {
		t.Fatalf("shadow parts %+v; want api and web", parts)
	}
	for i, p := range parts {
		session := s.partReviewer(t, i+1)
		if p.Slot != service.ReviewShadowPartSlot("presets", "grouped", i+1) || p.ExecutionID != session.ExecutionID || p.State != service.ReviewPassReviewing {
			t.Fatalf("part %d = %+v, its reviewer %+v", i+1, p, session)
		}
		if mark, err := s.worker.Store.ExecutionEvalMark(ctx, p.ExecutionID); err != nil || mark != store.ExecutionEvalShadow {
			t.Fatalf("part %d's reviewer mark %q, %v", i+1, mark, err)
		}
		if want := []string{"- `api/a.go`", "- `web/b.ts`"}[i]; !strings.Contains(p.Prompt, want) || !strings.Contains(p.Prompt, "## Your part of this review") {
			t.Errorf("part %d's brief lacks its files:\n%s", i+1, p.Prompt)
		}
	}
	var m service.ReviewPassManifest
	if err := json.Unmarshal([]byte(shadowText(passes[0].Manifest)), &m); err != nil || len(m.Parts) != 2 ||
		m.Parts[1].Slot != service.ReviewShadowPartSlot("presets", "grouped", 2) || fmt.Sprint(m.Parts[1].Key) != "[web]" {
		t.Fatalf("the shadow manifest's parts %+v, %v", m.Parts, err)
	}
	if agents, err := s.worker.Agents.ListAgents(ctx); err == nil {
		for _, a := range agents {
			if service.IsShadowReviewerSlot(a.Slot) {
				t.Fatalf("the agent list shows a shadow part's reviewer: %+v", a)
			}
		}
	}

	result, err := s.submitShadowPart(t, 1, service.ReviewSubmission{Summary: "The API is fine."})
	if err != nil || !strings.Contains(result.Message, "your part") {
		t.Fatalf("part 1's submission: %+v, %v", result, err)
	}
	if p := s.shadowPasses(t)[0]; p.State != store.ReviewShadowReviewing {
		t.Fatalf("after one part, the shadow pass is %+v", p)
	}
	// Part 2's own rules refuse a finding with no scenario.
	bad := service.ReviewSubmission{Summary: "x", Findings: []service.SubmittedFinding{{PR: 7, Severity: "blocking", Title: "No scenario", Body: "x"}}}
	var refused *service.ReviewSubmissionError
	if _, err := s.submitShadowPart(t, 2, bad); !errors.As(err, &refused) {
		t.Fatalf("a part's submission its rules refuse: %v", err)
	}
	if _, err := s.submitShadowPart(t, 2, service.ReviewSubmission{Summary: "The web drops an error.", Findings: []service.SubmittedFinding{webFinding}}); err != nil {
		t.Fatal(err)
	}

	captured := s.shadowPasses(t)[0]
	var review struct {
		Verdict  string                     `json:"verdict"`
		Summary  string                     `json:"summary"`
		Findings []service.SubmittedFinding `json:"findings"`
		Reviews  []map[string]any           `json:"reviews"`
	}
	if captured.State != store.ReviewShadowCaptured || json.Unmarshal([]byte(shadowText(captured.Review)), &review) != nil {
		t.Fatalf("shadow pass = %+v", captured)
	}
	if review.Verdict != service.VerdictChanges || len(review.Findings) != 1 || len(review.Reviews) != 1 ||
		!strings.Contains(review.Summary, "The API is fine.") || !strings.Contains(review.Summary, "The web drops an error.") ||
		!strings.Contains(review.Summary, "### ") {
		t.Fatalf("the merged review = %+v", review)
	}
	for n := 1; n <= 2; n++ {
		if _, err := s.worker.Store.GetAgentSessionInSlot(ctx, s.card, service.ReviewShadowPartSlot("presets", "grouped", n)); err == nil {
			t.Fatalf("part %d's shadow reviewer still runs after the review was captured", n)
		}
	}
	if real := s.pass(t, 1); real.State != service.ReviewPassReviewing {
		t.Fatalf("the real pass changed: %+v", real)
	}
	if posted := s.worker.ReviewGitHub.Posted(); len(posted) != 0 {
		t.Fatalf("posted %+v", posted)
	}
}

// Acceptance: one shadow pass of several parts for each real pass; pass 2
// resumes each part's pass-1 conversation by its group key.
func TestEachRealPassGetsOneShadowPassOfParts(t *testing.T) {
	t.Parallel()
	s := newPartedShadowed(t, 4)
	ctx := context.Background()
	toPassTwoAfter(t, s.reviewed, func() {
		for n := 1; n <= 2; n++ {
			session := s.partReviewer(t, n)
			if _, err := s.worker.Store.RecordTaskNativeSession(ctx, s.card, session.ID, session.ExecutionID, session.AgentKind,
				fmt.Sprintf("shadow-part-%d", n), s.worker.Tmux.Spawned()[0].WorkDir, ""); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := s.submitShadowPart(t, 1, service.ReviewSubmission{Summary: "Fine."}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.submitShadowPart(t, 2, service.ReviewSubmission{Summary: "Fine."}); err != nil {
			t.Fatal(err)
		}
	})
	passes := s.shadowPasses(t)
	if len(passes) != 2 || passes[0].State != store.ReviewShadowCaptured || passes[1].State != store.ReviewShadowReviewing || passes[1].BaselinePass != 1 {
		t.Fatalf("shadow passes %+v; want one per real pass", passes)
	}
	if parts := s.shadowParts(t, passes[1]); len(parts) != 2 {
		t.Fatalf("shadow pass 2's parts %+v", parts)
	}
	for n := 1; n <= 2; n++ {
		var resumed bool
		for _, spawn := range s.worker.Tmux.Spawned() {
			if spawn.Name == service.AgentTmuxSession(s.card, service.ReviewShadowPartSlot("presets", "grouped", n)) &&
				strings.Contains(strings.Join(spawn.Env, "\n"), fmt.Sprintf("LEGATO_RESUME_SESSION_ID=shadow-part-%d", n)) {
				resumed = true
			}
		}
		if !resumed {
			t.Errorf("shadow part %d of pass 2 did not resume its pass-1 conversation", n)
		}
	}
}

// Every part needs a place: with one evals.max_concurrent place, the
// shadow pass of two parts is skipped whole, with why, and none starts.
func TestAShadowPassWhosePartsCannotAllStartIsSkipped(t *testing.T) {
	t.Parallel()
	s := newPartedShadowed(t, 1)
	s.finish(t)
	passes := s.shadowPasses(t)
	if len(passes) != 1 || passes[0].State != store.ReviewShadowSkipped || !strings.HasPrefix(passes[0].Reason, service.EvalSkipMaxConcurrent) ||
		!strings.Contains(passes[0].Reason, "2 parts") {
		t.Fatalf("shadow passes %+v; want pass 1 skipped for its parts", passes)
	}
	if parts := s.shadowParts(t, passes[0]); len(parts) != 0 {
		t.Fatalf("a skipped shadow pass kept parts %+v", parts)
	}
	for n := 1; n <= 2; n++ {
		if _, err := s.worker.Store.GetAgentSessionInSlot(context.Background(), s.card, service.ReviewShadowPartSlot("presets", "grouped", n)); err == nil {
			t.Fatalf("part %d's shadow reviewer started", n)
		}
	}
	if real := s.pass(t, 1); real.State != service.ReviewPassReviewing {
		t.Fatalf("the real pass = %+v", real)
	}
}
