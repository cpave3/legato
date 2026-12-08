package service

import (
	"context"
	"strings"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
)

// UsageQuota is the shared quota as eval budgets read it (EvalQuota,
// LEG-920): the meters an agent selection draws on, each with its kept
// reading and the usage rule on it that is latched. It reads the cache of
// readings and the committed policy, never a provider.
type UsageQuota struct {
	opts UsageQuotaOptions
}

// UsageQuotaOptions are what the quota reads, each on every call.
type UsageQuotaOptions struct {
	// Config is the usage configuration: profiles and rules.
	Config func(context.Context) (config.UsageConfig, error)
	// Readings are the kept readings (SubscriptionUsageService.
	// ReadingsSnapshot); nil reads none.
	Readings func(context.Context) (SubscriptionUsage, error)
	// Policy is the committed usage policy, whose latches are read; nil (or
	// a nil snapshot) has none.
	Policy func(context.Context) (*UsagePolicySnapshot, error)
	// DefaultAgent is the agent tool new work takes when none is named.
	DefaultAgent func(context.Context) string
}

// NewUsageQuota makes the quota.
func NewUsageQuota(opts UsageQuotaOptions) *UsageQuota { return &UsageQuota{opts: opts} }

// Meters are the meters a draw draws on: every window its subscription
// reports. A reading counts while its windows are kept, stale or not (a
// stale value still says how full the meter was); a subscription Legato
// cannot tell before a request draws on none.
func (q *UsageQuota) Meters(ctx context.Context, draw EvalDraw) ([]EvalMeter, error) {
	var cfg config.UsageConfig
	if q.opts.Config != nil {
		var err error
		if cfg, err = q.opts.Config(ctx); err != nil {
			return nil, err
		}
	}
	agent, account := draw.Agent, draw.Account
	if draw.Profile != "" {
		if profile, ok := UsageProfileNamed(cfg.Profiles, draw.Profile); ok {
			agent, account = profile.Agent, profile.Account
		}
	}
	if agent == "" && q.opts.DefaultAgent != nil {
		agent = q.opts.DefaultAgent(ctx)
	}
	subscription := store.UsageSubscriptionOf(agent, account)
	if subscription == "" {
		return nil, nil
	}
	provider, acct, _ := strings.Cut(subscription, ":")
	var windows []string
	for _, p := range config.UsageProviders() {
		if p.ID == provider {
			windows = p.Windows
		}
	}
	readings := map[string]float64{}
	if q.opts.Readings != nil {
		snapshot, err := q.opts.Readings(ctx)
		if err != nil {
			return nil, err
		}
		for _, p := range snapshot.Providers {
			if p.Provider != subscription {
				continue
			}
			for _, w := range p.Windows {
				readings[w.Meter] = w.UsedPercent
			}
		}
	}
	latched, err := q.latched(ctx, cfg)
	if err != nil {
		return nil, err
	}
	out := make([]EvalMeter, 0, len(windows))
	for _, window := range windows {
		qualified := provider + "." + window
		if acct != "" {
			qualified = provider + "." + acct + "." + window
		}
		m := EvalMeter{Meter: qualified, Latched: latched[qualified]}
		m.Percent, m.Read = readings[window]
		out = append(out, m)
	}
	return out, nil
}

// latched are the usage rules latched now, in the global scope or any
// repository scope, by the meter they are on.
func (q *UsageQuota) latched(ctx context.Context, cfg config.UsageConfig) (map[string]string, error) {
	out := map[string]string{}
	if q.opts.Policy == nil {
		return out, nil
	}
	snapshot, err := q.opts.Policy(ctx)
	if err != nil || snapshot == nil {
		return out, err
	}
	held := map[string]bool{snapshot.Active.Latch.Rule: true}
	for _, scope := range snapshot.Scopes {
		held[scope.Active.Latch.Rule] = true
	}
	for _, rule := range cfg.Rules {
		if rule.Order != nil && held[usageRuleIdentity(rule)] {
			if _, seen := out[rule.Meter]; !seen {
				out[rule.Meter] = rule.Name
			}
		}
	}
	return out, nil
}
