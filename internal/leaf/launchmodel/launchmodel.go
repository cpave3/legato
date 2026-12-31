package launchmodel

import (
	"errors"
	"strings"
)

// ErrInvalid reports a launch model that is malformed, unsupported by the
// chosen adapter, unavailable for its provider, or blocked by workspace trust.
var ErrInvalid = errors.New("invalid model")

// Option is one model choice an adapter offers ahead of launch.
type Option struct {
	ID        string `json:"id"`
	Label     string `json:"label,omitempty"`
	Provider  string `json:"provider,omitempty"`
	IsDefault bool   `json:"is_default,omitempty"`
	Source    string `json:"source,omitempty"`
}

// Capabilities describes what launch-time model selection an adapter supports,
// the models it can offer ahead of launch, and any adapter limits.
type Capabilities struct {
	Adapter             string   `json:"adapter"`
	SupportsSelection   bool     `json:"supports_selection"`
	SupportsEnumeration bool     `json:"supports_enumeration"`
	AllowsCustom        bool     `json:"allows_custom"`
	ProviderQualified   bool     `json:"provider_qualified"`
	DefaultModel        string   `json:"default_model,omitempty"`
	Models              []Option `json:"models"`
	Providers           []string `json:"providers,omitempty"`
	UntrustedProviders  []string `json:"untrusted_providers,omitempty"`
	Note                string   `json:"note,omitempty"`
	// Stale-while-revalidate metadata when options come from Legato's model cache.
	Stale      bool   `json:"stale,omitempty"`
	CachedAt   string `json:"cached_at,omitempty"`
	Refreshing bool   `json:"refreshing,omitempty"`
}

// Request asks an adapter to validate and normalize a launch model.
type Request struct {
	Model      string
	WorkingDir string
	Env        map[string]string
}

// Resolution is the validated, adapter-normalized launch selection.
type Resolution struct {
	CanonicalModel string
	Provider       string
}

// ShellCapabilities describes launch-time model capabilities for a plain shell.
func ShellCapabilities() Capabilities {
	return Capabilities{
		Adapter:           "shell",
		SupportsSelection: false,
		Models:            []Option{},
		Note:              "Shell sessions do not use a model.",
	}
}

// ArgsContainModel reports whether CLI args include a --model or -m flag.
func ArgsContainModel(args []string) bool {
	for _, arg := range args {
		if arg == "--model" || arg == "-m" || strings.HasPrefix(arg, "--model=") || strings.HasPrefix(arg, "-m=") {
			return true
		}
	}
	return false
}
