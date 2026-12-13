package service

import (
	"context"
	"testing"

	"github.com/cpave3/legato/config"
)

func explainWinner(t *testing.T, e ReviewerExplanation) ExplainCandidate {
	t.Helper()
	var won []ExplainCandidate
	for _, c := range e.Candidates {
		if c.Won {
			won = append(won, c)
		}
	}
	if len(won) != 1 {
		t.Fatalf("want exactly one winner, got %+v", e.Candidates)
	}
	return won[0]
}

func profileSelection(name string, r *config.UsageProfileReviewer) *UsageSelection {
	return &UsageSelection{Source: "pin", Profile: config.UsageProfile{Name: name, Agent: "claude-code", Account: "work", Reviewer: r}}
}

func TestExplainReviewerOrder(t *testing.T) {
	t.Parallel()
	cfg := ReviewPassSettings{Agent: "chimera", Model: "manticore/glm-go", Enabled: true}
	for _, tc := range []struct {
		name   string
		in     ReviewerInputs
		winner string
		want   ReviewerChoice
	}{
		{
			name:   "no profile reviewer: config.yaml's reviewer wins",
			in:     ReviewerInputs{Config: cfg, Profile: profileSelection("Economy", nil)},
			winner: ReviewerLayerConfig,
			want:   ReviewerChoice{Agent: "chimera", Model: "manticore/glm-go"},
		},
		{
			name:   "a profile reviewer wins over config.yaml's",
			in:     ReviewerInputs{Config: cfg, Profile: profileSelection("Economy", &config.UsageProfileReviewer{Agent: "codex", Tier: "fast"})},
			winner: ReviewerLayerProfile,
			want:   ReviewerChoice{Agent: "codex", Tier: "fast"},
		},
		{
			name:   "a step override's agent wins over the profile",
			in:     ReviewerInputs{Config: cfg, Profile: profileSelection("Economy", &config.UsageProfileReviewer{Agent: "codex"}), Loop: &ReviewPassSettings{ReviewerOverride: &ReviewPassOverride{Agent: "chimera", Tier: "big"}}},
			winner: ReviewerLayerOverride,
			want:   ReviewerChoice{Agent: "chimera", Tier: "big"},
		},
		{
			name:   "an override's tier alone keeps the profile's agent",
			in:     ReviewerInputs{Config: cfg, Profile: profileSelection("Economy", &config.UsageProfileReviewer{Agent: "codex", Tier: "fast"}), Loop: &ReviewPassSettings{ReviewerOverride: &ReviewPassOverride{Tier: "deep"}}},
			winner: ReviewerLayerProfile,
			want:   ReviewerChoice{Agent: "codex", Tier: "deep"},
		},
		{
			name:   "a legacy loop keeps its frozen reviewer and never asks the profile",
			in:     ReviewerInputs{Config: cfg, Profile: profileSelection("Economy", &config.UsageProfileReviewer{Agent: "codex"}), Loop: &ReviewPassSettings{Agent: "chimera", Model: "old"}},
			winner: ReviewerLayerLoop,
			want:   ReviewerChoice{Agent: "chimera", Model: "old"},
		},
		{
			name:   "a pass's snapshot wins over everything",
			in:     ReviewerInputs{Config: cfg, Profile: profileSelection("Economy", &config.UsageProfileReviewer{Agent: "codex"}), Loop: &ReviewPassSettings{ReviewerOverride: &ReviewPassOverride{}}, Pass: &ReviewPassSettings{Agent: "claude-code", Account: "spare"}},
			winner: ReviewerLayerPass,
			want:   ReviewerChoice{Agent: "claude-code", Account: "spare"},
		},
		{
			name:   "a Claude Code reviewer with no account takes the profile's account",
			in:     ReviewerInputs{Config: ReviewPassSettings{Agent: "claude-code"}, Profile: profileSelection("Economy", nil)},
			winner: ReviewerLayerConfig,
			want:   ReviewerChoice{Agent: "claude-code", Account: "work"},
		},
		{
			name:   "a profile's Claude Code reviewer with no account is the default account",
			in:     ReviewerInputs{Config: cfg, Profile: profileSelection("Economy", &config.UsageProfileReviewer{Agent: "claude-code"})},
			winner: ReviewerLayerProfile,
			want:   ReviewerChoice{Agent: "claude-code", Account: "default"},
		},
		{
			name:   "nothing set: no reviewer",
			in:     ReviewerInputs{},
			winner: ReviewerLayerDefault,
			want:   ReviewerChoice{},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := ExplainReviewer(tc.in)
			if w := explainWinner(t, got); w.Layer != tc.winner {
				t.Fatalf("winner %s, want %s: %+v", w.Layer, tc.winner, got.Candidates)
			}
			if got.Effective != tc.want {
				t.Fatalf("effective %+v, want %+v", got.Effective, tc.want)
			}
			var layers []string
			for _, c := range got.Candidates {
				layers = append(layers, c.Layer)
			}
			want := []string{ReviewerLayerPass, ReviewerLayerLoop, ReviewerLayerOverride, ReviewerLayerProfile, ReviewerLayerConfig, ReviewerLayerDefault}
			if len(layers) != len(want) {
				t.Fatalf("layers %v, want %v", layers, want)
			}
			for i := range want {
				if layers[i] != want[i] {
					t.Fatalf("layers %v, want %v", layers, want)
				}
			}
		})
	}
}

// TestExplainReviewerAgreesWithTheEngine feeds the review engine and the
// explanation the same inputs: what explain says wins is what a new pass
// gets.
func TestExplainReviewerAgreesWithTheEngine(t *testing.T) {
	t.Parallel()
	cfg := ReviewPassSettings{Agent: "chimera", Model: "manticore/glm-go", Enabled: true}
	profiles := []*config.UsageProfileReviewer{nil, {Agent: "codex", Tier: "fast"}, {Agent: "claude-code"}, {Agent: "chimera"}}
	overrides := []*ReviewPassOverride{nil, {}, {Agent: "codex"}, {Agent: "chimera", Model: "m"}, {Tier: "deep"}, {Model: "x"}, {Account: "work"}, {Agent: "claude-code", Account: "home"}}
	for _, p := range profiles {
		for _, o := range overrides {
			sel := profileSelection("Economy", p)
			loop := ReviewPassSettings{Agent: "chimera", Model: "frozen", ReviewerOverride: o}
			s := &ReviewPassService{opts: ReviewPassOptions{
				Config: func() ReviewPassConfig { return ReviewPassConfig{Defaults: cfg} },
				ReviewerDefaults: func(_ context.Context, _ string, d ReviewPassSettings) (ReviewPassSettings, error) {
					if p != nil {
						d = ApplyProfileReviewer(d, *p)
					}
					return d, nil
				},
				Agents: profileAgents{defaults: NewWorkDefaults{Agent: sel.Profile.Agent, Account: sel.Profile.Account}},
			}}
			engine, err := s.resolveReviewerSettings(context.Background(), loop, "cpave3/legato")
			if err != nil {
				t.Fatal(err)
			}
			got := ExplainReviewer(ReviewerInputs{Config: cfg, Profile: sel, Loop: &loop}).Effective
			want := ReviewerChoice{Agent: engine.Agent, Model: engine.Model, Tier: engine.Tier, Account: engine.Account}
			if got != want {
				t.Fatalf("profile %+v override %+v: explain %+v, engine %+v", p, o, got, want)
			}
		}
	}
}

// profileAgents is the agent service as freezePassAccount asks it: only
// for new work's defaults.
type profileAgents struct {
	ReviewAgents
	defaults NewWorkDefaults
}

func (p profileAgents) NewWorkDefaults(context.Context, string) (NewWorkDefaults, error) {
	return p.defaults, nil
}

func TestExplainNewWorkOrder(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		in     NewWorkInputs
		winner string
		want   ReviewerChoice
	}{
		{"profile agent wins", NewWorkInputs{Profile: profileSelection("Economy", nil), DefaultTool: "codex"}, NewWorkLayerProfile, ReviewerChoice{Agent: "claude-code", Account: "work"}},
		{"default tool next", NewWorkInputs{Profile: &UsageSelection{Profile: config.UsageProfile{Name: "Empty"}}, DefaultTool: "codex", WorkerAgent: "chimera"}, NewWorkLayerDefaultTool, ReviewerChoice{Agent: "codex"}},
		{"worker agent next", NewWorkInputs{WorkerAgent: "chimera"}, NewWorkLayerWorkerAgent, ReviewerChoice{Agent: "chimera"}},
		{"built-in last", NewWorkInputs{}, NewWorkLayerBuiltin, ReviewerChoice{Agent: "claude-code"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := ExplainNewWork(tc.in)
			if w := explainWinner(t, got); w.Layer != tc.winner {
				t.Fatalf("winner %s, want %s", w.Layer, tc.winner)
			}
			if got.Effective != tc.want {
				t.Fatalf("effective %+v, want %+v", got.Effective, tc.want)
			}
		})
	}
}
