package config

import "fmt"

// EvalsConfig is how evals run on this Legato (spec LEG-905). See
// docs/ai/evals.md.
type EvalsConfig struct {
	// MaxConcurrent is how many eval trials may hold a place at once (a
	// trial waiting to start counts); a shadow over it is skipped. 2 when
	// unset.
	MaxConcurrent int `yaml:"max_concurrent"`
	// Budgets is whether evals' own budgets hold trials back:
	// EvalBudgetsEnforce (the default, "" too) or EvalBudgetsOff. Off lifts
	// every eval's own caps and TrialsPerDay and TokensPerDay; the meter
	// ceiling and latched usage rules still hold, since they guard the
	// operator's shared quota.
	Budgets string `yaml:"budgets"`
	// TrialsPerDay and TokensPerDay are caps over every eval's trials
	// together, per local day, on top of each eval's own; 0 is none.
	// --over-budget does not lift them; evals.budgets: off does.
	TrialsPerDay int `yaml:"trials_per_day"`
	TokensPerDay int `yaml:"tokens_per_day"`
}

// The values of evals.budgets.
const (
	EvalBudgetsEnforce = "enforce"
	EvalBudgetsOff     = "off"
)

// BudgetsOff says evals.budgets is off.
func (e EvalsConfig) BudgetsOff() bool { return e.Budgets == EvalBudgetsOff }

// DefaultEvalsMaxConcurrent is evals.max_concurrent when unset.
const DefaultEvalsMaxConcurrent = 2

// MaxConcurrentTrials is evals.max_concurrent, its default when unset.
func (e EvalsConfig) MaxConcurrentTrials() int {
	if e.MaxConcurrent > 0 {
		return e.MaxConcurrent
	}
	return DefaultEvalsMaxConcurrent
}

// validateEvals checks evals.*.
func validateEvals(cfg *Config) error {
	if cfg.Evals.MaxConcurrent < 0 {
		return fmt.Errorf("evals.max_concurrent must not be negative")
	}
	switch cfg.Evals.Budgets {
	case "", EvalBudgetsEnforce, EvalBudgetsOff:
	default:
		return fmt.Errorf("evals.budgets must be %s or %s, not %q", EvalBudgetsEnforce, EvalBudgetsOff, cfg.Evals.Budgets)
	}
	if cfg.Evals.TrialsPerDay < 0 {
		return fmt.Errorf("evals.trials_per_day must not be negative")
	}
	if cfg.Evals.TokensPerDay < 0 {
		return fmt.Errorf("evals.tokens_per_day must not be negative")
	}
	return nil
}
