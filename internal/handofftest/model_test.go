package handofftest

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/service"
)

func TestHandoffAdvertisesModelFeatureAndPassesModelToWorkerLaunch(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	worker := StartWorker(t, WorkerOptions{Name: "vm-model"})
	main := NewMain(t, MainOptions{Clock: worker.Clock})
	paired := Pair(t, main, worker)

	if paired.Advert == nil || !slices.Contains(paired.Advert.Features, service.HandoffFeatureModel) {
		t.Fatalf("advert features = %v, want %s", paired.Advert, service.HandoffFeatureModel)
	}
	var claudeAdvert *service.HandoffAdvertAgent
	for i := range paired.Advert.Agents {
		if paired.Advert.Agents[i].Name == "claude-code" {
			claudeAdvert = &paired.Advert.Agents[i]
		}
	}
	if claudeAdvert == nil || claudeAdvert.Models == nil || !claudeAdvert.Models.SupportsSelection {
		t.Fatalf("claude advert models = %+v", claudeAdvert)
	}

	taskID, _ := localTask(t, main, "Ship feature on Opus", "", "")
	away, err := handOff(t, main, paired.InstanceID, taskID, func(r *service.TaskHandoffRequest) {
		r.AgentKind = "claude-code"
		r.Model = "anthropic/claude-opus-4-7"
	})
	if err != nil {
		t.Fatalf("handOff error = %v", err)
	}

	// Verify persisted handoff recorded the model and spawned with canonical model.
	h, err := worker.Store.OpenHandoffForTask(ctx, away.WorkerTaskID)
	if err != nil {
		t.Fatalf("OpenHandoffForTask: %v", err)
	}
	if h.AgentModel != "anthropic/claude-opus-4-7" {
		t.Fatalf("AgentModel = %q, want anthropic/claude-opus-4-7", h.AgentModel)
	}
	if h.AgentTier != "" {
		t.Fatalf("AgentTier = %q, want empty when model is explicitly chosen", h.AgentTier)
	}

	// Wait for agent launch on worker and verify --model claude-opus-4-7 reached the command.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if len(worker.Tmux.Typed("legato-"+away.WorkerTaskID)) > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	launched := strings.Join(worker.Tmux.Typed("legato-"+away.WorkerTaskID), "\n")
	if !strings.Contains(launched, "--model claude-opus-4-7") {
		t.Fatalf("worker launch command missing canonical --model: %q", launched)
	}
}

func TestHandoffRefusesInvalidModelOnWorkerAndOlderWorkerWithoutModelFeature(t *testing.T) {
	t.Parallel()
	// 1. Worker without HandoffFeatureModel fails with ErrWorkerTooOld.
	oldWorker := StartWorker(t, WorkerOptions{Name: "vm-old", Handler: withoutFeatures(service.HandoffFeatureModel)})
	main := NewMain(t, MainOptions{Clock: oldWorker.Clock})
	oldPaired := Pair(t, main, oldWorker)
	taskID, _ := localTask(t, main, "Needs model", "", "")

	_, err := handOff(t, main, oldPaired.InstanceID, taskID, func(r *service.TaskHandoffRequest) {
		r.AgentKind = "claude-code"
		r.Model = "claude-opus-4-7"
	})
	if !errors.Is(err, service.ErrWorkerTooOld) || !strings.Contains(err.Error(), "model") {
		t.Fatalf("older worker err = %v, want ErrWorkerTooOld mentioning model", err)
	}
	if cards := workerCards(t, oldWorker); len(cards) != 0 {
		t.Fatalf("older worker created cards despite refusal: %+v", cards)
	}

	// 2. Worker with model feature refuses invalid provider-qualified model without making a card.
	worker := StartWorker(t, WorkerOptions{Name: "vm-new"})
	paired := Pair(t, main, worker)
	_, err = handOff(t, main, paired.InstanceID, taskID, func(r *service.TaskHandoffRequest) {
		r.AgentKind = "claude-code"
		r.Model = "openai/gpt-5"
	})
	if err == nil || !strings.Contains(err.Error(), "openai") {
		t.Fatalf("invalid model handoff err = %v, want actionable refusal", err)
	}
	if cards := workerCards(t, worker); len(cards) != 0 {
		t.Fatalf("worker created cards despite invalid model: %+v", cards)
	}
}
