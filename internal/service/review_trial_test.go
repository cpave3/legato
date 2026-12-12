package service

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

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

func TestAFixturePullsHeadMovesOnlyAfterAPostedPassWithBlockingFindings(t *testing.T) {
	t.Parallel()
	x := &trialFixture{commits: map[string]string{"head": "h0", "fix-1": "h1", "fix-2": "h2"},
		fixture: workflowengine.Fixture{Pushes: []workflowengine.FixturePush{{AfterPass: 2, Pull: 7, HeadRef: "fix-2"}, {AfterPass: 1, Pull: 7, HeadRef: "fix-1"}}}}
	pull := workflowengine.FixturePull{Number: 7, HeadRef: "head"}
	for _, c := range []struct {
		posted map[int]string
		want   string
	}{
		{map[int]string{}, "h0"},
		{map[int]string{1: VerdictClean}, "h0"},
		{map[int]string{1: VerdictChanges}, "h1"},
		{map[int]string{1: VerdictChanges, 2: VerdictChanges}, "h2"},
	} {
		if got := x.head(pull, c.posted); got != c.want {
			t.Fatalf("posted %v: head %s, want %s", c.posted, got, c.want)
		}
	}
	if !x.pushLeft(1) || x.pushLeft(3) {
		t.Fatal("pushLeft")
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
