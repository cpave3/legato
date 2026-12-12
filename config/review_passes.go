package config

import (
	"fmt"
	"strings"
	"time"
)

// ReviewPassesConfig is a worker's review loop for make-a-change handoffs:
// once the author finishes, a reviewer on another model reviews its pull
// requests read-only, Legato posts the review, and the findings go back to
// the author until a pass is clean.
type ReviewPassesConfig struct {
	Enabled  bool                `yaml:"enabled"`
	Reviewer ReviewerAgentConfig `yaml:"reviewer"`
	// GitHubCredential names the reviewer App's credential, on a host-only
	// profile: Legato posts and polls with it; no agent is given it.
	GitHubCredential string `yaml:"github_credential"`
	MaxPasses        int    `yaml:"max_passes"`
	PassTimeout      string `yaml:"pass_timeout"`
	MaxConcurrent    int    `yaml:"max_concurrent"`
	// MaxReentries is how many times a stewarded pull request may go back
	// to review after its approval (a push to a watched head); a workflow
	// may lower it for its own loops, never raise it.
	MaxReentries int    `yaml:"max_reentries"`
	ReviewColumn string `yaml:"review_column"`
	PollInterval string `yaml:"poll_interval"`
	QuietTime    string `yaml:"quiet_time"`
	// CountedBots are bot logins whose comments count as feedback, beside
	// the repository's owners, members and collaborators.
	CountedBots []string `yaml:"counted_bots"`
	// RequiredChecks are checks a pull request must pass even when its base
	// fails them too; empty means its branch protection's required checks.
	// Every other check counts as well unless the base fails it (LEG-711).
	RequiredChecks []string `yaml:"required_checks"`
	// Brief makes review loops write a review brief once they approve, and
	// hold the stack until the operator works through it, unless a
	// workflow turns it off for its loop.
	Brief bool `yaml:"brief"`
	// BriefPost posts each review brief to its pull requests as the
	// reviewer App once it is written; one comment per pull request,
	// updated by a later brief.
	BriefPost bool `yaml:"brief_post"`
	// Preset is the review preset a loop opens with when it names none;
	// DefaultReviewPreset when empty.
	Preset string `yaml:"preset"`
	// Presets are the operator's review presets, beside the built-in ones
	// and those saved in Settings (review_presets.go).
	Presets []ReviewPreset `yaml:"presets"`
}

// ReviewerAgentConfig is the reviewer's agent tool, its model or tier, and
// the review skill it is told to use.
type ReviewerAgentConfig struct {
	Account string `yaml:"account"`
	Agent   string `yaml:"agent"`
	Model   string `yaml:"model"`
	Tier    string `yaml:"tier"`
	Skill   string `yaml:"skill"`
}

func defaultReviewPasses() ReviewPassesConfig {
	return ReviewPassesConfig{
		MaxPasses: 3, PassTimeout: "45m", MaxConcurrent: 2, MaxReentries: 5, ReviewColumn: "Review",
		PollInterval: "60s", QuietTime: "2m", Preset: DefaultReviewPreset,
	}
}

// PassTimeoutDuration is the wall-clock time a reviewer has for a pass.
func (r ReviewPassesConfig) PassTimeoutDuration() time.Duration { return mustDuration(r.PassTimeout) }

// PollIntervalDuration is how often pull requests are polled for comments.
func (r ReviewPassesConfig) PollIntervalDuration() time.Duration { return mustDuration(r.PollInterval) }

// QuietTimeDuration is how long feedback waits for more before it is sent.
func (r ReviewPassesConfig) QuietTimeDuration() time.Duration { return mustDuration(r.QuietTime) }

func mustDuration(value string) time.Duration {
	d, _ := time.ParseDuration(value)
	return d
}

// ValidateReviewPasses checks the review_passes block against the adapters,
// credentials and board columns of the loaded configuration.
func ValidateReviewPasses(cfg *Config) error {
	if cfg == nil {
		return nil
	}
	rp := &cfg.ReviewPasses
	if err := validateReviewPresets(rp); err != nil {
		return err
	}
	rp.Reviewer.Agent = strings.TrimSpace(rp.Reviewer.Agent)
	rp.Reviewer.Account = strings.TrimSpace(rp.Reviewer.Account)
	if err := cfg.ValidateClaudeSelection(rp.Reviewer.Agent, rp.Reviewer.Account); err != nil {
		return fmt.Errorf("review_passes.reviewer.account: %w", err)
	}
	rp.Reviewer.Model = strings.TrimSpace(rp.Reviewer.Model)
	rp.Reviewer.Tier = strings.TrimSpace(rp.Reviewer.Tier)
	rp.Reviewer.Skill = strings.TrimSpace(rp.Reviewer.Skill)
	rp.GitHubCredential = strings.TrimSpace(rp.GitHubCredential)
	rp.ReviewColumn = strings.TrimSpace(rp.ReviewColumn)
	for _, count := range []struct {
		name  string
		value int
	}{{"max_passes", rp.MaxPasses}, {"max_concurrent", rp.MaxConcurrent}, {"max_reentries", rp.MaxReentries}} {
		if count.value <= 0 {
			return fmt.Errorf("review_passes.%s must be positive", count.name)
		}
	}
	for _, d := range []struct{ name, value string }{
		{"pass_timeout", rp.PassTimeout}, {"poll_interval", rp.PollInterval}, {"quiet_time", rp.QuietTime},
	} {
		if parsed, err := time.ParseDuration(d.value); err != nil || parsed <= 0 {
			return fmt.Errorf("review_passes.%s must be a positive duration, got %q", d.name, d.value)
		}
	}
	// A reviewer reports through submit_review, one of Legato's MCP tools.
	if rp.Enabled && !cfg.Agents.MCP.Enabled {
		return fmt.Errorf("review_passes.enabled needs agents.mcp.enabled: a reviewer reports its findings through Legato's submit_review tool")
	}
	// The default column is checked only once review passes are on: a
	// board without a Review column loads while they are off.
	if rp.Enabled && rp.ReviewColumn != "" && !boardHasColumn(cfg, rp.ReviewColumn) {
		return fmt.Errorf("review_passes.review_column %q is not a board column", rp.ReviewColumn)
	}
	if rp.Reviewer.Model != "" && rp.Reviewer.Tier != "" {
		return fmt.Errorf("review_passes.reviewer takes model or tier, not both")
	}
	if rp.Reviewer.Agent != "" {
		adapter, ok := cfg.Adapters[rp.Reviewer.Agent]
		if !ok {
			if _, known := supportedSwarmAgents[rp.Reviewer.Agent]; !known {
				return fmt.Errorf("review_passes.reviewer.agent %q is not configured", rp.Reviewer.Agent)
			}
		}
		if rp.Reviewer.Tier != "" {
			if _, ok := adapter.Tiers[rp.Reviewer.Tier]; !ok {
				return fmt.Errorf("review_passes.reviewer.tier %q is not configured for adapter %q", rp.Reviewer.Tier, rp.Reviewer.Agent)
			}
		}
	}
	if rp.GitHubCredential != "" {
		credential, ok := findCredential(cfg, rp.GitHubCredential)
		if !ok {
			return fmt.Errorf("review_passes.github_credential %q is not a configured credential", rp.GitHubCredential)
		}
		if credential.Profile != "github-reviewer" {
			return fmt.Errorf("review_passes.github_credential %q is on the %s profile, not github-reviewer", rp.GitHubCredential, credential.Profile)
		}
	}
	if !rp.Enabled {
		return nil
	}
	if rp.Reviewer.Agent == "" {
		return fmt.Errorf("review_passes.reviewer.agent is required when review passes are enabled")
	}
	if rp.GitHubCredential == "" {
		return fmt.Errorf("review_passes.github_credential is required when review passes are enabled")
	}
	return nil
}

func boardHasColumn(cfg *Config, name string) bool {
	for _, column := range cfg.Board.Columns {
		if column.Name == name {
			return true
		}
	}
	return false
}

func findCredential(cfg *Config, name string) (CredentialConfig, bool) {
	for _, credential := range cfg.Credentials {
		if strings.EqualFold(credential.Name, name) {
			return credential, true
		}
	}
	return CredentialConfig{}, false
}
