package service

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

// factsFixture is an item of the page that was drawn.
func factsFixture(t *testing.T, key string) *WorkFacts {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "work_items", key+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var facts WorkFacts
	if err := json.Unmarshal(raw, &facts); err != nil {
		t.Fatal(err)
	}
	return &facts
}

// stagesOf are an item's stages in short: name status detail@time.
func stagesOf(f *WorkFacts, history ...store.WorkStateChange) []string {
	f.markCurrent(f.heads())
	state := Derive(*f, workNow)
	var out []string
	for _, s := range workLifecycle(f, &state, history) {
		line := s.Name + " " + s.Status
		if s.Detail != "" {
			line += " " + s.Detail
		}
		if !s.At.IsZero() {
			line += "@" + s.At.Format("15:04")
		}
		out = append(out, line)
	}
	return out
}

func wantStages(t *testing.T, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("stages:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// The design's drill-down: five passes, the review approved once and stopped
// in its re-entry, and what is ahead with what it waits on.
func TestTheLifecycleOfPROP629(t *testing.T) {
	t.Parallel()
	f := factsFixture(t, "PROP-629")
	wantStages(t, stagesOf(f),
		"Built done #2203, #2204@22:51",
		"Review passes 1–3 done approved@23:21",
		"Re-entry, passes 4–5 now stopped@00:34",
		"Brief and ready ahead after an approval",
		"Merge ahead waits for #2149 to merge (PROP-608)")
}

// Why a review was entered again is what the log of states said then.
func TestARunOfPassesSaysWhyItWasEnteredAgain(t *testing.T) {
	t.Parallel()
	f := factsFixture(t, "PROP-629")
	got := stagesOf(f,
		store.WorkStateChange{FromState: WorkInReview, ToState: WorkNeedsDecision, Reason: "stopped", At: "2026-11-30T00:35:00Z"},
		store.WorkStateChange{FromState: WorkReadyToMerge, ToState: WorkInReview, Reason: "#2204 joined the stack", At: "2026-11-30T00:05:00Z"},
		store.WorkStateChange{FromState: WorkInReview, ToState: WorkReadyToMerge, Reason: "approved", At: "2026-11-29T23:21:30Z"})
	if want := "Re-entry, passes 4–5 now #2204 joined the stack · stopped@00:34"; !slices.Contains(got, want) {
		t.Errorf("stages %q, want %q among them", got, want)
	}
}

func TestTheLifecycleByState(t *testing.T) {
	t.Parallel()
	at := func(clock string) time.Time {
		out, err := time.Parse(time.RFC3339, "2026-11-30T"+clock+":00Z")
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	open := WorkPRFact{Repo: "acme/widget", Number: 12, State: "open", Head: "a", Verdict: PRVerdict{State: PRReady, Label: "Ready to merge"}, ReadAt: workNow, ChangedAt: at("04:00")}
	merged := open
	merged.State, merged.Verdict = "merged", PRVerdict{State: PRMerged, Label: "Merged"}
	draft := open
	draft.Draft, draft.Verdict = true, PRVerdict{State: PRDraft, Label: "Draft"}
	loop := func(change func(*WorkLoopFact)) WorkLoopFact {
		l := WorkLoopFact{ID: "rl-1", Owner: "c", Repo: "acme/widget", Open: true, Phase: ReviewPhaseReviewing, Pass: 1, CreatedAt: at("01:00"),
			Layers: []WorkLayerFact{{Number: 12, State: "open"}}, Passes: []WorkPassFact{{Pass: 1, State: ReviewPassReviewing, StartedAt: at("01:10")}}}
		if change != nil {
			change(&l)
		}
		return l
	}
	clean := func(l *WorkLoopFact) {
		l.Phase, l.Approved, l.Stewarding = ReviewPhaseClean, true, true
		l.Layers[0].CleanHead = "a"
		l.Passes[0].State, l.Passes[0].Verdict, l.Passes[0].EndedAt = ReviewPassPosted, VerdictClean, at("01:30")
	}
	older := loop(func(l *WorkLoopFact) {
		clean(l)
		l.ID, l.Open, l.Outcome, l.CreatedAt, l.ClosedAt = "rl-9", false, ReviewOutcomeApproved, at("00:10"), at("00:50")
		l.Layers[0].CleanHead, l.Passes[0].EndedAt = "older", at("00:30")
	})
	agent := []WorkAgentFact{{ExecutionID: "ex", TaskID: "c", Status: "running", Activity: "working"}}
	for name, c := range map[string]struct {
		facts WorkFacts
		want  []string
	}{
		"built, with nothing to review yet": {WorkFacts{Agents: agent}, []string{"Building now", "Review ahead after a pull request", "Merge ahead after the review"}},
		"no pull request, and parked":       {WorkFacts{}, nil},
		"done without one":                  {WorkFacts{Card: WorkCardFact{Done: true, Column: "Done"}}, nil},
		"away":                              {WorkFacts{PRs: []WorkPRFact{open}, Away: &WorkAwayFact{View: "working"}}, nil},
		"in its first pass": {WorkFacts{PRs: []WorkPRFact{draft}, Loops: []WorkLoopFact{loop(nil)}},
			[]string{"Built done #12@01:00", "Review pass 1 now under way", "Brief and ready ahead after an approval", "Merge ahead after the brief and ready"}},
		"before its first pass": {WorkFacts{PRs: []WorkPRFact{draft}, Loops: []WorkLoopFact{loop(func(l *WorkLoopFact) { l.Passes, l.Pass, l.Phase = nil, 0, ReviewPhaseReady })}},
			[]string{"Built done #12@01:00", "Review now Review pass 1 is due", "Brief and ready ahead after an approval", "Merge ahead after the brief and ready"}},
		"approved, still a draft": {WorkFacts{PRs: []WorkPRFact{draft}, Loops: []WorkLoopFact{loop(clean)}},
			[]string{"Built done #12@01:00", "Review pass 1 done approved@01:30", "Brief and ready now", "Merge ahead after the brief and ready"}},
		"approved, with a brief to work through": {WorkFacts{PRs: []WorkPRFact{draft}, Loops: []WorkLoopFact{loop(clean)}, Briefs: []WorkBriefFact{{ID: "rb", LoopID: "rl-1", State: BriefReady, Pending: 2, HoldsGate: true, EndedAt: at("01:40")}}},
			[]string{"Built done #12@01:00", "Review pass 1 done approved@01:30", "Brief and ready now 2 of the brief to work through@01:40", "Merge ahead after the brief and ready"}},
		"clean, not approved on GitHub": {WorkFacts{PRs: []WorkPRFact{draft}, Loops: []WorkLoopFact{loop(func(l *WorkLoopFact) {
			clean(l)
			l.Approved, l.AgentAuthor, l.Passes[0].Posted = false, true, []WorkPinFact{{PR: 12, Head: "a", Event: ReviewComment}}
		})}},
			[]string{"Built done #12@01:00", "Review pass 1 now Review pass 1 is clean: not approved on GitHub yet@01:30", "Brief and ready ahead after an approval", "Merge ahead after the brief and ready"}},
		"ready to merge": {WorkFacts{PRs: []WorkPRFact{open}, Loops: []WorkLoopFact{loop(clean)}},
			[]string{"Built done #12@01:00", "Review pass 1 done approved@01:30", "Brief and ready done", "Merge now #12 is ready to merge"}},
		"the operator's to merge despite checks that fail on its base": {WorkFacts{PRs: []WorkPRFact{func() WorkPRFact {
			pr := open
			pr.FailingOnBase = []string{"e2e"}
			return pr
		}()}, Loops: []WorkLoopFact{loop(clean)}}, []string{"Built done #12@01:00", "Review pass 1 done approved@01:30", "Brief and ready done", "Merge now #12 is mergeable, but e2e failing (also failing on its base)"}},
		"the operator's to review after its loop": {WorkFacts{PRs: []WorkPRFact{func() WorkPRFact {
			pr := open
			pr.RequiredApprovals, pr.Verdict = 1, PRVerdict{State: PRNeedsReview, Label: "Blocked: needs a required review", Reasons: []PRReason{{Kind: PRNeedsReview}}}
			return pr
		}()}, Loops: []WorkLoopFact{loop(clean)}}, []string{"Built done #12@01:00", "Review pass 1 done approved@01:30", "Brief and ready done", "Merge now #12 waits only for a required review"}},
		"pushed to since its approval": {WorkFacts{PRs: []WorkPRFact{draft}, Loops: []WorkLoopFact{loop(func(l *WorkLoopFact) { clean(l); l.Layers[0].CleanHead = "older" })}},
			[]string{"Built done #12@01:00", "Review pass 1 done approved@01:30", "Re-entry now #12 was pushed to since the review approved it", "Brief and ready ahead after an approval", "Merge ahead after the brief and ready"}},
		"approved and ready, with checks failing": {WorkFacts{PRs: []WorkPRFact{func() WorkPRFact {
			pr := open
			pr.Failing, pr.Verdict = []string{"e2e"}, PRVerdict{State: PRFailing, Label: "CI failing: e2e"}
			return pr
		}()}, Loops: []WorkLoopFact{loop(clean)}}, []string{"Built done #12@01:00", "Review pass 1 done approved@01:30", "Brief and ready done", "Merge ahead CI failing: e2e"}},
		"reviewed by people only": {WorkFacts{PRs: []WorkPRFact{func() WorkPRFact {
			pr := open
			pr.RequiredApprovals, pr.Verdict = 1, PRVerdict{State: PRNeedsReview, Label: "Blocked: needs a required review", Reasons: []PRReason{{Kind: PRNeedsReview}}}
			return pr
		}()}}, []string{"Built done #12", "Review now Blocked: needs a required review", "Merge ahead after the review"}},
		"approved again by a later loop": {WorkFacts{PRs: []WorkPRFact{open}, Loops: []WorkLoopFact{older, loop(clean)}, Briefs: []WorkBriefFact{
			{ID: "rb-2", LoopID: "rl-1", State: BriefReady, Revision: 1, EndedAt: at("01:40")}, {ID: "rb-1", LoopID: "rl-9", State: BriefReady, Revision: 2, Pending: 3, Dismissed: true, EndedAt: at("00:40")}}},
			[]string{"Built done #12@00:10", "Review pass 1 done approved@00:30", "Review pass 1 done approved@01:30", "Brief and ready done@01:40", "Merge now #12 is ready to merge"}},
		"pushed to since a later loop approved it": {WorkFacts{PRs: []WorkPRFact{draft}, Loops: []WorkLoopFact{older, loop(func(l *WorkLoopFact) { clean(l); l.Layers[0].CleanHead = "b" })}},
			[]string{"Built done #12@00:10", "Review pass 1 done approved@00:30", "Review pass 1 done approved@01:30", "Re-entry now #12 was pushed to since the review approved it", "Brief and ready ahead after an approval", "Merge ahead after the brief and ready"}},
		"merged": {WorkFacts{PRs: []WorkPRFact{merged}, Loops: []WorkLoopFact{loop(func(l *WorkLoopFact) { clean(l); l.Open, l.Outcome, l.ClosedAt = false, "approved", at("04:00") })}},
			[]string{"Built done #12@01:00", "Review pass 1 done approved@01:30", "Brief and ready done", "Merge done #12 merged@04:00"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := c.facts
			f.TaskID, f.ReadAt = "c", workNow
			wantStages(t, stagesOf(&f), c.want...)
		})
	}
}

// Every rule of the table says what it is, in words, and so does one that a
// worker sent or a newer Legato wrote.
func TestEveryRuleSaysWhatItIs(t *testing.T) {
	t.Parallel()
	rules := []string{WorkRulePRsEnded, WorkRuleDoneColumn, WorkRuleNothingLive, WorkRuleQuestion, WorkRuleApproval, WorkRuleAgentAsks, WorkRulePlan, WorkRuleGate, WorkRuleManualStep, WorkRuleBrief,
		WorkRuleStuckLoop, WorkRuleCycle, WorkRuleCondition, WorkRuleMergeDespite, WorkRuleBringHome, WorkRuleParked, WorkRuleMergesItself, WorkRuleLayersReady, WorkRuleOnlyReviewLeft, WorkRuleHeadMoved,
		WorkRuleLoopOpen, WorkRuleApproved, WorkRuleAgentRunning, WorkRuleStepRunning, WorkRuleOpenThread, WorkRuleAway, WorkRuleAgentQuiet, WorkRuleAgentStopped, WorkRuleAuthorQuiet, WorkRuleAuthorAway,
		WorkRulePassSlow, WorkRulePassUnstarted, WorkRuleChecksSlow, WorkRuleChecksFailing, WorkRuleApprovalMissing, WorkRuleStepPaused, WorkRuleStalled}
	seen := map[string]string{}
	for _, rule := range rules {
		text := ruleText(rule)
		if text == "" || seen[text] != "" {
			t.Errorf("rule %s says %q, as %q does", rule, text, seen[text])
		}
		seen[text] = rule
	}
	if got := ruleText(WorkRuleOfWorker + WorkRuleCondition); !strings.HasPrefix(got, "Its worker worked it out: ") {
		t.Errorf("a worker's rule says %q", got)
	}
	if got := ruleText("of_a_newer_legato"); got != "of a newer legato" {
		t.Errorf("an unknown rule says %q", got)
	}
}

func TestWhyAnItemIsInItsStateAndWhatItsDecisionRestsOn(t *testing.T) {
	t.Parallel()
	f := factsFixture(t, "PROP-629")
	f.PRs[1].Head = "pushed"
	f.Loops[0].Layers[7].PinnedHead = "2204fff"
	f.Loops[0].Passes[4].Line = "The range fix stands."
	heads := f.heads()
	for _, layer := range f.Loops[0].Layers[:6] {
		heads[WorkPRID(f.Loops[0].Repo, layer.Number)] = layer.CleanHead
	}
	f.markCurrent(heads)
	state := Derive(*f, workNow)
	var facts []string
	for _, line := range workWhy(f, &state).Facts {
		facts = append(facts, line.Text)
	}
	for _, want := range []string{"The card is in Review", "#2204: Blocked: needs a required review", "Review loop of #2144–#2149, #2203, #2204: Its review stopped: passes 4 and 5 each found new blockers in the fixes",
		"Look after the pull requests is running, in Review loop", "The agent is idle", "Waits for #2149 to merge: #2203 is stacked on it"} {
		if !slices.Contains(facts, want) {
			t.Errorf("facts %q, want %q among them", facts, want)
		}
	}
	var rests []string
	for _, line := range workBecause(f, &state) {
		rests = append(rests, fmt.Sprint(line.Text))
	}
	want := []string{"Pass 5: The range fix stands.", "#2204 was pushed to since; nothing has reviewed that.", "Approvals on #2144–#2149, #2203 stand."}
	if !slices.Equal(rests, want) {
		t.Errorf("rests on %q, want %q", rests, want)
	}
}

func TestNumbersInARowAreOneRange(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		in   []int
		want string
	}{{nil, ""}, {[]int{7}, "#7"}, {[]int{7, 8}, "#7, #8"}, {[]int{9, 7, 8}, "#7–#9"}, {[]int{1, 3, 4, 5, 9}, "#1, #3–#5, #9"}} {
		if got := prRange(c.in); got != c.want {
			t.Errorf("%v is %q, want %q", c.in, got, c.want)
		}
	}
}
