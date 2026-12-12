package service

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
)

// SettingExplanation says which value a combined setting takes and which
// candidate gave it, for a repository and, for the reviewer, a loop.
type SettingExplanation struct {
	Key        string             `json:"key"`
	Repo       string             `json:"repo,omitempty"`
	Loop       string             `json:"loop,omitempty"`
	Effective  ReviewerChoice     `json:"effective"`
	Candidates []ExplainCandidate `json:"candidates"`
	Notes      []string           `json:"notes,omitempty"`
}

// ExplainableKeys are the keys explain answers for.
var ExplainableKeys = []string{"review_passes.reviewer", "agents.default_tool"}

// SettingsExplainerOptions are what SettingsExplainer reads.
type SettingsExplainerOptions struct {
	Store    *store.Store
	Settings *SettingsService
	// Started is the configuration this process started with, which the
	// review engine and the agent service hold until a restart.
	Started func() *config.Config
	// Live says Started is the configuration as it is now, not what a
	// running Legato started with (legato config explain): no setting then
	// waits for a restart in the explanation.
	Live bool
	// Selection is the usage profile chosen for a repository ("" for
	// none), under the live usage settings.
	Selection func(ctx context.Context, repo string) (UsageSelection, error)
}

// SettingsExplainer explains the settings that combine: the reviewer of
// review passes and the agent new work starts with.
type SettingsExplainer struct{ opts SettingsExplainerOptions }

// NewSettingsExplainer builds one.
func NewSettingsExplainer(opts SettingsExplainerOptions) *SettingsExplainer {
	return &SettingsExplainer{opts: opts}
}

// Explain explains key (or a setting that is part of it: any
// review_passes.reviewer.* key, a usage profile's reviewer) for repo and,
// for the reviewer, loop (a loop's ID or its card's task ID).
func (e *SettingsExplainer) Explain(ctx context.Context, key, repo, loop string) (SettingExplanation, error) {
	which := explainKeyFor(strings.TrimSpace(key))
	if which == "" {
		return SettingExplanation{}, fmt.Errorf("%s does not combine with other settings; explain takes %s", key, strings.Join(ExplainableKeys, " or "))
	}
	repo, err := normalizedRepo(repo)
	if err != nil {
		return SettingExplanation{}, err
	}
	out := SettingExplanation{Key: which, Repo: repo, Loop: loop}
	if which == "agents.default_tool" {
		return e.explainNewWork(ctx, out)
	}
	return e.explainReviewer(ctx, out)
}

func normalizedRepo(repo string) (string, error) {
	if repo == "" {
		return "", nil
	}
	normalized, ok := config.NormalizeRepository(repo)
	if !ok {
		return "", fmt.Errorf("repo %q: give owner/name", repo)
	}
	return normalized, nil
}

// started is the configuration this process started with.
func (e *SettingsExplainer) started() *config.Config {
	if e.opts.Started != nil {
		if cfg := e.opts.Started(); cfg != nil {
			return cfg
		}
	}
	return config.Defaults()
}

// selection is the usage profile chosen for out's repository, nil for
// none, noting when no repository was given.
func (e *SettingsExplainer) selection(ctx context.Context, out *SettingExplanation) (*UsageSelection, error) {
	if out.Repo == "" {
		out.Notes = append(out.Notes, "No repository given: the usage profile is the one for work in no repository. Give repo=owner/name for a repository's.")
	}
	if e.opts.Selection == nil {
		return nil, nil
	}
	s, err := e.opts.Selection(ctx, out.Repo)
	if err != nil || (s.Profile.Name == "" && s.Profile.Agent == "" && s.Profile.Reviewer == nil) {
		return nil, err
	}
	return &s, nil
}

func (e *SettingsExplainer) explainReviewer(ctx context.Context, out SettingExplanation) (SettingExplanation, error) {
	var handoff *store.HandoffReview
	if out.Loop != "" {
		var loopRepo string
		var err error
		if handoff, loopRepo, err = e.loop(ctx, out.Loop); err != nil {
			return SettingExplanation{}, err
		}
		// The engine takes the profile of the loop's own repository.
		if out.Repo != "" && loopRepo != "" && !strings.EqualFold(out.Repo, loopRepo) {
			return SettingExplanation{}, fmt.Errorf("loop %s is on %s, not %s: leave repo out", out.Loop, loopRepo, out.Repo)
		}
		out.Repo = firstNonEmpty(loopRepo, out.Repo)
	}
	sel, err := e.selection(ctx, &out)
	if err != nil {
		return SettingExplanation{}, err
	}
	r := e.started().ReviewPasses.Reviewer
	in := ReviewerInputs{Config: ReviewPassSettings{Agent: r.Agent, Model: r.Model, Tier: r.Tier, Account: r.Account}, Profile: sel}
	if handoff == nil {
		x := ExplainReviewer(in)
		out.Effective, out.Candidates = x.Effective, x.Candidates
		out.Notes = append(out.Notes, "This is the reviewer a new loop's next pass gets; give loop=<id> for an open loop's.")
	} else {
		settings := loopSettings(handoff, in.Config)
		in.Loop = &settings
		x := ExplainReviewer(in)
		out.Effective, out.Candidates = x.Effective, x.Candidates
		out.Notes = append(out.Notes, e.passNote(ctx, handoff, out.Candidates)...)
	}
	out.Notes = append(out.Notes, e.pending(ctx, "review_passes.reviewer.")...)
	return out, nil
}

func (e *SettingsExplainer) explainNewWork(ctx context.Context, out SettingExplanation) (SettingExplanation, error) {
	sel, err := e.selection(ctx, &out)
	if err != nil {
		return SettingExplanation{}, err
	}
	started := e.started()
	x := ExplainNewWork(NewWorkInputs{Profile: sel, DefaultTool: started.Agents.DefaultTool, WorkerAgent: started.Swarm.Worker.Agent})
	out.Effective, out.Candidates = x.Effective, x.Candidates
	out.Notes = append(out.Notes, "This is for new work that names no agent tool; a swarm's roles and the Reeve choose their own.")
	out.Notes = append(out.Notes, e.pending(ctx, "agents.default_tool", "swarm.worker.agent")...)
	return out, nil
}

// loop finds a review loop by its ID, else by its card's task ID, with its
// repository.
func (e *SettingsExplainer) loop(ctx context.Context, id string) (*store.HandoffReview, string, error) {
	if e.opts.Store == nil {
		return nil, "", errors.New("no database to read the loop from")
	}
	h, err := e.opts.Store.HandoffReviewByLoop(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		h, err = e.opts.Store.GetHandoffReview(ctx, id)
		if err == nil && h == nil {
			err = store.ErrNotFound
		}
	}
	if errors.Is(err, store.ErrNotFound) {
		return nil, "", fmt.Errorf("no review loop %q (give a loop's ID or its card's task ID)", id)
	}
	if err != nil {
		return nil, "", err
	}
	l, err := e.opts.Store.GetReviewLoop(ctx, h.LoopID)
	if err != nil {
		return nil, "", fmt.Errorf("reading loop %s: %w", h.LoopID, err)
	}
	repo, _ := config.NormalizeRepository(l.Repo)
	return h, repo, nil
}

// passNote says what the loop's current pass ran with: a retry of it
// keeps that, a new pass resolves again as explained.
func (e *SettingsExplainer) passNote(ctx context.Context, h *store.HandoffReview, cands []ExplainCandidate) []string {
	if h.Pass == 0 {
		return []string{"The loop has run no pass yet."}
	}
	pass, err := e.opts.Store.GetHandoffReviewPass(ctx, h.TaskID, h.Pass)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return []string{fmt.Sprintf("Pass %d's reviewer could not be read: %v.", h.Pass, err)}
	}
	if pass == nil || pass.ReviewerSettings == "" {
		return []string{fmt.Sprintf("Pass %d kept no snapshot of its reviewer.", h.Pass)}
	}
	snapshot, err := passSettings(*pass, ReviewPassSettings{})
	if err != nil {
		return []string{fmt.Sprintf("Pass %d's reviewer could not be read: %v.", h.Pass, err)}
	}
	for i := range cands {
		if cands[i].Layer == ReviewerLayerPass {
			cands[i].Value = choiceOf(snapshot).String()
			cands[i].Note = fmt.Sprintf("pass %d ran with this; a retry or respawn of it keeps it, and the next pass resolves again", h.Pass)
		}
	}
	return []string{fmt.Sprintf("Pass %d ran with %s.", h.Pass, choiceOf(snapshot))}
}

// pending notes the settings among prefixes changed since this process
// started: they apply at the next restart, not in this explanation.
func (e *SettingsExplainer) pending(ctx context.Context, prefixes ...string) []string {
	if e.opts.Settings == nil || e.opts.Live {
		return nil
	}
	values, err := e.opts.Settings.List(ctx)
	if err != nil {
		return []string{"Whether a setting waits for a restart could not be read: " + err.Error()}
	}
	var out []string
	for _, v := range values {
		if !v.PendingRestart {
			continue
		}
		for _, p := range prefixes {
			if v.Key == p || strings.HasPrefix(v.Key, p) {
				out = append(out, fmt.Sprintf("%s changed to %v; it applies at the next restart, so this explanation uses the value Legato started with.", v.Key, v.Value))
			}
		}
	}
	sort.Strings(out)
	return out
}
