package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/cpave3/legato/internal/engine/store"
)

// The shadow reviewer (LEG-1092, spec LEG-1055 phase 3, decided in
// LEG-1059): a shadow pass's reviewer is an agent in its eval's variant's
// slot, review-shadow-<variant>-<hash> (ReviewShadowSlot), on the loop's
// card, its execution marked shadow (so it is an eval's, shown in no list of
// the operator's), on a read-only throwaway checkout at the real pass's pins. It submits through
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

// ReviewShadowSlot is the slot of one eval's variant's shadow reviewer:
// review-shadow-<variant>-<hash>, the variant's name made safe for a slot
// (lower case, letters and digits, cut short) and 8 hex of the SHA-256 of
// the eval's and the variant's names. Two evals with a variant of one name
// therefore never share a slot, nor do two variants whose safe names agree.
func ReviewShadowSlot(eval, variant string) string {
	return reviewShadowSlot(eval, variant, "")
}

// ReviewShadowPartSlot is the slot of part n of an eval's variant's shadow
// pass of several parts (LEG-1100): review-shadow-<variant>-<hash>-<n>, the
// variant's name made safe and hashed as ReviewShadowSlot does.
func ReviewShadowPartSlot(eval, variant string, n int) string {
	return reviewShadowSlot(eval, variant, "-"+strconv.Itoa(n))
}

// reviewShadowSlot is review-shadow-<variant>-<hash><suffix>.
func reviewShadowSlot(eval, variant, suffix string) string {
	sum := sha256.Sum256([]byte(eval + "\x00" + variant))
	hash := hex.EncodeToString(sum[:])[:8]
	safe := strings.Trim(strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			return r
		}
		return '-'
	}, strings.ToLower(variant)), "-")
	room := reviewShadowSlotMax - len(ReviewShadowSlotPrefix) - len(hash) - 1 - len(suffix)
	if len(safe) > room {
		safe = strings.TrimRight(safe[:room], "-")
	}
	if safe == "" {
		return ReviewShadowSlotPrefix + hash + suffix
	}
	return ReviewShadowSlotPrefix + safe + "-" + hash + suffix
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
	slot := run.Slot
	if slot == "" {
		slot = ReviewShadowSlot(run.Trial.EvalName, run.Pass.VariantName)
	}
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

// shadowReviewerOptions start a shadow reviewer on its prompt as the real
// reviewer starts (reviewerSpawnOptions: a review's agent, unattended on a
// read-only, throwaway checkout), marked shadow. Its tokens are counted to
// a span of its own on no run (the real loop's usage never holds them),
// which its eval's budget counts by execution.
func shadowReviewerOptions(run ShadowPassRun, slot string) AgentSpawnOptions {
	opts := reviewerSpawnOptions(ReviewRunnerInput{ReviewStageInput: ReviewStageInput{Settings: run.Settings, Dir: run.Dir},
		Brief: run.Prompt, Slot: slot, Usage: &store.UsageSpan{TaskID: run.Card, Role: store.UsageRoleReviewer, Repo: run.Repo}})
	opts.EvalMark = store.ExecutionEvalShadow
	return opts
}

// resume starts a later shadow pass's reviewer in the conversation its
// slot saved, as resumeReviewer does the real one's. False when the pass
// reviews in full (its first, or after a skip), a part carries over no
// baseline part (Fresh), there is no conversation, or it would not
// resume: a fresh reviewer starts instead.
func (r agentShadowReviewer) resume(ctx context.Context, run ShadowPassRun, opts AgentSpawnOptions) bool {
	if run.Pass.BaselinePass == 0 || run.Fresh {
		return false
	}
	return resumeReviewer(ctx, r.agents, run.Card, run.Pass.Pass, run.Settings, opts, run.ResumeExecution)
}

// StopShadowReviewer stops the shadow reviewer in a slot of card
// (shadowReviewerStopper): a part's, when another part of its shadow pass
// could not start.
func (r agentShadowReviewer) StopShadowReviewer(ctx context.Context, card, slot string) error {
	return r.agents.KillAgentInSlot(ctx, card, slot)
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
