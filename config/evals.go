package config

import "fmt"

// EvalsConfig is how evals run on this Legato (spec LEG-905). See
// docs/ai/evals.md.
type EvalsConfig struct {
	// MaxConcurrent is how many eval trials may hold a place at once (a
	// trial waiting to start counts); a shadow over it is skipped. 2 when
	// unset.
	MaxConcurrent int `yaml:"max_concurrent"`
}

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
	return nil
}
