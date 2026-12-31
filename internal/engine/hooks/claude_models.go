package hooks

import (
	"context"
	"fmt"
	"strings"
)

// SetModels configures the model choices offered ahead of launch for Claude Code.
func (a *ClaudeCodeAdapter) SetModels(models []string) {
	a.models = append([]string(nil), models...)
}

// SetModelsSource reads adapters.claude-code.models live on each capability read.
func (a *ClaudeCodeAdapter) SetModelsSource(source func() []string) {
	a.modelsSource = source
}

// ModelCapabilities describes launch-time model selection for Claude Code.
func (a *ClaudeCodeAdapter) ModelCapabilities(_ context.Context, _ string) ModelCapabilities {
	configured := configuredModelList(a.models, a.modelsSource)
	options := make([]LaunchModelOption, 0, len(configured))
	for _, id := range configured {
		options = append(options, LaunchModelOption{
			ID:       id,
			Provider: "anthropic",
			Source:   "adapter_config",
		})
	}
	note := "Claude Code does not list models ahead of launch. Enter a model ID or alias (for example sonnet or claude-sonnet-4-6), or configure choices under adapters.claude-code.models."
	if len(options) > 0 {
		note = "Configured via adapters.claude-code.models. Custom model IDs and aliases are also accepted."
	}
	return ModelCapabilities{
		Adapter:             a.Name(),
		SupportsSelection:   true,
		SupportsEnumeration: false,
		AllowsCustom:        true,
		ProviderQualified:   false,
		Models:              dedupeModelOptions(options, ""),
		Providers:           []string{"anthropic"},
		Note:                note,
	}
}

// ResolveLaunchModel validates and normalizes a launch model for Claude Code.
// Accepts raw IDs, aliases (sonnet, opus, haiku), and anthropic/<id>.
func (a *ClaudeCodeAdapter) ResolveLaunchModel(_ context.Context, req LaunchModelRequest) (LaunchModelResolution, error) {
	model, err := validateRawModel(req.Model)
	if err != nil {
		return LaunchModelResolution{}, err
	}
	if prefix, rest, hasSlash := strings.Cut(model, "/"); hasSlash {
		if prefix != "anthropic" {
			return LaunchModelResolution{}, fmt.Errorf("%w: Claude Code does not support provider %q; omit the provider prefix or use anthropic/<model>", ErrInvalidModel, prefix)
		}
		rest = strings.TrimSpace(rest)
		if rest == "" {
			return LaunchModelResolution{}, fmt.Errorf("%w: model name after anthropic/ is empty", ErrInvalidModel)
		}
		model = rest
	}
	return LaunchModelResolution{CanonicalModel: model}, nil
}
