package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
)

// newPassSettings resolves policy once, before the pass and its pins are
// persisted, with the usage defaults of the loop's repository. A retried,
// respawned or discarded-and-pinned pass keeps its original selection.
func (s *ReviewPassService) newPassSettings(ctx context.Context, loop *store.HandoffReview, number int, repo string) (ReviewPassSettings, error) {
	settings := loopSettings(loop, s.config().Defaults)
	previous, err := s.db.GetHandoffReviewPass(ctx, loop.TaskID, number)
	if err == nil && previous != nil {
		return passSettings(*previous, settings)
	}
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return ReviewPassSettings{}, err
	}
	return s.resolveReviewerSettings(ctx, settings, repo)
}

// briefSettings are the settings a review brief's briefer runs with: the
// loop's reviewer, as a new pass would choose it (defaults, an override,
// the usage profile's account), never the author's.
func (s *ReviewPassService) briefSettings(ctx context.Context, loop *store.HandoffReview, repo string) (ReviewPassSettings, error) {
	return s.resolveReviewerSettings(ctx, loopSettings(loop, s.config().Defaults), repo)
}

// resolveReviewerSettings resolves a loop's settings into a reviewer's:
// an override over this Legato's defaults for the repository, then the
// account frozen.
func (s *ReviewPassService) resolveReviewerSettings(ctx context.Context, settings ReviewPassSettings, repo string) (ReviewPassSettings, error) {
	var err error
	if settings.ReviewerOverride == nil {
		return s.freezePassAccount(ctx, settings, repo)
	}
	defaults := s.config().Defaults
	if s.opts.ReviewerDefaults != nil {
		normalized, _ := config.NormalizeRepository(repo)
		defaults, err = s.opts.ReviewerDefaults(ctx, normalized, defaults)
		if err != nil {
			return ReviewPassSettings{}, err
		}
	}
	settings.Agent, settings.Model, settings.Tier, settings.Account = defaults.Agent, defaults.Model, defaults.Tier, defaults.Account
	o := settings.ReviewerOverride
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
	return s.freezePassAccount(ctx, settings, repo)
}

// passSettings falls back only for passes written before snapshots existed.
func passSettings(pass store.HandoffReviewPass, legacy ReviewPassSettings) (ReviewPassSettings, error) {
	if pass.ReviewerSettings == "" {
		return legacy, nil
	}
	var snapshot reviewPassSnapshot
	if err := json.Unmarshal([]byte(pass.ReviewerSettings), &snapshot); err != nil {
		return ReviewPassSettings{}, fmt.Errorf("reading reviewer settings for pass %d: %w", pass.Pass, err)
	}
	snapshot.ReviewPassSettings.accountIdentity = snapshot.AccountIdentity
	return snapshot.ReviewPassSettings, nil
}

// Only pass snapshots carry host paths; settings and adverts carry names.
type reviewPassSnapshot struct {
	ReviewPassSettings
	AccountIdentity *store.AgentAccountIdentity `json:"account_identity,omitempty"`
}

func encodePassSettings(settings ReviewPassSettings) (string, error) {
	return encodeJSON(reviewPassSnapshot{ReviewPassSettings: settings, AccountIdentity: settings.accountIdentity})
}

// freezePassAccount resolves the reviewer's Claude account for the pass. A
// Claude Code reviewer that names no account keeps the account of the
// usage profile for the loop's repository when the profile's tool is
// Claude Code too (LEG-715), as an agent started for new work would.
func (s *ReviewPassService) freezePassAccount(ctx context.Context, settings ReviewPassSettings, repo string) (ReviewPassSettings, error) {
	if settings.Agent == "claude-code" && settings.Account == "" {
		if profile, ok := s.opts.Agents.(interface {
			NewWorkDefaults(ctx context.Context, repo string) (NewWorkDefaults, error)
		}); ok {
			normalized, _ := config.NormalizeRepository(repo)
			defaults, err := profile.NewWorkDefaults(ctx, normalized)
			if err != nil {
				return ReviewPassSettings{}, err
			}
			settings.Account = defaults.AccountFor(settings.Agent)
		}
	}
	if resolver, ok := s.opts.Agents.(interface {
		resolveClaudeAccount(context.Context, AgentSpawnOptions, string) (*store.AgentAccountIdentity, error)
	}); ok {
		identity, err := resolver.resolveClaudeAccount(ctx, AgentSpawnOptions{AgentKind: settings.Agent, Account: settings.Account}, settings.Agent)
		if err != nil {
			return ReviewPassSettings{}, err
		}
		settings.accountIdentity = identity
	}
	return settings, nil
}
