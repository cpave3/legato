package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"strings"

	"github.com/cpave3/legato/internal/engine/store"
)

// The shadow reviewer (LEG-1092, spec LEG-1055 phase 3, decided in
// LEG-1059): a shadow pass's reviewer is an agent in its variant's slot,
// review-shadow-<variant>, on the loop's card, its execution marked shadow
// (so it is an eval's, shown in no list of the operator's), on a read-only
// throwaway checkout at the real pass's pins. It submits through
// submit_review, which goes to its shadow pass by its execution
// (review_shadow_submit.go), never to the real pass. Pass N+1 resumes the
// conversation of pass N when that shadow pass captured its review; after a
// skip, the shadow pass reviews in full and its reviewer starts fresh.

// ReviewShadowSlotPrefix begins every shadow reviewer's slot. It is not the
// reviewer slot's prefix (IsReviewerSlot): a shadow reviewer is never taken
// for the real pass's.
const ReviewShadowSlotPrefix = "review-shadow-"

// reviewShadowSlotMax is the longest slot name a slot may have (slotName).
const reviewShadowSlotMax = 32

// ReviewShadowSlot is a variant's shadow reviewer's slot:
// review-shadow-<variant>, or, for a variant whose name a slot cannot carry
// as it is (too long, or with '.', '_' or capitals), its first letters made
// safe and a hash of the whole name, so two variants never share one.
func ReviewShadowSlot(variant string) string {
	slot := ReviewShadowSlotPrefix + variant
	if slotName.MatchString(slot) {
		return slot
	}
	sum := sha256.Sum256([]byte(variant))
	hash := hex.EncodeToString(sum[:])[:8]
	safe := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			return r
		}
		return '-'
	}, strings.ToLower(variant))
	room := reviewShadowSlotMax - len(ReviewShadowSlotPrefix) - len(hash) - 1
	if len(safe) > room {
		safe = safe[:room]
	}
	return ReviewShadowSlotPrefix + safe + "-" + hash
}

// IsShadowReviewerSlot says a slot is a shadow reviewer's.
func IsShadowReviewerSlot(slot string) bool {
	rest, ok := strings.CutPrefix(slot, ReviewShadowSlotPrefix)
	return ok && rest != ""
}

// ShadowReviewerAgents is what the shadow reviewer asks of the agent
// service.
type ShadowReviewerAgents interface {
	SpawnAgent(ctx context.Context, taskID string, width, height int, opts ...AgentSpawnOptions) error
	SlotAgents
}

// NewShadowReviewer is the ShadowReviewer that starts each shadow pass's
// reviewer through the agent service.
func NewShadowReviewer(agents ShadowReviewerAgents) ShadowReviewer {
	return agentShadowReviewer{agents: agents}
}

type agentShadowReviewer struct {
	agents ShadowReviewerAgents
}

// StartShadowPass starts a shadow pass's reviewer: resumed in its slot's
// saved conversation when the pass reviews since a baseline its shadow
// review captured, else fresh on its prompt. An agent left in the slot is
// stopped first: only one shadow pass of a variant reviews at a time
// (ReviewShadowSkipBusy), so it is one whose pass already ended.
func (r agentShadowReviewer) StartShadowPass(ctx context.Context, run ShadowPassRun) (string, error) {
	slot := ReviewShadowSlot(run.Pass.VariantName)
	if session, err := r.agents.GetAgentSessionInSlot(ctx, run.Card, slot); err == nil && session != nil {
		if err := r.agents.KillAgentInSlot(ctx, run.Card, slot); err != nil {
			return "", fmt.Errorf("stopping the shadow reviewer left in %s: %w", slot, err)
		}
	}
	opts := shadowReviewerOptions(run, slot)
	opts.Start = StartReview
	if !r.resume(ctx, run, opts) {
		if err := r.agents.SpawnAgent(ctx, run.Card, 0, 0, opts); err != nil {
			return "", err
		}
	}
	session, err := r.agents.GetAgentSessionInSlot(ctx, run.Card, slot)
	if err != nil || session == nil || session.ExecutionID == "" {
		return "", errors.Join(errors.New("the shadow reviewer did not start"), err)
	}
	return session.ExecutionID, nil
}

// shadowReviewerOptions start a shadow reviewer on its prompt: a review's
// agent, unattended on a read-only, throwaway checkout, marked shadow. Its
// tokens are counted to a span of its own on no run (the real loop's
// usage never holds them), which its eval's budget counts by execution.
func shadowReviewerOptions(run ShadowPassRun, slot string) AgentSpawnOptions {
	settings := run.Settings
	return AgentSpawnOptions{Start: StartReview, AgentKind: settings.Agent, Model: settings.Model, Tier: settings.Tier, Account: settings.Account,
		AccountIdentity: settings.accountIdentity, Slot: slot, WorkingDir: run.Dir, Assignment: run.Prompt, Unattended: true,
		ReadOnlyCheckout: true, ThrowawayCheckout: true, ExecutionKind: store.ExecutionInteractive, EvalMark: store.ExecutionEvalShadow,
		Usage: &store.UsageSpan{TaskID: run.Card, Role: store.UsageRoleReviewer, Repo: run.Repo}}
}

// resume starts a later shadow pass's reviewer in the conversation its
// slot saved, as resumeReviewer does the real one's. False when the pass
// reviews in full (its first, or after a skip), there is no conversation,
// or it would not resume: a fresh reviewer starts instead.
func (r agentShadowReviewer) resume(ctx context.Context, run ShadowPassRun, opts AgentSpawnOptions) bool {
	if run.Pass.BaselinePass == 0 {
		return false
	}
	saved, err := r.agents.GetTaskResumeSessionInSlot(ctx, run.Card, opts.Slot, opts.AgentKind)
	if err != nil || saved == nil || saved.ID == "" {
		return false
	}
	opts.Start, opts.SessionPolicy, opts.ResumeSessionID, opts.ResumeStorageDir = StartReview, "resume", saved.ID, saved.StorageDir
	// The prompt is the conversation's next message (resumeReviewer).
	opts.Prompt, opts.Assignment = opts.Assignment, ""
	if err := r.agents.SpawnAgent(ctx, run.Card, 0, 0, opts); err != nil {
		log.Printf("evals: %s: resuming shadow reviewer %s for pass %d, starting a fresh one: %v", run.Card, opts.Slot, run.Pass.Pass, err)
		return false
	}
	return true
}

// withoutShadowReviewers leaves the shadow reviewers out of a list of
// agents (ListAgents): a shadow pass is an eval's, never the operator's
// work, so no agent list, board strip or count shows its reviewer, though
// it runs on the loop's card.
func withoutShadowReviewers(sessions []store.AgentSession) []store.AgentSession {
	out := sessions[:0:0]
	for _, s := range sessions {
		if !IsShadowReviewerSlot(s.Slot) {
			out = append(out, s)
		}
	}
	return out
}
