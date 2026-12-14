package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
	"github.com/cpave3/legato/internal/storetest"
)

func TestATrialRepositoryNamesItsRunAndNoGitHubAccount(t *testing.T) {
	t.Parallel()
	repo := TrialReviewRepo("wr-abc", "acme/widget")
	if repo != "eval.wr-abc/widget" {
		t.Fatalf("repo = %s", repo)
	}
	if run, ok := TrialReviewRun(repo); !ok || run != "wr-abc" {
		t.Fatalf("run = %q, %v", run, ok)
	}
	for _, real := range []string{"acme/widget", "eval/widget", "evaluate.x/widget", ""} {
		if _, ok := TrialReviewRun(real); ok {
			t.Fatalf("%q read as a trial's", real)
		}
	}
}

func TestReviewPublisherRefusesATrialRepositoryBeforeAnyRequest(t *testing.T) {
	t.Parallel()
	// No credential channels at all: a request would panic, so a refusal
	// is the publisher stopping first.
	p := &ReviewPublisher{}
	ctx := context.Background()
	repo := TrialReviewRepo("wr-abc", "acme/widget")
	if _, _, err := p.PullRequest(ctx, repo, 7); !errors.Is(err, ErrTrialRepo) {
		t.Fatalf("PullRequest: %v", err)
	}
	if _, err := p.PostReview(ctx, ReviewPost{Repo: repo, Number: 7, Event: ReviewComment, Marker: "m"}); !errors.Is(err, ErrTrialRepo) {
		t.Fatalf("PostReview: %v", err)
	}
	if _, err := p.MarkReady(ctx, repo, 7); !errors.Is(err, ErrTrialRepo) {
		t.Fatalf("MarkReady: %v", err)
	}
	if _, err := p.WatchSession(repo).Watch(ctx, []int{7}); !errors.Is(err, ErrTrialRepo) {
		t.Fatalf("Watch: %v", err)
	}
}

// A push follows its pass whatever the verdict: a clean pass's push moves
// the head too, so the confirm sees it moved and a new pass reviews it.
func TestAFixturePullsHeadMovesAfterEachPostedPass(t *testing.T) {
	t.Parallel()
	x := &trialFixture{commits: map[string]string{"head": "h0", "fix-1": "h1", "fix-2": "h2"},
		fixture: workflowengine.Fixture{Pushes: []workflowengine.FixturePush{{AfterPass: 2, Pull: 7, HeadRef: "fix-2"}, {AfterPass: 1, Pull: 7, HeadRef: "fix-1"}}}}
	pull := workflowengine.FixturePull{Number: 7, HeadRef: "head"}
	for _, c := range []struct {
		posted map[int]string
		want   string
	}{
		{map[int]string{}, "h0"},
		{map[int]string{1: VerdictClean}, "h1"},
		{map[int]string{1: VerdictChanges}, "h1"},
		{map[int]string{1: VerdictChanges, 2: VerdictClean}, "h2"},
	} {
		if got := x.head(pull, c.posted); got != c.want {
			t.Fatalf("posted %v: head %s, want %s", c.posted, got, c.want)
		}
	}
	if !x.pushLeft(1, []int{7}) || x.pushLeft(3, []int{7}) {
		t.Fatal("pushLeft")
	}
}

// A push with a base_ref is a rebase (LEG-1102): the pull's base moves
// with its head, once the pass before it is posted.
func TestAFixturePushWithABaseRefMovesThePullsBase(t *testing.T) {
	t.Parallel()
	x := &trialFixture{commits: map[string]string{"main": "m0", "main-2": "m2", "head": "h0", "rebased": "h1"},
		fixture: workflowengine.Fixture{Pushes: []workflowengine.FixturePush{{AfterPass: 1, Pull: 7, BaseRef: "main-2", HeadRef: "rebased"}}}}
	pull := workflowengine.FixturePull{Number: 7, BaseRef: "main", HeadRef: "head"}
	for _, c := range []struct {
		posted     map[int]string
		base, head string
	}{
		{map[int]string{}, "m0", "h0"},
		{map[int]string{1: VerdictClean}, "m2", "h1"},
		{map[int]string{1: VerdictChanges}, "m2", "h1"},
	} {
		if base, head := x.base(pull, c.posted), x.head(pull, c.posted); base != c.base || head != c.head {
			t.Fatalf("posted %v: base %s head %s, want %s %s", c.posted, base, head, c.base, c.head)
		}
	}
}

func TestOnlyAPureTrialRunsTheReviewLoopSteps(t *testing.T) {
	t.Parallel()
	for _, stepType := range []string{ReviewOpenStepType, ReviewPassStepType, ReviewWaitStepType, ReviewCloseStepType, ReviewReadyStepType} {
		d, ok := ShadowDeclarationOf(stepType)
		if !ok || d.Mode != ShadowRefuse || d.Pure != ShadowReal {
			t.Fatalf("%s: %+v", stepType, d)
		}
	}
	// The inline step and the brief stay refused in both.
	for _, stepType := range []string{ReviewPassesStepType, ReviewBriefStepType} {
		if d, _ := ShadowDeclarationOf(stepType); d.Pure != "" {
			t.Fatalf("%s runs in a pure trial", stepType)
		}
	}
}

// pureReviewTrial is a pure trial whose run is runID, on a fixture of
// acme/widget's #7.
func pureReviewTrial(t *testing.T, db *store.Store, runID string) {
	t.Helper()
	e := workflowengine.Eval{Name: "review", Cases: []workflowengine.EvalCase{{Name: "one", Fixture: workflowengine.Fixture{Repo: "acme/widget", Ref: "main",
		Pulls: []workflowengine.FixturePull{{Number: 7, BaseRef: "main", HeadRef: "pr-7"}}}}}}
	data, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.InsertEvalTrial(context.Background(), store.EvalTrial{ID: "et-1", EvalName: "review", EvalJSON: string(data), Mode: store.TrialPure,
		Status: store.EvalTrialPending, CaseName: "one", Repeat: 1, WorldDir: t.TempDir(), RunID: &runID}); err != nil {
		t.Fatal(err)
	}
}

func TestAPureTrialsOpenStepReviewsItsFixtureWithNoAuthorAgentStewardOrBrief(t *testing.T) {
	t.Parallel()
	db := storetest.New(t)
	pureReviewTrial(t, db, "wr-1")
	run := store.WorkflowRun{ID: "wr-1", TrialMode: store.TrialPure}
	ctx := context.Background()

	step := ResolvedWorkflowStep{RunID: "wr-1", Type: ReviewOpenStepType, With: map[string]any{"repo": "acme/widget", "pr_number": 7, "brief": ""}}
	if err := placeReviewInTrial(ctx, db, run, &step); err != nil {
		t.Fatal(err)
	}
	if step.With["repo"] != "eval.wr-1/widget" || step.With["brief"] != false || step.With["human_gate"] != HumanGateNone {
		t.Fatalf("with = %v", step.With)
	}
	// Read again by the run caller: the same.
	if err := placeReviewInTrial(ctx, db, run, &step); err != nil || step.With["repo"] != "eval.wr-1/widget" {
		t.Fatalf("again: %v, %v", err, step.With)
	}
	for name, with := range map[string]map[string]any{
		"another repository": {"repo": "acme/other", "pr_number": 7},
		"an agent author":    {"repo": "acme/widget", "pr_number": 7, "agent_author": true},
		"a steward":          {"repo": "acme/widget", "pr_number": 7, "steward": "true"},
		"a brief":            {"repo": "acme/widget", "pr_number": 7, "brief": true},
	} {
		step := ResolvedWorkflowStep{RunID: "wr-1", Type: ReviewOpenStepType, With: with}
		var refused *WorkflowStepError
		if err := placeReviewInTrial(ctx, db, run, &step); !errors.As(err, &refused) || refused.Code != WorkflowStepShadowRefused {
			t.Fatalf("%s: %v", name, err)
		}
	}
	// No trial: nothing changes.
	plain := ResolvedWorkflowStep{RunID: "wr-2", Type: ReviewOpenStepType, With: map[string]any{"repo": "acme/widget"}}
	if err := placeReviewInTrial(ctx, db, store.WorkflowRun{ID: "wr-2"}, &plain); err != nil || plain.With["repo"] != "acme/widget" {
		t.Fatalf("plain: %v, %v", err, plain.With)
	}
}

func TestATrialsReviewerIsMarkedAsTheTrialsAgent(t *testing.T) {
	t.Parallel()
	trial := reviewerSpawnOptions(ReviewRunnerInput{ReviewStageInput: ReviewStageInput{Loop: ReviewLoop{Repo: "eval.wr-1/widget"}}})
	real := reviewerSpawnOptions(ReviewRunnerInput{ReviewStageInput: ReviewStageInput{Loop: ReviewLoop{Repo: "acme/widget"}}})
	if trial.EvalMark != store.ExecutionEvalTrial || real.EvalMark != "" {
		t.Fatalf("trial %q, real %q", trial.EvalMark, real.EvalMark)
	}
}

func TestTheCapturePublisherIsABuiltinModuleOutsideLegatoV1(t *testing.T) {
	t.Parallel()
	m, ok := BuiltinReviewModules().Lookup(ReviewPublisherStage, ReviewPublisherCapture)
	if !ok || m.Version != 1 || m.Deterministic {
		t.Fatalf("capture = %+v, %v", m, ok)
	}
	if legatoV1Resolved().Module(ReviewPublisherStage).Name != "github" {
		t.Fatal("legato-v1's publisher is not github")
	}
	if _, err := (captureReviewPublisher{}).Publish(context.Background(), ReviewPublishInput{}); !errors.Is(err, ErrNoCaptureSink) {
		t.Fatalf("with no sink: %v", err)
	}
}

func TestACapturedReviewsFindingsAreReadAtTheStepsEffects(t *testing.T) {
	t.Parallel()
	post := ReviewPost{Repo: "eval.wr-1/widget", Number: 7, CommitID: "abc", Event: ReviewComment, Summary: "One problem.", Marker: "rl-1/pass-1/pr-7",
		Findings: []ReviewPostFinding{{Title: "A bug", Body: "It breaks.", Place: &ReviewPlace{Path: "a.go", Line: 11}}, {Title: "Elsewhere", Body: "No line."}}}
	standIn := runReviewCapture{runID: "wr-1"}.standIn(post)
	if len(standIn.Inline) != 1 || standIn.Inline[0] != 0 || len(standIn.CommentIDs) != 1 || standIn.ID <= 0 {
		t.Fatalf("stand-in %+v", standIn)
	}
	data, err := json.Marshal(reviewCapturePayload(post))
	if err != nil {
		t.Fatal(err)
	}
	effects := []store.WorkflowStepEffect{{RunID: "wr-1", Path: "review/0/pass", Effect: capturedReviewEffect(post), State: store.WorkflowEffectCaptured,
		Provider: "github", Key: post.Marker, Payload: string(data)}}
	view := &store.WorkflowRunView{Run: store.WorkflowRun{ID: "wr-1", TrialMode: store.TrialPure},
		Steps: []store.WorkflowStep{{RunID: "wr-1", Path: "review/0/pass", StepID: "pass", ExecutorType: ReviewPassStepType, Status: "succeeded", LatestAttempt: 1}}}
	facts := &scoreFacts{run: view.Run, view: view, effects: effects}
	pass, _ := facts.stepsRoot(scoreTarget{})["pass"].(map[string]any)
	list, _ := pass["effects"].([]any)
	if len(list) != 1 {
		t.Fatalf("steps.pass.effects = %v", pass["effects"])
	}
	payload, _ := list[0].(map[string]any)["payload"].(map[string]any)
	findings, _ := payload["findings"].([]any)
	if len(findings) != 2 || findings[0].(map[string]any)["path"] != "a.go" || findings[0].(map[string]any)["title"] != "A bug" {
		t.Fatalf("payload = %v", payload)
	}
}

// fixtureGit resolves every ref to "c-"+ref, after waiting on block for a
// world it names.
type fixtureGit struct {
	ReviewFixtureGit
	block map[string]chan struct{}
}

func (g fixtureGit) ResolveFixtureRef(ctx context.Context, dir, ref string) (string, error) {
	if ch, ok := g.block[dir]; ok {
		select {
		case <-ch:
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	return "c-" + ref, nil
}

// pureReviewTrialIn is pureReviewTrial with its trial ID and world.
func pureReviewTrialIn(t *testing.T, db *store.Store, trialID, runID, world string) {
	t.Helper()
	e := workflowengine.Eval{Name: "review", Cases: []workflowengine.EvalCase{{Name: "one", Fixture: workflowengine.Fixture{Repo: "acme/widget", Ref: "main",
		Pulls: []workflowengine.FixturePull{{Number: 7, BaseRef: "main", HeadRef: "pr-7"}}}}}}
	data, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.InsertEvalTrial(context.Background(), store.EvalTrial{ID: trialID, EvalName: "review-" + trialID, EvalJSON: string(data), Mode: store.TrialPure,
		Status: store.EvalTrialPending, CaseName: "one", Repeat: 1, WorldDir: world, RunID: &runID}); err != nil {
		t.Fatal(err)
	}
}

func TestAFixtureIsReadOnlyUnderItsTrialRepositorysExactName(t *testing.T) {
	t.Parallel()
	db := storetest.New(t)
	pureReviewTrialIn(t, db, "et-1", "wr-1", t.TempDir())
	f := newReviewFixtures(db, fixtureGit{})
	ctx := context.Background()
	if _, err := f.of(ctx, "eval.wr-1/other"); err == nil {
		t.Fatal("a trial's fixture read under another repository's name")
	}
	got, err := f.of(ctx, "eval.wr-1/widget")
	if err != nil || got.commits["pr-7"] != "c-pr-7" {
		t.Fatalf("fixture %+v, %v", got, err)
	}
	// Cached now: a wrong name is still refused.
	if _, err := f.of(ctx, "eval.wr-1/other"); err == nil {
		t.Fatal("a cached fixture read under another repository's name")
	}
}

func TestAFixtureIsForgottenWhenItsRunEnds(t *testing.T) {
	t.Parallel()
	db := storetest.New(t)
	pureReviewTrialIn(t, db, "et-1", "wr-1", t.TempDir())
	f := newReviewFixtures(db, fixtureGit{})
	ctx := context.Background()
	if _, err := f.of(ctx, "eval.wr-1/widget"); err != nil {
		t.Fatal(err)
	}
	f.forget("wr-1")
	f.mu.Lock()
	n := len(f.got)
	f.mu.Unlock()
	if n != 0 {
		t.Fatalf("%d fixtures kept after their run ended", n)
	}
}

func TestOneTrialsFixtureReadDoesNotWaitOnAnothers(t *testing.T) {
	t.Parallel()
	db := storetest.New(t)
	slow, fast := t.TempDir(), t.TempDir()
	pureReviewTrialIn(t, db, "et-1", "wr-1", slow)
	pureReviewTrialIn(t, db, "et-2", "wr-2", fast)
	block := make(chan struct{})
	defer close(block)
	f := newReviewFixtures(db, fixtureGit{block: map[string]chan struct{}{slow: block}})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	go func() { _, _ = f.of(ctx, "eval.wr-1/widget") }()
	// Let the slow read start and hold whatever it holds.
	time.Sleep(50 * time.Millisecond)
	done := make(chan error, 1)
	go func() {
		_, err := f.of(ctx, "eval.wr-2/widget")
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the fast trial's fixture read waited on the slow one's")
	}
}

func TestAPushForAPullTheLoopDoesNotReviewLeavesNothingToDo(t *testing.T) {
	t.Parallel()
	x := &trialFixture{fixture: workflowengine.Fixture{Pushes: []workflowengine.FixturePush{{AfterPass: 1, Pull: 8, HeadRef: "fix"}}}}
	if x.pushLeft(1, []int{7}) {
		t.Fatal("a push for #8 counted for a loop on #7")
	}
	if !x.pushLeft(1, []int{7, 8}) {
		t.Fatal("a push for #8 not counted for a loop on #7 and #8")
	}
}

// trialOpenCaller is a run caller with no reviewer App (no GitHub), on an
// engine with review passes on, reading fixtures with git.
func trialOpenCaller(db *store.Store, git ReviewFixtureGit) *ReviewRunCaller {
	engine := NewReviewPassService(db, ReviewPassOptions{FixtureGit: git, Config: func() ReviewPassConfig { return ReviewPassConfig{Enabled: true} }})
	return NewReviewRunCaller(engine, ReviewRunOptions{Clones: ReviewRunRepositories{}})
}

func TestAPureTrialsLoopOpensWithNoReviewerApp(t *testing.T) {
	t.Parallel()
	db := storetest.New(t)
	pureReviewTrialIn(t, db, "et-1", "wr-1", t.TempDir())
	c := trialOpenCaller(db, fixtureGit{})
	ctx := context.Background()
	step := ResolvedWorkflowStep{RunID: "wr-1", TaskID: "task-1", Type: ReviewOpenStepType}
	// #9 is not in the fixture: the open gets as far as reading it.
	_, err := c.open(ctx, step, reviewOpenInput{Repo: "eval.wr-1/widget", PRs: []int{9}})
	var refused *WorkflowStepError
	if err == nil || errors.As(err, &refused) || !strings.Contains(err.Error(), "no pull request #9") {
		t.Fatalf("a trial's open with no reviewer App: %v", err)
	}
	// A real repository still needs the App.
	if _, err := c.open(ctx, ResolvedWorkflowStep{RunID: "wr-2", TaskID: "task-2", Type: ReviewOpenStepType},
		reviewOpenInput{Repo: "acme/widget", PRs: []int{9}}); !errors.As(err, &refused) || refused.Code != ReviewRefusalPassesOff {
		t.Fatalf("a real repository with no reviewer App: %v", err)
	}
}

// unreadableGit finds no fixture ref.
type unreadableGit struct{ ReviewFixtureGit }

func (unreadableGit) ResolveFixtureRef(context.Context, string, string) (string, error) {
	return "", errors.New("the trial's clone has no pr-7")
}

func TestAnUnreadableFixtureIsRefusedAsTheFixturesNotTheApps(t *testing.T) {
	t.Parallel()
	db := storetest.New(t)
	pureReviewTrialIn(t, db, "et-1", "wr-1", t.TempDir())
	c := trialOpenCaller(db, unreadableGit{})
	_, err := c.open(context.Background(), ResolvedWorkflowStep{RunID: "wr-1", TaskID: "task-1", Type: ReviewOpenStepType},
		reviewOpenInput{Repo: "eval.wr-1/widget", PRs: []int{7}})
	var refused *WorkflowStepError
	if !errors.As(err, &refused) || refused.Code != ReviewRefusalFixtureUnreadable || strings.Contains(err.Error(), "App") ||
		!strings.Contains(err.Error(), "no pr-7") {
		t.Fatalf("open: %v", err)
	}
}
