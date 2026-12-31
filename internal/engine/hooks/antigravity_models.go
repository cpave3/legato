package hooks

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"
)

const (
	agyModelProbeTimeout = 8 * time.Second
	agyModelCacheTTL     = 60 * time.Second
)

type agyModelCacheEntry struct {
	models  []LaunchModelOption
	err     error
	expires time.Time
}

// SetModels configures additional model choices offered for Antigravity launches.
func (a *AntigravityAdapter) SetModels(models []string) {
	a.models = append([]string(nil), models...)
}

// SetModelsSource reads adapters.antigravity.models live on each capability read.
func (a *AntigravityAdapter) SetModelsSource(source func() []string) {
	a.modelsSource = source
}

// SetModelLister overrides how Antigravity models are enumerated (for tests).
func (a *AntigravityAdapter) SetModelLister(lister func(ctx context.Context) ([]LaunchModelOption, error)) {
	a.modelLister = lister
}

func (a *AntigravityAdapter) listAntigravityModels(ctx context.Context) ([]LaunchModelOption, error) {
	if a.modelLister != nil {
		return a.modelLister(ctx)
	}
	now := time.Now()
	a.modelCacheMu.Lock()
	if a.modelCache != nil && now.Before(a.modelCache.expires) {
		entry := *a.modelCache
		a.modelCacheMu.Unlock()
		return append([]LaunchModelOption(nil), entry.models...), entry.err
	}
	a.modelCacheMu.Unlock()

	models, err := probeAgyModels(ctx, a.command)
	a.modelCacheMu.Lock()
	a.modelCache = &agyModelCacheEntry{
		models:  append([]LaunchModelOption(nil), models...),
		err:     err,
		expires: now.Add(agyModelCacheTTL),
	}
	a.modelCacheMu.Unlock()
	return models, err
}

func probeAgyModels(ctx context.Context, command string) ([]LaunchModelOption, error) {
	probeCtx, cancel := context.WithTimeout(ctx, agyModelProbeTimeout)
	defer cancel()
	cmd := exec.CommandContext(probeCtx, command, "models")
	cmd.Env = append(os.Environ(), "AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1")
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	models := parseAgyModelsOutput(string(out))
	if len(models) == 0 {
		return nil, fmt.Errorf("%s models returned no models", command)
	}
	return models, nil
}

// parseAgyModelsOutput parses `agy models` stdout (`<id>\t<label>` or `<id>  <label>`),
// stripping any carriage-return spinner prefix on a line.
func parseAgyModelsOutput(output string) []LaunchModelOption {
	var models []LaunchModelOption
	for _, rawLine := range strings.Split(output, "\n") {
		if idx := strings.LastIndexByte(rawLine, '\r'); idx >= 0 {
			rawLine = rawLine[idx+1:]
		}
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		var id, label string
		if before, after, ok := strings.Cut(line, "\t"); ok {
			id = strings.TrimSpace(before)
			label = strings.TrimSpace(after)
		} else if idx := strings.Index(line, "  "); idx > 0 {
			id = strings.TrimSpace(line[:idx])
			label = strings.TrimSpace(line[idx:])
		} else {
			id = line
		}
		if !isAgyModelID(id) {
			continue
		}
		models = append(models, LaunchModelOption{
			ID:       id,
			Label:    label,
			Provider: "google",
			Source:   "cli",
		})
	}
	return dedupeModelOptions(models, "")
}

func isAgyModelID(id string) bool {
	if id == "" {
		return false
	}
	for i, r := range id {
		isAlnum := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
		if i == 0 && !isAlnum {
			return false
		}
		if !isAlnum && r != '.' && r != '_' && r != '-' {
			return false
		}
	}
	return true
}

// ModelCapabilities describes launch-time model selection for Antigravity.
func (a *AntigravityAdapter) ModelCapabilities(ctx context.Context, _ string) ModelCapabilities {
	listed, listErr := a.listAntigravityModels(ctx)
	enumerated := listErr == nil && len(listed) > 0

	options := append([]LaunchModelOption(nil), listed...)
	for _, id := range configuredModelList(a.models, a.modelsSource) {
		options = append(options, LaunchModelOption{
			ID:       id,
			Provider: "google",
			Source:   "adapter_config",
		})
	}
	options = dedupeModelOptions(options, "")

	note := ""
	if !enumerated {
		note = fmt.Sprintf("Could not list Antigravity models via `%s models` (%v). Enter a model ID.", a.command, listErr)
	}
	return ModelCapabilities{
		Adapter:             a.Name(),
		SupportsSelection:   true,
		SupportsEnumeration: enumerated,
		AllowsCustom:        !enumerated,
		ProviderQualified:   false,
		Models:              options,
		Providers:           []string{"google"},
		Note:                note,
	}
}

// ResolveLaunchModel validates and normalizes an Antigravity launch model.
func (a *AntigravityAdapter) ResolveLaunchModel(ctx context.Context, req LaunchModelRequest) (LaunchModelResolution, error) {
	model, err := validateRawModel(req.Model)
	if err != nil {
		return LaunchModelResolution{}, err
	}
	if prefix, rest, hasSlash := strings.Cut(model, "/"); hasSlash {
		if prefix != "google" {
			return LaunchModelResolution{}, fmt.Errorf("%w: Antigravity does not support provider %q; omit the provider prefix or use google/<model>", ErrInvalidModel, prefix)
		}
		rest = strings.TrimSpace(rest)
		if rest == "" {
			return LaunchModelResolution{}, fmt.Errorf("%w: model name after google/ is empty", ErrInvalidModel)
		}
		model = rest
	}
	configured := configuredModelList(a.models, a.modelsSource)
	listed, listErr := a.listAntigravityModels(ctx)
	if listErr == nil && len(listed) > 0 && !containsModelID(listed, model) && !slices.Contains(configured, model) {
		return LaunchModelResolution{}, fmt.Errorf("%w: Antigravity model %q is not available (available models: %s)", ErrInvalidModel, model, joinOptionIDs(listed, 8))
	}
	return LaunchModelResolution{CanonicalModel: model}, nil
}
