package service

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
)

const shadowViewWorkflow = `schema_version: 2
name: health-check
title: Health check
steps:
  - id: post
    type: chat.message.send
    with:
      bot: slack
      channel: C1
      text: Morning report
      buttons: [{label: Ack, value: ack}]
  - id: note
    type: task.note
    with: {task: "${{ workflow.task }}", body: done}
`

// shadowPair starts a primary run and a shadow of it, tied by their trial
// row as the eval's shadow start ties them.
func shadowPair(t *testing.T) (shadowFixture, *store.WorkflowRunView, *store.WorkflowRunView) {
	t.Helper()
	f := newShadowFixture(t, map[string]map[string]map[string]any{
		ChatSendStepType: {"post": {"message_id": "1700.1", "channel": "C1", "thread_id": "1700.1"}},
	}, ChatSendStepType, "task.note")
	ctx := context.Background()
	definition := parseControlWorkflow(t, shadowViewWorkflow)
	primary, err := f.svc.Start(ctx, definition, map[string]string{})
	if err != nil {
		t.Fatal(err)
	}
	shadow, err := f.svc.StartTrial(ctx, definition, map[string]string{}, store.TrialShadow)
	if err != nil {
		t.Fatal(err)
	}
	trial := store.EvalTrial{ID: "et-1", EvalName: "health", EvalDigest: "d1", Mode: store.TrialShadow, VariantName: "chimera",
		PrimaryRunID: primary.Run.ID, Status: store.EvalTrialPending}
	if err := f.store.InsertEvalTrial(ctx, trial); err != nil {
		t.Fatal(err)
	}
	if ok, err := f.store.SetEvalTrialRun(ctx, trial.ID, shadow.Run.ID); err != nil || !ok {
		t.Fatalf("set trial run: %v %v", ok, err)
	}
	return f, primary, shadow
}

// A shadow's run page names its primary, and each captured step carries
// what it would have sent beside what the primary's same step really did.
func TestAShadowsRunShowsItsPrimaryAndEachCapturedEffectBesideTheRealOne(t *testing.T) {
	t.Parallel()
	f, primary, shadow := shadowPair(t)
	view, err := f.svc.Show(context.Background(), shadow.Run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if view.ShadowOf == nil || view.ShadowOf.PrimaryRunID != primary.Run.ID || view.ShadowOf.Eval != "health" || view.ShadowOf.Variant != "chimera" {
		t.Fatalf("shadow_of = %+v, want the primary %s of eval health", view.ShadowOf, primary.Run.ID)
	}
	post := stepOf(t, view, "post")
	if post.Captured == nil {
		t.Fatalf("post has no captured effect: %+v", post)
	}
	var payload map[string]any
	if err := json.Unmarshal(post.Captured.Payload, &payload); err != nil {
		t.Fatal(err)
	}
	if payload["text"] != "Morning report" || post.Captured.Provider != "slack" || post.Captured.Effect != ChatSendStepType {
		t.Fatalf("captured = %+v (%v)", post.Captured, payload)
	}
	real := post.Captured.Primary
	if real == nil || real.RunID != primary.Run.ID || real.Status != "succeeded" {
		t.Fatalf("primary's effect = %+v", real)
	}
	var sent map[string]any
	if err := json.Unmarshal([]byte(real.ResolvedInputsJSON), &sent); err != nil || sent["text"] != "Morning report" {
		t.Fatalf("primary's sent inputs = %s (%v)", real.ResolvedInputsJSON, err)
	}
	if outputs := map[string]any{}; json.Unmarshal([]byte(real.OutputsJSON), &outputs) != nil || outputs["message_id"] != "1700.1" {
		t.Fatalf("primary's outputs = %s", real.OutputsJSON)
	}
	if note := stepOf(t, view, "note"); note.Captured != nil {
		t.Fatalf("a step that ran for real has no captured effect: %+v", note.Captured)
	}
}

// The primary's run page lists its shadows, a skipped one with its reason.
func TestAPrimarysRunListsItsShadows(t *testing.T) {
	t.Parallel()
	f, primary, shadow := shadowPair(t)
	ctx := context.Background()
	skipped := store.EvalTrial{ID: "et-2", EvalName: "other", EvalDigest: "d2", Mode: store.TrialShadow, VariantName: "codex",
		PrimaryRunID: primary.Run.ID, Status: store.EvalTrialSkipped, Reason: EvalSkipMaxConcurrent}
	if err := f.store.InsertEvalTrial(ctx, skipped); err != nil {
		t.Fatal(err)
	}
	view, err := f.svc.Show(ctx, primary.Run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if view.ShadowOf != nil {
		t.Fatalf("a primary is no shadow: %+v", view.ShadowOf)
	}
	if len(view.Shadows) != 2 {
		t.Fatalf("shadows = %+v", view.Shadows)
	}
	byEval := map[string]store.RunTrialLink{}
	for _, link := range view.Shadows {
		byEval[link.Eval] = link
	}
	if got := byEval["health"]; got.RunID != shadow.Run.ID || got.Status != store.EvalTrialApplied {
		t.Fatalf("health's shadow = %+v", got)
	}
	if got := byEval["other"]; got.RunID != "" || got.Status != store.EvalTrialSkipped || got.Reason != EvalSkipMaxConcurrent {
		t.Fatalf("other's shadow = %+v", got)
	}
	if post := stepOf(t, view, "post"); post.Captured != nil {
		t.Fatalf("the primary's step sent for real: %+v", post.Captured)
	}
}

// The runs list leaves eval trials out, or lists only them, when asked;
// by default it lists every run.
func TestTheRunsListLeavesTrialsOutWhenAsked(t *testing.T) {
	t.Parallel()
	f, primary, shadow := shadowPair(t)
	ctx := context.Background()
	ids := func(trials string) []string {
		runs, err := f.svc.ListRuns(ctx, store.WorkflowRunFilter{Trials: trials})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, run := range runs {
			out = append(out, run.ID)
		}
		return out
	}
	if got := ids(store.RunTrialsExclude); len(got) != 1 || got[0] != primary.Run.ID {
		t.Errorf("exclude = %v, want only the primary %s", got, primary.Run.ID)
	}
	if got := ids(store.RunTrialsOnly); len(got) != 1 || got[0] != shadow.Run.ID {
		t.Errorf("only = %v, want only the shadow %s", got, shadow.Run.ID)
	}
	if got := ids(store.RunTrialsAll); len(got) != 2 {
		t.Errorf("all = %v, want both", got)
	}
}
