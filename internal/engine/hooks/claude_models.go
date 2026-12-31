package hooks

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// claudeBuiltinAliases are the built-in model aliases Claude Code CLI accepts
// via --model, offered so the launch picker always has selectable choices even
// before sessions have been observed or adapters.claude-code.models is configured.
var claudeBuiltinAliases = []LaunchModelOption{
	{ID: "sonnet", Label: "Sonnet (alias)", Provider: "anthropic", Source: "alias"},
	{ID: "opus", Label: "Opus (alias)", Provider: "anthropic", Source: "alias"},
	{ID: "haiku", Label: "Haiku (alias)", Provider: "anthropic", Source: "alias"},
}

// SetModels configures the model choices offered ahead of launch for Claude Code.
func (a *ClaudeCodeAdapter) SetModels(models []string) {
	a.models = append([]string(nil), models...)
}

// SetModelsSource reads adapters.claude-code.models live on each capability read.
func (a *ClaudeCodeAdapter) SetModelsSource(source func() []string) {
	a.modelsSource = source
}

// SetConfigReader overrides how ~/.claude/settings.json and env vars are read (for tests).
func (a *ClaudeCodeAdapter) SetConfigReader(readFile func(string) ([]byte, error), getenv func(string) string) {
	a.readFile = readFile
	a.getenv = getenv
}

func (a *ClaudeCodeAdapter) readClaudeDefaultModel() string {
	readFile := a.readFile
	if readFile == nil {
		readFile = os.ReadFile
	}
	getenv := a.getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	dir := getenv("CLAUDE_CONFIG_DIR")
	if dir == "" {
		home := getenv("HOME")
		if home == "" {
			home, _ = os.UserHomeDir()
		}
		if home != "" {
			dir = filepath.Join(home, ".claude")
		}
	}
	if dir == "" {
		return ""
	}
	data, err := readFile(filepath.Join(dir, "settings.json"))
	if err != nil {
		return ""
	}
	var doc struct {
		Model string `json:"model"`
	}
	if json.Unmarshal(data, &doc) != nil {
		return ""
	}
	return strings.TrimSpace(doc.Model)
}

func (a *ClaudeCodeAdapter) tierModels() []string {
	if len(a.tiers) == 0 {
		return nil
	}
	names := make([]string, 0, len(a.tiers))
	for name := range a.tiers {
		names = append(names, name)
	}
	sort.Strings(names)
	var out []string
	for _, name := range names {
		args := a.tiers[name]
		for i := 0; i < len(args); i++ {
			if (args[i] == "--model" || args[i] == "-m") && i+1 < len(args) {
				if val := strings.TrimSpace(args[i+1]); val != "" {
					out = append(out, val)
				}
				i++
			} else if val, ok := strings.CutPrefix(args[i], "--model="); ok {
				if trimmed := strings.TrimSpace(val); trimmed != "" {
					out = append(out, trimmed)
				}
			}
		}
	}
	return out
}

// ModelCapabilities describes launch-time model selection for Claude Code.
func (a *ClaudeCodeAdapter) ModelCapabilities(_ context.Context, _ string) ModelCapabilities {
	defaultModel := a.readClaudeDefaultModel()
	configured := configuredModelList(a.models, a.modelsSource)
	options := make([]LaunchModelOption, 0, len(configured)+len(claudeBuiltinAliases)+2)
	if defaultModel != "" {
		options = append(options, LaunchModelOption{
			ID:        defaultModel,
			Provider:  "anthropic",
			IsDefault: true,
			Source:    "config",
		})
	}
	for _, id := range configured {
		options = append(options, LaunchModelOption{
			ID:       id,
			Provider: "anthropic",
			Source:   "adapter_config",
		})
	}
	for _, id := range a.tierModels() {
		options = append(options, LaunchModelOption{
			ID:       id,
			Provider: "anthropic",
			Source:   "tier",
		})
	}
	options = append(options, claudeBuiltinAliases...)
	note := "Includes configured models, cached session models, and Claude Code aliases (sonnet, opus, haiku). Add full IDs under adapters.claude-code.models."
	return ModelCapabilities{
		Adapter:             a.Name(),
		SupportsSelection:   true,
		SupportsEnumeration: false,
		AllowsCustom:        true,
		ProviderQualified:   false,
		DefaultModel:        defaultModel,
		Models:              dedupeModelOptions(options, defaultModel),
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
