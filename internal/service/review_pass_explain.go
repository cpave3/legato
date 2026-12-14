package service

import (
	"strings"

	"github.com/cpave3/legato/config"
)

// The layers a review pass's reviewer can come from, highest first: what
// ExplainReviewer lists, in the order resolveReviewerSettings takes them.
const (
	ReviewerLayerPass     = "pass"
	ReviewerLayerLoop     = "loop"
	ReviewerLayerOverride = "override"
	ReviewerLayerProfile  = "usage_profile"
	ReviewerLayerConfig   = "config"
	ReviewerLayerDefault  = "default"
)

// ReviewerInputs are what decide a review pass's reviewer.
type ReviewerInputs struct {
	// Config is review_passes.reviewer.* as the review engine holds it:
	// the value this process started with (the settings apply at restart).
	Config ReviewPassSettings
	// Profile is the usage profile chosen for the loop's repository, with
	// how it was chosen; nil when none is.
	Profile *UsageSelection
	// Loop is the loop's own settings; nil for a loop not opened yet,
	// which gets an empty override (as handoff and run loops open with).
	Loop *ReviewPassSettings
	// Pass is the snapshot of the loop's current pass, which a retried,
	// respawned or pinned pass keeps; nil when it has none.
	Pass *ReviewPassSettings
}

// ReviewerChoice is a reviewer: its tool, model or tier, and account.
type ReviewerChoice struct {
	Agent   string `json:"agent,omitempty"`
	Model   string `json:"model,omitempty"`
	Tier    string `json:"tier,omitempty"`
	Account string `json:"account,omitempty"`
}

func (c ReviewerChoice) String() string {
	if c.Agent == "" && c.Model == "" && c.Tier == "" {
		return "(none)"
	}
	parts := []string{firstNonEmpty(c.Agent, "(no agent)")}
	if c.Model != "" {
		parts = append(parts, "model "+c.Model)
	}
	if c.Tier != "" {
		parts = append(parts, "tier "+c.Tier)
	}
	if c.Account != "" {
		parts = append(parts, "account "+c.Account)
	}
	return strings.Join(parts, ", ")
}

func choiceOf(s ReviewPassSettings) ReviewerChoice {
	return ReviewerChoice{Agent: s.Agent, Model: s.Model, Tier: s.Tier, Account: s.Account}
}

// ExplainCandidate is one layer a combined setting may come from: its
// value, whether it gave any part of the result (Applied), and whether it
// gave the agent tool (Won).
type ExplainCandidate struct {
	Layer   string `json:"layer"`
	Title   string `json:"title"`
	Value   string `json:"value"`
	Applied bool   `json:"applied"`
	Won     bool   `json:"won"`
	Note    string `json:"note,omitempty"`
}

// ReviewerExplanation is the reviewer a pass gets and how it was chosen.
type ReviewerExplanation struct {
	Effective  ReviewerChoice     `json:"effective"`
	Candidates []ExplainCandidate `json:"candidates"`
}

// ApplyProfileReviewer puts a usage profile's reviewer on the review
// defaults: it replaces their agent, tier and account and clears the
// model. A Claude Code reviewer with no account is the profile editor's
// Default account, so it becomes "default": the pass must not take the
// profile's author account for it (LEG-715).
func ApplyProfileReviewer(defaults ReviewPassSettings, r config.UsageProfileReviewer) ReviewPassSettings {
	defaults.Agent, defaults.Tier, defaults.Account, defaults.Model = r.Agent, r.Tier, r.Account, ""
	if r.Agent == "claude-code" && r.Account == "" {
		defaults.Account = "default"
	}
	return defaults
}

// reviewerOver is a loop's override over the defaults (config's reviewer,
// with the usage profile's on it): the one rule both the review engine and
// ExplainReviewer use.
func reviewerOver(settings, defaults ReviewPassSettings) ReviewPassSettings {
	settings.Agent, settings.Model, settings.Tier, settings.Account = defaults.Agent, defaults.Model, defaults.Tier, defaults.Account
	o := settings.ReviewerOverride
	if o == nil {
		return settings
	}
	if o.Agent != "" && o.Agent != settings.Agent {
		settings.Agent, settings.Model, settings.Tier, settings.Account = o.Agent, "", "", ""
	}
	if o.Model != "" {
		settings.Model, settings.Tier = o.Model, ""
	}
	if o.Tier != "" {
		settings.Tier, settings.Model = o.Tier, ""
	}
	if o.Account != "" {
		settings.Account = o.Account
	}
	return settings
}

// profileAccount is freezePassAccount's rule: a Claude Code reviewer that
// names no account takes the account of the repository's usage profile
// when the profile's own tool is Claude Code (NewWorkDefaults.AccountFor).
func profileAccount(choice ReviewerChoice, profile *UsageSelection) (ReviewerChoice, bool) {
	if choice.Agent != "claude-code" || choice.Account != "" || profile == nil {
		return choice, false
	}
	d := NewWorkDefaults{Agent: profile.Profile.Agent, Account: profile.Profile.Account}
	choice.Account = d.AccountFor(choice.Agent)
	return choice, choice.Account != ""
}

// ExplainReviewer says which reviewer a review pass gets and which layer
// gave it, in the order the review engine takes them
// (newPassSettings, resolveReviewerSettings, freezePassAccount):
//
//  1. the pass's own snapshot, kept by a retried, respawned or pinned pass;
//  2. a legacy loop (no reviewer override), which keeps the reviewer it
//     froze when it opened and never asks the usage profile;
//  3. the loop's override (a workflow step's reviewer, a main's Hand off);
//  4. the usage profile's reviewer for the loop's repository;
//  5. config's review_passes.reviewer (config.yaml or the database);
//  6. nothing: no reviewer.
//
// It is pure: the caller reads the inputs.
func ExplainReviewer(in ReviewerInputs) ReviewerExplanation {
	cands := newReviewerCandidates(in)
	if in.Pass != nil {
		cands.win(ReviewerLayerPass, choiceOf(*in.Pass).String(), "not consulted: the pass keeps its snapshot")
		return ReviewerExplanation{Effective: choiceOf(*in.Pass), Candidates: cands}
	}
	cands.at(ReviewerLayerPass).Note = "the loop has no pass yet"
	loop := ReviewPassSettings{ReviewerOverride: &ReviewPassOverride{}}
	if in.Loop != nil {
		loop = *in.Loop
	}
	if loop.ReviewerOverride == nil {
		cands.win(ReviewerLayerLoop, choiceOf(loop).String(), "not consulted: the loop froze its reviewer")
		cands.at(ReviewerLayerLoop).Note = "a loop opened before overrides keeps the reviewer config gave it then"
		choice, _ := profileAccount(choiceOf(loop), in.Profile)
		return ReviewerExplanation{Effective: choice, Candidates: cands}
	}
	cands.at(ReviewerLayerLoop).Note = "the loop resolves its reviewer at each pass"
	return explainResolved(in, loop, cands)
}

// explainResolved is a loop that resolves its reviewer at each pass: its
// override over the profile's reviewer over config's.
func explainResolved(in ReviewerInputs, loop ReviewPassSettings, cands explainCandidates) ReviewerExplanation {
	defaults := in.Config
	profileApplied := in.Profile != nil && in.Profile.Profile.Reviewer != nil
	if profileApplied {
		defaults = ApplyProfileReviewer(defaults, *in.Profile.Profile.Reviewer)
	}
	o := loop.ReviewerOverride
	overrideAgent := o.Agent != "" && o.Agent != defaults.Agent
	ov := cands.at(ReviewerLayerOverride)
	if (*o != ReviewPassOverride{}) {
		ov.Value = ReviewerChoice{Agent: o.Agent, Model: o.Model, Tier: o.Tier, Account: o.Account}.String()
	}
	ov.Applied = overrideAgent || o.Model != "" || o.Tier != "" || o.Account != ""
	cands.markAgentWinner(overrideAgent, profileApplied, in.Config.Agent != "")
	if ov.Applied && !ov.Won {
		ov.Note = joinNote(ov.Note, "its model, tier or account is put on the winner's agent")
	}
	choice, fromProfile := profileAccount(choiceOf(reviewerOver(loop, defaults)), in.Profile)
	if fromProfile {
		pr := cands.at(ReviewerLayerProfile)
		pr.Applied = true
		pr.Note = joinNote(pr.Note, "a Claude Code reviewer with no account takes the profile's account "+choice.Account)
	}
	return ReviewerExplanation{Effective: choice, Candidates: cands}
}

// explainCandidates are the layers in the order they are taken.
type explainCandidates []ExplainCandidate

func newReviewerCandidates(in ReviewerInputs) explainCandidates {
	cands := explainCandidates{
		{Layer: ReviewerLayerPass, Title: "The pass's own snapshot", Value: "(none)"},
		{Layer: ReviewerLayerLoop, Title: "A legacy loop's frozen reviewer", Value: "(none)"},
		{Layer: ReviewerLayerOverride, Title: "The loop's override (a workflow step's reviewer, or a main's Hand off)", Value: "(none)"},
		{Layer: ReviewerLayerProfile, Title: "The usage profile's reviewer", Value: "(none)", Note: "no usage profile is chosen for this repository"},
		{Layer: ReviewerLayerConfig, Title: "review_passes.reviewer", Value: choiceOf(in.Config).String()},
		{Layer: ReviewerLayerDefault, Title: "No reviewer", Value: "(none)", Note: "passes need review_passes.reviewer.agent or a usage profile's reviewer"},
	}
	if in.Profile == nil {
		return cands
	}
	p := cands.at(ReviewerLayerProfile)
	if r := in.Profile.Profile.Reviewer; r != nil {
		p.Value = choiceOf(ApplyProfileReviewer(ReviewPassSettings{}, *r)).String()
	}
	p.Note = profileNote(in.Profile)
	return cands
}

func (c explainCandidates) at(layer string) *ExplainCandidate {
	for i := range c {
		if c[i].Layer == layer {
			return &c[i]
		}
	}
	return nil
}

// win marks layer the winner with value, and notes why on every layer
// below it.
func (c explainCandidates) win(layer, value, below string) {
	seen := false
	for i := range c {
		switch {
		case c[i].Layer == layer:
			c[i].Value, c[i].Applied, c[i].Won, seen = value, true, true, true
		case seen:
			c[i].Note = joinNote(c[i].Note, below)
		}
	}
}

// markAgentWinner marks the layer that gives a resolving loop's agent.
func (c explainCandidates) markAgentWinner(override, profile, config bool) {
	switch {
	case override:
		c.win(ReviewerLayerOverride, c.at(ReviewerLayerOverride).Value, "its agent is replaced by the override's")
	case profile:
		pr := c.at(ReviewerLayerProfile)
		pr.Applied, pr.Won = true, true
		cfg := c.at(ReviewerLayerConfig)
		cfg.Note = joinNote(cfg.Note, "replaced: the profile's reviewer takes its agent, tier and account, and clears its model")
	case config:
		cfg := c.at(ReviewerLayerConfig)
		cfg.Applied, cfg.Won = true, true
	default:
		d := c.at(ReviewerLayerDefault)
		d.Applied, d.Won = true, true
	}
}

func profileNote(sel *UsageSelection) string {
	note := "profile " + firstNonEmpty(sel.Profile.Name, "(unnamed)") + ", chosen by " + firstNonEmpty(sel.Source, "unknown")
	if sel.Matched != "" {
		note += " (" + sel.Matched + ")"
	}
	if sel.Profile.Reviewer == nil {
		note += "; it names no reviewer"
	}
	return note
}

func joinNote(a, b string) string {
	if a == "" {
		return b
	}
	return a + "; " + b
}

// The layers new work's agent tool can come from, highest first.
const (
	NewWorkLayerProfile     = "usage_profile"
	NewWorkLayerDefaultTool = "agents.default_tool"
	NewWorkLayerWorkerAgent = "swarm.worker.agent"
	NewWorkLayerBuiltin     = "default"
)

// NewWorkInputs are what decide new work's agent tool, tier and account.
type NewWorkInputs struct {
	// Profile is the usage profile chosen for the repository; nil when none.
	Profile *UsageSelection
	// DefaultTool and WorkerAgent are agents.default_tool and
	// swarm.worker.agent as this process started with them.
	DefaultTool, WorkerAgent string
}

// ExplainNewWork says which agent tool, tier and account new work that
// names none starts with, in the agent service's order (NewWorkDefaults,
// then the configured default adapter): the usage profile's agent, then
// agents.default_tool, then swarm.worker.agent, then Claude Code.
func ExplainNewWork(in NewWorkInputs) ReviewerExplanation {
	cands := []ExplainCandidate{
		{Layer: NewWorkLayerProfile, Title: "The usage profile's agent, tier and account", Value: "(none)"},
		{Layer: NewWorkLayerDefaultTool, Title: "agents.default_tool", Value: firstNonEmpty(in.DefaultTool, "(none)")},
		{Layer: NewWorkLayerWorkerAgent, Title: "swarm.worker.agent (the default before agents.default_tool)", Value: firstNonEmpty(in.WorkerAgent, "(none)")},
		{Layer: NewWorkLayerBuiltin, Title: "Built-in default", Value: "claude-code"},
	}
	if in.Profile != nil {
		p := in.Profile.Profile
		cands[0].Note = profileNote(in.Profile)
		if p.Agent != "" {
			cands[0].Value = ReviewerChoice{Agent: p.Agent, Tier: p.Tier, Account: p.Account}.String()
			cands[0].Applied, cands[0].Won = true, true
			for i := 1; i < len(cands); i++ {
				cands[i].Note = "not consulted: the profile names an agent"
			}
			return ReviewerExplanation{Effective: ReviewerChoice{Agent: p.Agent, Tier: p.Tier, Account: p.Account}, Candidates: cands}
		}
	} else {
		cands[0].Note = "no usage profile is chosen for this repository"
	}
	won := 3
	switch {
	case in.DefaultTool != "":
		won = 1
	case in.WorkerAgent != "":
		won = 2
	}
	cands[won].Applied, cands[won].Won = true, true
	agent := map[int]string{1: in.DefaultTool, 2: in.WorkerAgent, 3: "claude-code"}[won]
	return ReviewerExplanation{Effective: ReviewerChoice{Agent: agent}, Candidates: cands}
}
