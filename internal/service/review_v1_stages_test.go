package service

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
)

// LEG-1067: legato-v1's Skip (rebase-carry), Baseline (last-posted-pass)
// and Reviewer runner (agent) modules.

// rebaseGitHub reads every pull request as open at the head it is given.
type rebaseGitHub struct {
	heads map[int]string
	base  string
	err   error
}

func (g rebaseGitHub) PullRequest(_ context.Context, _ string, number int) (ReviewGitHubPR, string, error) {
	if g.err != nil {
		return ReviewGitHubPR{}, "", g.err
	}
	return ReviewGitHubPR{Number: number, HeadSHA: g.heads[number], BaseSHA: g.base}, "open", nil
}

// rebaseCheckout compares a layer's commits by the comparisons it is
// given, by new head, and keeps what it was asked.
type rebaseCheckout struct {
	ReviewCheckout
	by      map[string]RebaseComparison
	queries *[]RebaseQuery
}

func (c rebaseCheckout) Rebased(_ context.Context, _ string, q RebaseQuery) (RebaseComparison, error) {
	*c.queries = append(*c.queries, q)
	return c.by[q.NewHead], nil
}

// approvedStack is a loop of two layers, #7 on main and #8 on #7, approved
// at a0 and b0.
var approvedStack = map[int]store.ReviewLoopPR{
	7: {Number: 7, Branch: "widgets", Base: "main", CleanHead: "a0"},
	8: {Number: 8, Branch: "use", Base: "widgets", CleanHead: "b0"},
}

func rebaseSkipInput(by map[string]RebaseComparison, queries *[]RebaseQuery) ReviewSkipInput {
	return ReviewSkipInput{
		ReviewStageInput: ReviewStageInput{Loop: ReviewLoop{TaskID: "loop-1", Repo: "acme/widgets"}, Pass: 3,
			Checkout: rebaseCheckout{by: by, queries: queries}, Dir: "/checkout"},
		PRs:      []ReviewGitHubPR{{Number: 7, Branch: "widgets", Base: "main", HeadSHA: "a1"}, {Number: 8, Branch: "use", Base: "widgets", HeadSHA: "b1"}},
		Approved: approvedStack,
		GitHub:   rebaseGitHub{heads: map[int]string{7: "a1", 8: "b1"}, base: "main-2"},
	}
}

func TestRebaseCarrySkipsAPassWhenEveryLayerThatMovedOnlyRebased(t *testing.T) {
	t.Parallel()
	var queries []RebaseQuery
	in := rebaseSkipInput(map[string]RebaseComparison{"a1": {Same: true}, "b1": {Same: true}}, &queries)
	got, err := rebaseCarry{}.Skip(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	want := ReviewSkipDecision{Skip: true, Reason: "range-diff empty", Rebases: map[int]RebaseComparison{7: {Same: true}, 8: {Same: true}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("decision = %+v, want %+v", got, want)
	}
	// The upper layer's old base is the lower layer's approved head.
	wantQ := []RebaseQuery{{OldHead: "a0", NewHead: "a1", Base: "main-2"}, {OldHead: "b0", NewHead: "b1", Base: "main-2", OldBase: "a0"}}
	if !reflect.DeepEqual(queries, wantQ) {
		t.Fatalf("compared %+v, want %+v", queries, wantQ)
	}
}

func TestRebaseCarryGivesTheComparisonsWhenAPatchChanged(t *testing.T) {
	t.Parallel()
	var queries []RebaseQuery
	changed := RebaseComparison{Why: "a patch changed", RangeDiff: "1: a ! 1: b"}
	in := rebaseSkipInput(map[string]RebaseComparison{"a1": {Same: true}, "b1": changed}, &queries)
	got, err := rebaseCarry{}.Skip(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	want := ReviewSkipDecision{Rebases: map[int]RebaseComparison{7: {Same: true}, 8: changed}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("decision = %+v, want %+v", got, want)
	}
}

func TestRebaseCarryLeavesALoopNotApprovedOrALayerNeverApprovedToAPass(t *testing.T) {
	t.Parallel()
	var queries []RebaseQuery
	in := rebaseSkipInput(map[string]RebaseComparison{"a1": {Same: true}, "b1": {Same: true}}, &queries)
	in.Approved = nil
	if got, err := (rebaseCarry{}).Skip(context.Background(), in); err != nil || !reflect.DeepEqual(got, ReviewSkipDecision{}) {
		t.Fatalf("not approved: %+v, %v", got, err)
	}
	in.Approved = map[int]store.ReviewLoopPR{7: approvedStack[7]} // #8 was added after the approval
	if got, err := (rebaseCarry{}).Skip(context.Background(), in); err != nil || !reflect.DeepEqual(got, ReviewSkipDecision{}) {
		t.Fatalf("a layer never approved: %+v, %v", got, err)
	}
}

func TestRebaseCarrySaysWhenGitHubDidNotAnswer(t *testing.T) {
	t.Parallel()
	var queries []RebaseQuery
	in := rebaseSkipInput(nil, &queries)
	down := errors.New("502")
	in.GitHub = rebaseGitHub{err: down}
	_, err := rebaseCarry{}.Skip(context.Background(), in)
	var unread *ReviewSkipUnreadError
	if !errors.As(err, &unread) || unread.PR != 7 || !errors.Is(err, down) {
		t.Fatalf("err = %v, want GitHub's for #7", err)
	}
}

func TestLastPostedPassIsTheBaselineOfALaterPass(t *testing.T) {
	t.Parallel()
	passes := []store.HandoffReviewPass{
		{Pass: 1, State: ReviewPassPosted},
		{Pass: 2, State: ReviewPassPosted},
		{Pass: 3, State: ReviewPassUnable},
		{Pass: 4, State: ReviewPassDiscarded},
		{Pass: 5, State: ReviewPassReviewing},
	}
	for _, tc := range []struct{ pass, want int }{{1, 0}, {2, 1}, {3, 2}, {5, 2}, {6, 2}} {
		in := ReviewBaselineInput{ReviewStageInput: ReviewStageInput{Pass: tc.pass}, Passes: passes}
		got, err := lastPostedPassBaseline{}.Baseline(context.Background(), in)
		if err != nil || !reflect.DeepEqual(got, ReviewBaseline{Pass: tc.want}) {
			t.Fatalf("pass %d: baseline %+v, %v; want pass %d", tc.pass, got, err, tc.want)
		}
	}
}

// runnerAgents is the agent service as a reviewer runner sees it: a
// saved conversation to resume, or none, and the spawns it was asked for.
type runnerAgents struct {
	saved  *TaskResumeSession
	spawns *[]AgentSpawnOptions
	fail   error
}

func (a runnerAgents) SpawnAgent(_ context.Context, _ string, _, _ int, opts ...AgentSpawnOptions) error {
	if a.fail != nil {
		return a.fail
	}
	*a.spawns = append(*a.spawns, opts[0])
	return nil
}

func (a runnerAgents) GetAgentSessionInSlot(context.Context, string, string) (*store.AgentSession, error) {
	return &store.AgentSession{ExecutionID: "ex-1"}, nil
}

func (a runnerAgents) GetTaskResumeSessionInSlot(context.Context, string, string, string) (*TaskResumeSession, error) {
	return a.saved, nil
}

func runnerInput(pass int, agents runnerAgents) ReviewRunnerInput {
	return ReviewRunnerInput{
		ReviewStageInput: ReviewStageInput{Pass: pass, Settings: ReviewPassSettings{Agent: "claude-code"}, Dir: "/checkout"},
		Brief:            "# Review pass\n", Card: "card-1", Agents: agents,
	}
}

func TestTheAgentRunnerStartsAFreshReviewerForPassOne(t *testing.T) {
	t.Parallel()
	var spawns []AgentSpawnOptions
	agents := runnerAgents{saved: &TaskResumeSession{ID: "conv-1"}, spawns: &spawns}
	h, err := agentReviewerRunner{}.StartReviewer(context.Background(), runnerInput(1, agents))
	if err != nil || h != (ReviewerHandle{ExecutionID: "ex-1"}) {
		t.Fatalf("handle %+v, %v", h, err)
	}
	if len(spawns) != 1 || spawns[0].Assignment != "# Review pass\n" || spawns[0].SessionPolicy != "" || spawns[0].Slot != SlotReviewer ||
		spawns[0].WorkingDir != "/checkout" || !spawns[0].ReadOnlyCheckout {
		t.Fatalf("spawned %+v", spawns)
	}
}

func TestTheAgentRunnerResumesALaterPassesReviewer(t *testing.T) {
	t.Parallel()
	var spawns []AgentSpawnOptions
	agents := runnerAgents{saved: &TaskResumeSession{ID: "conv-1", StorageDir: "/store"}, spawns: &spawns}
	h, err := agentReviewerRunner{}.StartReviewer(context.Background(), runnerInput(2, agents))
	if err != nil || h != (ReviewerHandle{ExecutionID: "ex-1", Resumed: true}) {
		t.Fatalf("handle %+v, %v", h, err)
	}
	if len(spawns) != 1 || spawns[0].ResumeSessionID != "conv-1" || spawns[0].Prompt != "# Review pass\n" || spawns[0].Assignment != "" {
		t.Fatalf("spawned %+v", spawns)
	}
}

// A review part resumes only the conversation its baseline part left: when
// the slot's newest saved conversation is another execution's (a later
// pass's part of another group used the slot), it starts fresh on its full
// brief (LEG-1099).
func TestAPartResumesOnlyItsBaselinePartsConversation(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		saved  string
		resume bool
	}{{"ex-base", true}, {"ex-other", false}} {
		var spawns []AgentSpawnOptions
		agents := runnerAgents{saved: &TaskResumeSession{ID: "conv-1", ExecutionID: tc.saved}, spawns: &spawns}
		in := runnerInput(2, agents)
		in.Slot, in.ResumeExecution = "reviewer-2", "ex-base"
		h, err := agentReviewerRunner{}.StartReviewer(context.Background(), in)
		if err != nil || h.Resumed != tc.resume || len(spawns) != 1 || (spawns[0].ResumeSessionID == "conv-1") != tc.resume ||
			(spawns[0].Assignment == "# Review pass\n") == tc.resume {
			t.Fatalf("saved by %s: handle %+v, %v; spawned %+v", tc.saved, h, err, spawns)
		}
	}
}

func TestTheAgentRunnerBriefsAReviewerThatDiedAfresh(t *testing.T) {
	t.Parallel()
	var spawns []AgentSpawnOptions
	agents := runnerAgents{saved: &TaskResumeSession{ID: "conv-1"}, spawns: &spawns}
	in := runnerInput(2, agents)
	in.Again = true
	h, err := agentReviewerRunner{}.StartReviewer(context.Background(), in)
	if err != nil || h.Resumed || len(spawns) != 1 || spawns[0].ResumeSessionID != "" || spawns[0].Assignment != "# Review pass\n" {
		t.Fatalf("handle %+v, %v; spawned %+v", h, err, spawns)
	}
}

func TestTheAgentRunnerGivesBackASpawnThatFailed(t *testing.T) {
	t.Parallel()
	refused := errors.New("no tmux")
	in := runnerInput(1, runnerAgents{fail: refused})
	if _, err := (agentReviewerRunner{}).StartReviewer(context.Background(), in); !errors.Is(err, refused) {
		t.Fatalf("err = %v", err)
	}
}

func TestARecordedBaselineIsReadAndAnOlderPassComputesIt(t *testing.T) {
	t.Parallel()
	one := 0
	passes := []store.HandoffReviewPass{{Pass: 1, State: ReviewPassPosted}, {Pass: 2, BaselinePass: &one}}
	if got := recordedBaseline(passes[1], passes); got != 0 {
		t.Fatalf("recorded: %d, want 0", got)
	}
	passes[1].BaselinePass = nil
	if got := recordedBaseline(passes[1], passes); got != 1 {
		t.Fatalf("older pass: %d, want 1", got)
	}
}

func TestTheDeterminismHarnessRunsRebaseCarryAndLastPostedPass(t *testing.T) {
	t.Parallel()
	ran := checkReviewModulesDeterministic(t, BuiltinReviewModules().Modules(), reviewDeterminismFixture())
	held := map[ReviewModuleRef]bool{}
	for _, ref := range ran {
		held[ref] = true
	}
	for _, ref := range []ReviewModuleRef{{Stage: ReviewSkipStage, Name: "rebase-carry"}, {Stage: ReviewBaselineStage, Name: "last-posted-pass"}} {
		if !held[ref] {
			t.Errorf("the harness did not run %s", ref)
		}
	}
}
