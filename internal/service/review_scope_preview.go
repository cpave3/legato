package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/cpave3/legato/internal/engine/store"
)

// The review scope preview (LEG-1078): what a review pass would start
// with, from the deterministic review stages only (Skip, Baseline,
// Widening, File annotators, Partition and the Prompt sections), through
// the very functions a pass's start runs (decideSkip, decidePassStart,
// startBrief). It starts no reviewer and writes nothing to the store: no
// pass, no manifest, no fingerprints, no pins.

// ReviewScopePreview is a pass as it would start: its manifest and the
// prompt its reviewer would be given.
type ReviewScopePreview struct {
	Repo string `json:"repo"`
	// LoopID and TaskID are the loop previewed and the task that hosts it;
	// empty for a first pass of pull requests no loop reviews.
	LoopID string `json:"loop_id,omitempty"`
	TaskID string `json:"task_id,omitempty"`
	// Pass is the pass previewed: the loop's next, or 1.
	Pass   int                    `json:"pass"`
	PRs    []ReviewScopePreviewPR `json:"prs"`
	Preset string                 `json:"preset"`
	Digest string                 `json:"preset_digest"`
	// PresetOverride says the preset is not the loop's frozen one but the
	// one the preview was asked for.
	PresetOverride bool `json:"preset_override,omitempty"`
	// Skipped says the Skip stage would carry the loop's approval to the
	// new heads: no reviewer would run, and there is no prompt.
	Skipped  bool               `json:"skipped,omitempty"`
	Manifest ReviewPassManifest `json:"manifest"`
	Prompt   string             `json:"prompt,omitempty"`
}

// ReviewScopePreviewPR is a pull request the pass would pin.
type ReviewScopePreviewPR struct {
	Number  int    `json:"number"`
	Branch  string `json:"branch"`
	Base    string `json:"base"`
	HeadSHA string `json:"head_sha"`
	BaseSHA string `json:"base_sha,omitempty"`
	Title   string `json:"title"`
	URL     string `json:"url,omitempty"`
}

// reviewPreviewCaller is a caller that gives a loop's next pass's checkout
// and pull requests without changing either (Checkout's side effects left
// out): both built-in callers are.
type reviewPreviewCaller interface {
	PreviewCheckout(ctx context.Context, l ReviewLoop) (dir string, prs []ReviewGitHubPR, err error)
}

// ReviewScratchCloner makes a throwaway clone of a repository for the
// preview of a first pass: not a job clone, recorded nowhere, removed by
// the function it returns (RepositoryService.ScratchClone). The run
// caller's clones are one when they implement it.
type ReviewScratchCloner interface {
	ScratchClone(ctx context.Context, repo string) (dir string, remove func(), err error)
}

// ErrReviewPreviewUnavailable is a preview this Legato cannot make: no
// caller has the loop, or the run caller, GitHub or the repository cache
// is not wired.
var ErrReviewPreviewUnavailable = errors.New("the review scope preview is not available here")

// ErrReviewPreviewBusy is a preview of a pull request asked for while
// another runs in this process: each copies the repository, fetches and
// checks out a whole tree, so one runs at a time and the next is refused,
// not queued.
var ErrReviewPreviewBusy = errors.New("another review scope preview of a pull request is running; try again when it ends")

// PreviewLoop previews the next pass of the open loop loopID, at its pull
// requests' heads on GitHub now, with its history and baseline, under its
// frozen preset or, when preset names one, that preset.
func (s *ReviewPassService) PreviewLoop(ctx context.Context, loopID, preset string) (*ReviewScopePreview, error) {
	rec, err := OperatorReviewLoop(ctx, s.db, loopID)
	if err != nil {
		return nil, err
	}
	l, err := s.loop(ctx, rec.HostTask)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrReviewPreviewUnavailable, err)
	}
	previewer, ok := l.caller.(reviewPreviewCaller)
	if !ok {
		return nil, fmt.Errorf("%w: the loop's caller cannot preview", ErrReviewPreviewUnavailable)
	}
	loop, err := s.db.GetHandoffReview(ctx, l.TaskID)
	if err != nil {
		return nil, err
	}
	if loop == nil {
		loop = &store.HandoffReview{TaskID: l.TaskID, Settings: "{}"}
	}
	dir, prs, err := previewer.PreviewCheckout(ctx, l)
	if err != nil {
		return nil, fmt.Errorf("reading the loop's pull requests: %w", err)
	}
	if len(prs) == 0 {
		return nil, fmt.Errorf("review loop %s has no open pull request to review", loopID)
	}
	out, err := s.preview(ctx, l, loop, dir, prs, preset, false)
	if err != nil {
		return nil, err
	}
	out.LoopID, out.TaskID = rec.ID, rec.HostTask
	return out, nil
}

// PreviewPR previews a first pass of repo's pull request number: its
// stack as a review loop's scope would take it (stack or pr; "" is
// stack), read from GitHub, reviewed from a throwaway clone at the heads,
// removed before it returns. One runs at a time in a process; another is
// ErrReviewPreviewBusy.
func (s *ReviewPassService) PreviewPR(ctx context.Context, repo string, number int, scope, preset string) (*ReviewScopePreview, error) {
	if !s.previewing.TryLock() {
		return nil, ErrReviewPreviewBusy
	}
	defer s.previewing.Unlock()
	scope, err := reviewScope(map[string]any{"scope": scope})
	if err != nil {
		return nil, err
	}
	runs, github, clones, cloner, err := s.previewSources(ctx, repo)
	if err != nil {
		return nil, err
	}
	top, state, err := github.PullRequest(ctx, repo, number)
	if err != nil {
		return nil, fmt.Errorf("reading pull request #%d of %s: %w", number, repo, err)
	}
	if state != "open" {
		return nil, fmt.Errorf("pull request #%d of %s is %s: a review pass reviews an open pull request", number, repo, state)
	}
	top.Number = number
	stack, err := runs.runStack(ctx, repo, top, scope)
	if err != nil {
		return nil, err
	}
	// Each layer as a pass reads it (openRunPRs): by number, from GitHub.
	var prs []ReviewGitHubPR
	for _, p := range stack {
		pr, state, err := github.PullRequest(ctx, repo, p.Number)
		if err != nil {
			return nil, fmt.Errorf("reading pull request #%d of %s: %w", p.Number, repo, err)
		}
		if state == "open" {
			pr.Number = p.Number
			prs = append(prs, pr)
		}
	}
	dir, remove, err := cloner.ScratchClone(ctx, repo)
	if err != nil {
		return nil, fmt.Errorf("cloning %s: %w", repo, err)
	}
	defer remove()
	// Each layer at its head on its branch of the clone, bottom first, as
	// a run's Checkout puts them.
	local := reviewRunBranches(repo, prs)
	for i, pr := range prs {
		if err := clones.PullHead(ctx, repo, pr.Number); err != nil {
			return nil, fmt.Errorf("fetching the head of #%d: %w", pr.Number, err)
		}
		if err := clones.Reset(ctx, dir, local[pr.Number], pr.HeadSHA); err != nil {
			return nil, fmt.Errorf("checking out the head of #%d: %w", pr.Number, err)
		}
		prs[i].LocalBranch = local[pr.Number]
	}
	numbers := make([]int, 0, len(prs))
	for _, pr := range prs {
		numbers = append(numbers, pr.Number)
	}
	l := ReviewLoop{Repo: repo, PR: number, PRs: numbers, Name: reviewStackName(repo, numbers), caller: runs}
	return s.preview(ctx, l, &store.HandoffReview{Settings: "{}"}, dir, prs, preset, true)
}

// previewSources are what the preview of a first pass of repo reads
// GitHub and makes its clone through: the run caller's. The one place it
// names them.
func (s *ReviewPassService) previewSources(ctx context.Context, repo string) (*ReviewRunCaller, ReviewRunGitHub, ReviewRunClones, ReviewScratchCloner, error) {
	runs := s.runCaller()
	if runs == nil || runs.opts.GitHub == nil || runs.opts.Clones == nil {
		return nil, nil, nil, nil, fmt.Errorf("%w: review loops on pull requests are not wired", ErrReviewPreviewUnavailable)
	}
	// By repository, as every review loop's GitHub and clones are (LEG-1088).
	github, clones := runs.github(ctx, repo), runs.clones(ctx, repo)
	cloner, ok := clones.(ReviewScratchCloner)
	if !ok {
		return nil, nil, nil, nil, fmt.Errorf("%w: no throwaway clones", ErrReviewPreviewUnavailable)
	}
	return runs, github, clones, cloner, nil
}

// runCaller is the run caller registered with the engine, nil for none.
func (s *ReviewPassService) runCaller() *ReviewRunCaller {
	for _, c := range s.callers {
		if runs, ok := c.(*ReviewRunCaller); ok {
			return runs
		}
	}
	return nil
}

// preview runs a pass's start on the loop's checkout without writing it:
// the Skip stage, then (unless it skips) decidePassStart and startBrief.
// name is the preset asked for ("": the loop's frozen one, or for a first
// pass, which has no loop, the preset a loop would open with:
// review_passes.preset).
func (s *ReviewPassService) preview(ctx context.Context, l ReviewLoop, loop *store.HandoffReview, dir string, prs []ReviewGitHubPR, name string, first bool) (*ReviewScopePreview, error) {
	var override *ResolvedReviewPreset
	name = strings.TrimSpace(name)
	if name != "" || first {
		p, err := s.openPreset(ctx, name)
		if err != nil {
			return nil, err
		}
		if s.opts.ReviewModules != nil {
			if p, err = p.runFrom(s.opts.ReviewModules); err != nil {
				return nil, err
			}
		}
		override = &p
	}
	skip, _, approvedAtLast, err := s.decideSkip(ctx, l, loop, dir, prs, override)
	if err != nil {
		return nil, fmt.Errorf("the Skip stage: %w", err)
	}
	out := &ReviewScopePreview{Repo: l.Repo, Pass: loop.Pass + 1, PresetOverride: name != ""}
	for _, pr := range prs {
		out.PRs = append(out.PRs, ReviewScopePreviewPR{Number: pr.Number, Branch: pr.Branch, Base: pr.Base, HeadSHA: pr.HeadSHA, Title: pr.Title, URL: pr.URL})
	}
	if skip.Decision.Skip && approvedAtLast {
		// As carry records it: only the Skip stage ran.
		out.Skipped = true
		out.Manifest = newPassManifest(skip.preset)
		out.Manifest.Skip = ReviewManifestSkip{Skipped: true, Module: skip.Module, Reason: skip.Decision.Reason}
		out.Preset, out.Digest = skip.preset.Name, skip.preset.Digest()
		return out, nil
	}
	st, err := s.decidePassStart(ctx, l, loop, dir, prs, skip, override, nil)
	if err != nil {
		return nil, err
	}
	brief, err := s.startBrief(ctx, l, st, skip.Decision.Rebases)
	if err != nil {
		return nil, fmt.Errorf("writing the reviewer's brief: %w", err)
	}
	for i := range out.PRs {
		out.PRs[i].BaseSHA = st.Layers[i].BaseSHA
	}
	out.Manifest = st.Manifest
	out.Manifest.Prompt = manifestPrompt(brief)
	out.Prompt = brief.Text
	out.Preset, out.Digest = st.Preset.Name, st.Preset.Digest()
	return out, nil
}
