package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/cpave3/legato/config"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// The availability preflight (LEG-925, spec LEG-905 § Variants and
// rotate): before a pure, shadow or rotate trial, the full doctor check
// runs for each variant's tool. A variant that cannot run is skipped with
// one of these reasons, as "<code>: <variant>: <detail>". A spawn that
// fails after the preflight passed is unscored: infra.
const (
	// EvalSkipNotConfigured: the variant's tool is not one Legato can
	// start, its usage profile is gone, or its account is not the tool's.
	EvalSkipNotConfigured = "not_configured"
	// EvalSkipNotInstalled: the tool is missing or cannot run.
	EvalSkipNotInstalled = "not_installed"
	// EvalSkipNotSignedIn: the tool has no credentials, or its sign-in
	// check did not answer.
	EvalSkipNotSignedIn = "not_signed_in"
	// EvalSkipUnknownTier: the tier is not in adapters.<agent>.tiers now.
	EvalSkipUnknownTier = "unknown_tier"
)

// EvalToolDoctor runs the doctor's full check of one agent tool
// (Doctor.CheckAgentTool): the tool's checks, and false for a tool the
// doctor does not know, which it lets through as a spawn does.
type EvalToolDoctor interface {
	CheckAgentTool(ctx context.Context, tool string) ([]DoctorCheck, bool)
}

// EvalAvailabilityOptions are what the preflight reads, each on every call.
type EvalAvailabilityOptions struct {
	// Config is the effective configuration: the tiers, usage profiles and
	// accounts. An error fails the trial closed.
	Config func() (*config.Config, error)
	// Tools are the agent tools Legato can start (its adapters' names);
	// nil does not check the tool's name.
	Tools func() []string
	// SessionCapable is the registered adapter's settled-turn capability.
	SessionCapable func(string) bool
	// Doctor runs a tool's checks; nil checks no tool.
	Doctor EvalToolDoctor
	// MaxAge is how long a tool's checks are taken as they are; 0 is
	// DoctorReportsMaxAge.
	MaxAge time.Duration
	Now    func() time.Time
}

// EvalAvailability is the availability preflight.
type EvalAvailability struct {
	opts EvalAvailabilityOptions
	mu   sync.Mutex
	// checked is each tool's last checks and when they ran: a run's start
	// asks of every variant, and the doctor runs commands.
	checked map[string]checkedTool
}

type checkedTool struct {
	checks []DoctorCheck
	at     time.Time
}

// NewEvalAvailability makes the preflight.
func NewEvalAvailability(opts EvalAvailabilityOptions) *EvalAvailability {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.MaxAge <= 0 {
		opts.MaxAge = DoctorReportsMaxAge
	}
	return &EvalAvailability{opts: opts, checked: map[string]checkedTool{}}
}

// Variant says whether a variant can run now: "" when it can (the baseline
// always can: it changes nothing), else the reason to skip it. An error
// says it could not be told, which the caller treats as a skip.
func (a *EvalAvailability) Variant(ctx context.Context, v workflowengine.Variant) (string, error) {
	if v.IsBaseline() {
		return "", nil
	}
	if a.opts.Config == nil {
		return "", errors.New("no configuration to check the variant against")
	}
	cfg, err := a.opts.Config()
	if err != nil || cfg == nil {
		return "", fmt.Errorf("reading the configuration: %v", err)
	}
	skip := func(code, format string, args ...any) string {
		return code + ": " + v.Name + ": " + fmt.Sprintf(format, args...)
	}
	tool, tier, account := v.Agent, v.Tier, v.Account
	if v.Profile != "" {
		profile, ok := UsageProfileNamed(cfg.Usage.Profiles, v.Profile)
		if !ok {
			return skip(EvalSkipNotConfigured, "usage profile %q is not configured", v.Profile), nil
		}
		tool, tier, account = profile.Agent, profile.Tier, profile.Account
	}
	if tool == "" && v.Profile == "" {
		// A review-loop variant runs the default reviewer's tool, at its
		// tier or with its account when it names one (LEG-1086); with no
		// default reviewer the loop picks its tool as before.
		tool = cfg.ReviewPasses.Reviewer.Agent
		if tool == "" {
			return "", nil
		}
	}
	if a.opts.Tools != nil && !slices.Contains(a.opts.Tools(), tool) {
		return skip(EvalSkipNotConfigured, "%q is not an agent tool Legato can start", tool), nil
	}
	if v.Session != nil && (a.opts.SessionCapable == nil || !a.opts.SessionCapable(tool)) {
		return skip(EvalSkipNotConfigured, "%s does not support controlled sessions", tool), nil
	}
	if err := cfg.ValidateAccountSelection(tool, account); err != nil {
		return skip(EvalSkipNotConfigured, "%v", err), nil
	}
	if tier != "" {
		if _, ok := cfg.RuntimeAdapter(tool).Tiers[tier]; !ok {
			return skip(EvalSkipUnknownTier, "tier %q is not in adapters.%s.tiers", tier, tool), nil
		}
	}
	for _, c := range a.toolChecks(ctx, tool) {
		if c.Result == DoctorOK || c.Result == DoctorSkipped {
			continue
		}
		code := EvalSkipNotSignedIn
		if c.ID == tool {
			code = EvalSkipNotInstalled
		}
		detail := c.Detail
		if detail == "" {
			detail = string(c.Result)
		}
		return skip(code, "%s", detail), nil
	}
	return "", nil
}

// toolChecks are a tool's doctor checks, run again when older than MaxAge.
func (a *EvalAvailability) toolChecks(ctx context.Context, tool string) []DoctorCheck {
	if a.opts.Doctor == nil {
		return nil
	}
	now := a.opts.Now()
	a.mu.Lock()
	last, ok := a.checked[tool]
	a.mu.Unlock()
	if ok && now.Sub(last.at) < a.opts.MaxAge {
		return last.checks
	}
	// A tool the doctor does not know has no checks: it is let through,
	// as a spawn lets it through.
	checks, _ := a.opts.Doctor.CheckAgentTool(ctx, tool)
	a.mu.Lock()
	a.checked[tool] = checkedTool{checks: checks, at: now}
	a.mu.Unlock()
	return checks
}

// Check is the preflight as a shadow's pre-start check
// (EvalShadowOptions.PreStart): the trial's variant.
func (a *EvalAvailability) Check() EvalTrialCheck {
	return func(ctx context.Context, candidate EvalTrialCandidate) (string, error) {
		bound, err := parseRunVariant(candidate.Trial.VariantJSON)
		if err != nil || bound == nil {
			return "", err
		}
		return a.Variant(ctx, bound.Variant)
	}
}
