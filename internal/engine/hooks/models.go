package hooks

import (
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/cpave3/legato/internal/leaf/launchmodel"
)

// Aliases to the stdlib leaf types shared with internal/service.
type (
	LaunchModelOption     = launchmodel.Option
	ModelCapabilities     = launchmodel.Capabilities
	LaunchModelRequest    = launchmodel.Request
	LaunchModelResolution = launchmodel.Resolution
)

// ErrInvalidModel reports a launch model that is malformed, unsupported by the
// chosen adapter, unavailable for its provider, or blocked by workspace trust.
var ErrInvalidModel = launchmodel.ErrInvalid

// ShellCapabilities describes launch-time model capabilities for a plain shell.
func ShellCapabilities() ModelCapabilities { return launchmodel.ShellCapabilities() }

// validateRawModel trims outer whitespace (preserving internal spaces, such as
// provider-qualified Chimera model names) and rejects empty or control-char values.
func validateRawModel(raw string) (string, error) {
	model := strings.TrimSpace(raw)
	if model == "" {
		return "", fmt.Errorf("%w: model name is empty", ErrInvalidModel)
	}
	for _, r := range model {
		if unicode.IsControl(r) {
			return "", fmt.Errorf("%w: model name contains control characters", ErrInvalidModel)
		}
	}
	return model, nil
}

// LaunchArgsContainModel reports whether args include a --model or -m flag.
func LaunchArgsContainModel(args []string) bool { return launchmodel.ArgsContainModel(args) }

// stripModelFlags removes --model/-m flags and their values from base adapter
// launch_args when an explicit per-launch model overrides them.
func stripModelFlags(args []string) []string {
	if !LaunchArgsContainModel(args) {
		return args
	}
	out := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--model" || arg == "-m" {
			if i+1 < len(args) {
				i++
			}
			continue
		}
		if strings.HasPrefix(arg, "--model=") || strings.HasPrefix(arg, "-m=") {
			continue
		}
		out = append(out, arg)
	}
	return out
}

func configuredModelList(static []string, source func() []string) []string {
	raw := static
	if source != nil {
		raw = source()
	}
	var out []string
	seen := map[string]bool{}
	for _, item := range raw {
		trimmed := strings.TrimSpace(item)
		if trimmed == "" || seen[trimmed] {
			continue
		}
		seen[trimmed] = true
		out = append(out, trimmed)
	}
	return out
}

func dedupeModelOptions(options []LaunchModelOption, defaultModel string) []LaunchModelOption {
	out := make([]LaunchModelOption, 0, len(options))
	seen := map[string]int{}
	for _, opt := range options {
		id := strings.TrimSpace(opt.ID)
		if id == "" {
			continue
		}
		opt.ID = id
		if defaultModel != "" && id == defaultModel {
			opt.IsDefault = true
		}
		if idx, ok := seen[id]; ok {
			if out[idx].Label == "" && opt.Label != "" {
				out[idx].Label = opt.Label
			}
			if out[idx].Provider == "" && opt.Provider != "" {
				out[idx].Provider = opt.Provider
			}
			if opt.IsDefault {
				out[idx].IsDefault = true
			}
			continue
		}
		seen[id] = len(out)
		out = append(out, opt)
	}
	return out
}

func joinOptionIDs(options []LaunchModelOption, limit int) string {
	ids := make([]string, 0, min(len(options), limit))
	for _, opt := range options {
		ids = append(ids, opt.ID)
		if len(ids) >= limit {
			break
		}
	}
	if len(options) > limit {
		return strings.Join(ids, ", ") + fmt.Sprintf(" (+%d more)", len(options)-limit)
	}
	return strings.Join(ids, ", ")
}

func containsModelID(options []LaunchModelOption, id string) bool {
	return slices.ContainsFunc(options, func(o LaunchModelOption) bool { return o.ID == id })
}
