package service

import (
	"cmp"
	"context"
	"log"

	"github.com/cpave3/legato/internal/engine/store"
)

// agentReviewerRunner is legato-v1's Reviewer runner (LEG-1067): the
// reviewer is an agent in the reviewer slot of the loop's card, resumed in
// the conversation the slot saved from pass 2 on, else started fresh; a
// reviewer that died is briefed once more, fresh. A review part's reviewer
// runs in its own slot (LEG-1098), resumed in the conversation that slot
// saved when it carries over the baseline pass's part of the same group
// key and that part's reviewer saved it last, else fresh (Fresh,
// ResumeExecution: LEG-1099). It returns a handle: the
// submission still arrives through submit_review, and the loop watches the
// reviewer (watchReviewer).
type agentReviewerRunner struct{}

func (agentReviewerRunner) StartReviewer(ctx context.Context, in ReviewRunnerInput) (ReviewerHandle, error) {
	opts := reviewerSpawnOptions(in)
	var h ReviewerHandle
	if !in.Again && !in.Fresh {
		h.Resumed = resumeReviewer(ctx, in.Agents, in.Card, in.Pass, in.Settings, opts, in.ResumeExecution)
	}
	if !h.Resumed {
		if err := in.Agents.SpawnAgent(ctx, in.Card, 0, 0, opts); err != nil {
			return ReviewerHandle{}, err
		}
	}
	if session, err := in.Agents.GetAgentSessionInSlot(ctx, in.Card, opts.Slot); err == nil && session != nil {
		h.ExecutionID = session.ExecutionID
	}
	return h, nil
}

// reviewerSpawnOptions start a reviewer on its brief: unattended, in the
// author's checkout, read-only and thrown away.
func reviewerSpawnOptions(in ReviewRunnerInput) AgentSpawnOptions {
	settings := in.Settings
	opts := AgentSpawnOptions{Start: StartReview, AgentKind: settings.Agent, Model: settings.Model, Tier: settings.Tier, Account: settings.Account,
		AccountIdentity: settings.accountIdentity, Slot: cmp.Or(in.Slot, SlotReviewer), WorkingDir: in.Dir, Assignment: in.Brief, Unattended: true,
		ReadOnlyCheckout: true, ThrowawayCheckout: true, ExecutionKind: store.ExecutionInteractive, Usage: in.Usage}
	if _, trial := TrialReviewRun(in.Loop.Repo); trial {
		// A pure trial's reviewer is the trial's agent (LEG-1088): marked,
		// so it is contained as every trial agent is.
		opts.EvalMark = store.ExecutionEvalTrial
	}
	return opts
}

// resumeReviewer starts a later pass's reviewer on card, in the
// conversation the card's reviewer slot (opts.Slot) saved, so it
// remembers what it read and decided. False when there is none, when
// resumeExecution is set and another execution saved it last, or it would
// not resume: a fresh reviewer starts instead.
func resumeReviewer(ctx context.Context, agents ReviewerAgents, card string, pass int, settings ReviewPassSettings, opts AgentSpawnOptions, resumeExecution string) bool {
	if pass < 2 {
		return false
	}
	saved, err := agents.GetTaskResumeSessionInSlot(ctx, card, opts.Slot, settings.Agent)
	if err != nil || saved == nil || saved.ID == "" {
		return false
	}
	if resumeExecution != "" && saved.ExecutionID != resumeExecution {
		return false
	}
	opts.Start, opts.SessionPolicy, opts.ResumeSessionID, opts.ResumeStorageDir = StartReview, "resume", saved.ID, saved.StorageDir
	// A resumed launch sends no kickoff for an assignment (and Chimera's
	// resume drops --prompt), but every tool is sent its prompt: the
	// brief is the conversation's next message.
	opts.Prompt, opts.Assignment = opts.Assignment, ""
	if err := agents.SpawnAgent(ctx, card, 0, 0, opts); err != nil {
		log.Printf("review passes: %s: resuming the reviewer for pass %d, starting a fresh one: %v", card, pass, err)
		return false
	}
	return true
}

// runReviewer runs the loop's Reviewer runner.
func runReviewer(ctx context.Context, preset ResolvedReviewPreset, in ReviewRunnerInput) (ReviewerHandle, error) {
	module, err := stageModule[ReviewerRunner](preset, ReviewerRunnerStage)
	if err != nil {
		return ReviewerHandle{}, err
	}
	return module.StartReviewer(ctx, in)
}

// reviewGroupOf is a re-briefed pass of one part's group: every layer it
// pinned, as its one reviewer reviews them.
func reviewGroupOf(pinned []store.HandoffReviewPR) ReviewGroup {
	g := ReviewGroup{Name: ReviewGroupAll}
	for _, pr := range pinned {
		g.PRs = append(g.PRs, pr.Number)
	}
	return g
}
