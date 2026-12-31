package service

import (
	"os"
	"path/filepath"
	"slices"
	"sort"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
)

// ReviewPassSettings are the review settings of one handoff: the worker's
// defaults, or what a main's override made of them.
type ReviewPassSettings struct {
	// ReviewerOverride is nil for legacy frozen settings. New loops keep
	// only explicit reviewer choices here, resolving defaults at each pass.
	ReviewerOverride *ReviewPassOverride `json:"reviewer_override,omitempty"`
	Enabled          bool                `json:"enabled"`
	Agent            string              `json:"agent"`
	Account          string              `json:"account,omitempty"`
	Model            string              `json:"model,omitempty"`
	Tier             string              `json:"tier,omitempty"`
	Skill            string              `json:"skill,omitempty"`
	MaxPasses        int                 `json:"max_passes"`
	// Preset is the review preset a main's override names for the loop
	// (ReviewPassOverride.Preset), as the worker spells it; "" for the
	// worker's review_passes.preset. Only the loop's open reads it: the
	// loop then keeps the preset it froze.
	Preset string `json:"preset,omitempty"`
	// SkillManaged says Skill is one of the worker's Legato-managed skills
	// (and not also the agent tools' own), which Claude Code names
	// legato-skills:<name>.
	SkillManaged bool `json:"skill_managed,omitempty"`
	// accountIdentity is local to a persisted pass, never a worker advert.
	accountIdentity *store.AgentAccountIdentity
}

// ReviewAdapter is an agent tool a worker can start a reviewer with, and
// its tiers.
type ReviewAdapter struct {
	Name  string   `json:"name"`
	Tiers []string `json:"tiers,omitempty"`
}

// ReviewPassesAdvert is what a worker with review passes on tells main
// instances in /api/meta: its defaults, and the tools, tiers and skills a
// main's override may choose from.
type ReviewPassesAdvert struct {
	Defaults ReviewPassSettings `json:"defaults"`
	Adapters []ReviewAdapter    `json:"adapters"`
	Skills   []string           `json:"skills"`
	// ManagedSkills are those of Skills that come only from the worker's
	// Legato skills folder.
	ManagedSkills []string `json:"managed_skills,omitempty"`
	// Presets are the review presets a main's override may name (each
	// usable one), and DefaultPreset the one a handoff naming none gets
	// (review_passes.preset); "" when that one cannot be used. Only the
	// worker's definitions count: a main names one, never sends its own.
	Presets       []ReviewPresetAdvert `json:"presets,omitempty"`
	DefaultPreset string               `json:"default_preset,omitempty"`
}

// ReviewPresetAdvert is a review preset a worker offers: its name, the
// digest of its canonical form now, and its one-line description.
type ReviewPresetAdvert struct {
	Name        string `json:"name"`
	Digest      string `json:"digest"`
	Description string `json:"description,omitempty"`
}

// ReviewPresetAdvertOf is the review presets of cfg a worker advertises:
// each usable one in the catalog's order, and the default's name ("" when
// the default cannot be used).
func ReviewPresetAdvertOf(cfg *config.Config, reg *ReviewModuleRegistry) ([]ReviewPresetAdvert, string) {
	out := []ReviewPresetAdvert{}
	for _, e := range ReviewPresetsOf(cfg, reg) {
		if e.Valid {
			out = append(out, ReviewPresetAdvert{Name: e.Name, Digest: e.Digest, Description: e.Description})
		}
	}
	deflt := ""
	if p, err := ResolveReviewPresetIn(cfg, reg, ""); err == nil {
		deflt = p.Name
	}
	return out, deflt
}

// managedSkillPrefix is how Claude Code names a skill of Legato's skills
// bundle (hooks.SkillsBundleName).
const managedSkillPrefix = "legato-skills:"

// reviewSkillName is the skill as the reviewer's tool knows it: Claude Code
// namespaces Legato's managed skills.
func reviewSkillName(s ReviewPassSettings) string {
	if s.SkillManaged && s.Agent == "claude-code" {
		return managedSkillPrefix + s.Skill
	}
	return s.Skill
}

// agentToolSkillDirs are where each agent tool keeps the skills it can be
// told to use, under the home directory, in the order they are looked in.
var agentToolSkillDirs = []struct {
	tool string
	dirs []string
}{
	{"claude-code", []string{".claude/skills"}},
	{"codex", []string{".codex/skills", ".agents/skills"}},
	{"pi", []string{".pi/agent/skills", ".agents/skills"}},
}

// agentSkillDirs are every agent tool's folders of skills (agentToolSkillDirs),
// in that order.
var agentSkillDirs = func() []string {
	var all []string
	for _, t := range agentToolSkillDirs {
		all = append(all, t.dirs...)
	}
	return all
}()

// reviewSkillDirs are the folders, in order, that may hold the copy of the
// reviewer's skill its tool is given: Legato's managed folder when the skill
// is a managed one (reviewSkillName), else its tool's own folders under
// home, then the managed folder. A tool whose folders Legato does not know
// is looked for in every tool's.
func reviewSkillDirs(home, managed string, s ReviewPassSettings) []string {
	var dirs []string
	if s.SkillManaged {
		if managed != "" {
			dirs = append(dirs, filepath.Join(managed, s.Skill))
		}
		return dirs
	}
	if home != "" {
		own := agentSkillDirs
		for _, t := range agentToolSkillDirs {
			if t.tool == s.Agent {
				own = t.dirs
			}
		}
		for _, dir := range own {
			dirs = append(dirs, filepath.Join(home, dir, s.Skill))
		}
	}
	if managed != "" {
		dirs = append(dirs, filepath.Join(managed, s.Skill))
	}
	return dirs
}

// withSkillManaged is settings with SkillManaged read from the worker's
// advert when it is not set: the worker's default skill is a managed one
// as an override's is.
func (s *ReviewPassService) withSkillManaged(settings ReviewPassSettings) ReviewPassSettings {
	if !settings.SkillManaged && settings.Skill != "" && s.opts.Advert != nil {
		if advert := s.opts.Advert(); advert != nil {
			settings.SkillManaged = slices.Contains(advert.ManagedSkills, settings.Skill)
		}
	}
	return settings
}

// AgentSkills lists the skills the agent tools of home have: each folder of
// a skills directory with a SKILL.md, by name, once.
func AgentSkills(home string) []string {
	seen := map[string]bool{}
	for _, dir := range agentSkillDirs {
		entries, err := os.ReadDir(filepath.Join(home, dir))
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if !entry.IsDir() && entry.Type()&os.ModeSymlink == 0 {
				continue
			}
			if _, err := os.Stat(filepath.Join(home, dir, entry.Name(), "SKILL.md")); err == nil {
				seen[entry.Name()] = true
			}
		}
	}
	skills := make([]string, 0, len(seen))
	for name := range seen {
		skills = append(skills, name)
	}
	sort.Strings(skills)
	return skills
}
