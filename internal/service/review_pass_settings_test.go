package service

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAgentSkillsAreTheSkillFoldersOfTheAgentTools(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	for _, dir := range []string{".claude/skills/3-tier-review", ".claude/skills/tdd", ".codex/skills/3-tier-review", ".agents/skills/code-review", ".claude/skills/not-a-skill"} {
		if err := os.MkdirAll(filepath.Join(home, dir), 0o755); err != nil {
			t.Fatal(err)
		}
		if !strings.HasSuffix(dir, "not-a-skill") {
			if err := os.WriteFile(filepath.Join(home, dir, "SKILL.md"), []byte("---\nname: x\n---\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}

	if got := strings.Join(AgentSkills(home), ","); got != "3-tier-review,code-review,tdd" {
		t.Fatalf("skills = %s", got)
	}
}
func TestAReviewOverrideIsCheckedAgainstWhatTheWorkerHas(t *testing.T) {
	t.Parallel()
	advert := ReviewPassesAdvert{
		Defaults: ReviewPassSettings{Enabled: true, Agent: "codex", Model: "gpt-5.5", Skill: "3-tier-review", MaxPasses: 3},
		Adapters: []ReviewAdapter{{Name: "codex", Tiers: []string{"careful"}}, {Name: "claude-code"}},
		Skills:   []string{"3-tier-review"},
		Presets:  []ReviewPresetAdvert{{Name: "legato-v1", Digest: "sha256:a"}, {Name: "Strict", Digest: "sha256:b"}},
	}
	for _, tc := range []struct {
		name     string
		override ReviewPassOverride
		want     string
	}{
		{"unknown tool", ReviewPassOverride{Agent: "gemini"}, `reviewer tool "gemini"`},
		{"unknown tier", ReviewPassOverride{Agent: "codex", Tier: "fast"}, `tier "fast"`},
		{"unknown skill", ReviewPassOverride{Skill: "nitpick"}, `skill "nitpick"`},
		{"no passes", ReviewPassOverride{MaxPasses: -1}, "passes"},
		{"unknown preset", ReviewPassOverride{Preset: "lenient"}, `this worker has no review preset "lenient"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := advert.Apply(tc.override); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
	off := false
	settings, err := advert.Apply(ReviewPassOverride{Enabled: &off})
	if err != nil || settings.Enabled {
		t.Fatalf("turned off: %+v, %v", settings, err)
	}
	settings, err = advert.Apply(ReviewPassOverride{Agent: "claude-code", Model: "opus", MaxPasses: 5})
	if err != nil || !settings.Enabled || settings.Agent != "claude-code" || settings.Model != "opus" || settings.Skill != "3-tier-review" || settings.MaxPasses != 5 {
		t.Fatalf("override = %+v, %v", settings, err)
	}
	// A preset is named as the worker spells it; none is its default.
	if settings, err = advert.Apply(ReviewPassOverride{Preset: "strict"}); err != nil || settings.Preset != "Strict" {
		t.Fatalf("preset = %+v, %v", settings, err)
	}
	if settings, err = advert.Apply(ReviewPassOverride{}); err != nil || settings.Preset != "" {
		t.Fatalf("no preset = %+v, %v", settings, err)
	}
}

// A skill in the worker's own Legato skills folder can be the reviewer's,
// named plainly or as Claude Code sees it (legato-skills:<name>).
func TestAReviewOverrideMayNameAManagedSkill(t *testing.T) {
	t.Parallel()
	advert := ReviewPassesAdvert{
		Defaults:      ReviewPassSettings{Enabled: true, Agent: "claude-code", MaxPasses: 3},
		Adapters:      []ReviewAdapter{{Name: "claude-code"}, {Name: "codex"}},
		Skills:        []string{"scratch-managed", "scratch-personal"},
		ManagedSkills: []string{"scratch-managed"},
	}
	for _, name := range []string{"scratch-managed", "legato-skills:scratch-managed"} {
		settings, err := advert.Apply(ReviewPassOverride{Skill: name})
		if err != nil || settings.Skill != "scratch-managed" || !settings.SkillManaged {
			t.Fatalf("%s: %+v, %v", name, settings, err)
		}
	}
	if settings, err := advert.Apply(ReviewPassOverride{Skill: "scratch-personal"}); err != nil || settings.SkillManaged {
		t.Fatalf("personal: %+v, %v", settings, err)
	}
}

func TestTheReviewerIsToldTheSkillByTheNameItsToolKnows(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		settings ReviewPassSettings
		want     string
	}{
		{ReviewPassSettings{Agent: "claude-code", Skill: "scratch-managed", SkillManaged: true}, "legato-skills:scratch-managed"},
		{ReviewPassSettings{Agent: "codex", Skill: "scratch-managed", SkillManaged: true}, "scratch-managed"},
		{ReviewPassSettings{Agent: "claude-code", Skill: "scratch-personal"}, "scratch-personal"},
	} {
		if got := reviewSkillName(tc.settings); got != tc.want {
			t.Errorf("%+v: %q, want %q", tc.settings, got, tc.want)
		}
	}
}

func TestReviewerToolOverrideDoesNotCarryAClaudeAccountToAnotherTool(t *testing.T) {
	t.Parallel()
	advert := ReviewPassesAdvert{
		Defaults: ReviewPassSettings{Enabled: true, Agent: "claude-code", Account: "work"},
		Adapters: []ReviewAdapter{{Name: "claude-code"}, {Name: "codex"}},
	}
	settings, err := advert.Apply(ReviewPassOverride{Agent: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	if settings.Account != "" {
		t.Fatalf("Claude account carried into %s: %q", settings.Agent, settings.Account)
	}
}

// A main's override never names the reviewer's account: only an eval
// variant does, through the review run's settings (LEG-1086).
func TestAMainsOverrideMayNotNameAnAccountButAnEvalVariantMay(t *testing.T) {
	t.Parallel()
	advert := &ReviewPassesAdvert{
		Defaults: ReviewPassSettings{Enabled: true, Agent: "claude-code", MaxPasses: 3},
		Adapters: []ReviewAdapter{{Name: "claude-code"}},
	}
	engine := &ReviewPassService{opts: ReviewPassOptions{Advert: func() *ReviewPassesAdvert { return advert }}}
	if _, err := engine.Override(ReviewPassOverride{Account: "work"}); err == nil || !strings.Contains(err.Error(), "account") {
		t.Fatalf("a main's override with an account: err = %v, want a refusal naming the account", err)
	}

	caller := &ReviewRunCaller{engine: engine}
	settings, err := caller.settings(ReviewPassConfig{Defaults: advert.Defaults}, reviewOpenInput{ReviewerVariant: &ReviewPassOverride{Account: "work"}})
	if err != nil || settings.Account != "work" {
		t.Fatalf("variant settings = %+v, %v; want account work", settings, err)
	}
}
