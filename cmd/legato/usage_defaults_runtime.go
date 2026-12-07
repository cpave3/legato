package main

import (
	"context"
	"fmt"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// usageSelection reads the committed defaults for new work in a repository
// ("" for none) under the live usage settings.
func usageSelection(ctx context.Context, db *store.Store, repo string) (service.UsageSelection, error) {
	live, err := settingsFor(db).Effective(ctx)
	if err != nil {
		return service.UsageSelection{}, err
	}
	return service.UsageDefaultsFor(ctx, db, live.Usage, repo)
}

func usageNewWorkDefaults(db *store.Store) func(context.Context, string) (service.NewWorkDefaults, error) {
	return func(ctx context.Context, repo string) (service.NewWorkDefaults, error) {
		sel, err := usageSelection(ctx, db, repo)
		p := sel.Profile
		return service.NewWorkDefaults{Agent: p.Agent, Tier: p.Tier, Account: p.Account, Profile: p.Name}, err
	}
}

// usageProfileNamed reads a usage profile by name under the live usage
// settings, whether or not it is active: an eval's profile variant.
func usageProfileNamed(db *store.Store) func(context.Context, string) (service.NewWorkDefaults, error) {
	return func(ctx context.Context, name string) (service.NewWorkDefaults, error) {
		live, err := settingsFor(db).Effective(ctx)
		if err != nil {
			return service.NewWorkDefaults{}, err
		}
		p, ok := service.UsageProfileNamed(live.Usage.Profiles, name)
		if !ok {
			return service.NewWorkDefaults{}, fmt.Errorf("%q is not a usage profile", name)
		}
		return service.NewWorkDefaults{Agent: p.Agent, Tier: p.Tier, Account: p.Account, Profile: p.Name}, nil
	}
}

func usageReviewerDefaults(ctx context.Context, db *store.Store, repo string, defaults service.ReviewPassSettings) (service.ReviewPassSettings, error) {
	sel, err := usageSelection(ctx, db, repo)
	if err != nil {
		return defaults, err
	}
	if p := sel.Profile; p.Reviewer != nil {
		defaults = applyProfileReviewer(defaults, *p.Reviewer)
	}
	return defaults, nil
}

// applyProfileReviewer puts a usage profile's reviewer on the review
// defaults. A Claude Code reviewer with no account is the profile editor's
// Default account, so it becomes "default": the pass must not take the
// profile's author account for it (LEG-715).
func applyProfileReviewer(defaults service.ReviewPassSettings, r config.UsageProfileReviewer) service.ReviewPassSettings {
	defaults.Agent, defaults.Tier, defaults.Account, defaults.Model = r.Agent, r.Tier, r.Account, ""
	if r.Agent == "claude-code" && r.Account == "" {
		defaults.Account = "default"
	}
	return defaults
}

// withUsageNewWork gives an agent service's options what usage defaults for
// new work need: the defaults of the spawn's repository, and an inspector
// for the repository of a working directory the operator chose. Every
// runtime (the TUI, serve and commands) builds its agent service with it.
func withUsageNewWork(opts service.AgentServiceOptions, db *store.Store) service.AgentServiceOptions {
	opts.NewWorkDefaults = usageNewWorkDefaults(db)
	opts.UsageProfile = usageProfileNamed(db)
	opts.NewWorkInspector = checkoutInspector()
	return opts
}
