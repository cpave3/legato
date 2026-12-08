package main

import (
	"context"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// usageQuotaFor is the shared quota as eval budgets read it (LEG-920): the
// kept subscription readings and the committed usage policy (never a
// provider), under the live settings.
func usageQuotaFor(cfg *config.Config, db *store.Store) *service.UsageQuota {
	readings := service.NewSubscriptionUsageService(service.SubscriptionUsageOptions{Store: db, Readers: usageReaders(cfg, db),
		ClaudeAccounts: cfg.ClaudeAccounts, PollInterval: cfg.Usage.PollIntervalDuration()})
	live := func(ctx context.Context) (*config.Config, error) { return settingsFor(db).Effective(ctx) }
	usageConfig := func(ctx context.Context) (config.UsageConfig, error) {
		c, err := live(ctx)
		if err != nil {
			return config.UsageConfig{}, err
		}
		return c.Usage, nil
	}
	policy := service.NewUsagePolicyService(service.UsagePolicyOptions{Store: db, Config: usageConfig, Readings: readings.ReadingsSnapshot})
	return service.NewUsageQuota(service.UsageQuotaOptions{
		Config:   usageConfig,
		Readings: readings.ReadingsSnapshot,
		Policy: func(ctx context.Context) (*service.UsagePolicySnapshot, error) {
			snapshot, err := policy.Snapshot(ctx)
			return &snapshot, err
		},
		// New work with no tool named takes the global scope's profile,
		// else the configured default tool.
		DefaultAgent: func(ctx context.Context) string {
			if defaults, err := usageNewWorkDefaults(db)(ctx, ""); err == nil && defaults.Agent != "" {
				return defaults.Agent
			}
			if c, err := live(ctx); err == nil {
				return c.DefaultAgentTool()
			}
			return cfg.DefaultAgentTool()
		},
	})
}
