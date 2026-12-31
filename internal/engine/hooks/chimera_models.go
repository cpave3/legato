package hooks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

// SetModels configures additional model choices offered for Chimera launches.
func (a *ChimeraAdapter) SetModels(models []string) {
	a.models = append([]string(nil), models...)
}

// SetModelsSource reads adapters.chimera.models live on each capability read.
func (a *ChimeraAdapter) SetModelsSource(source func() []string) {
	a.modelsSource = source
}

// SetConfigReader overrides how Chimera's config.json and env vars are read (for tests).
func (a *ChimeraAdapter) SetConfigReader(readFile func(string) ([]byte, error), getenv func(string) string) {
	a.readFile = readFile
	a.getenv = getenv
}

type chimeraProviderConfig struct {
	Name   string `json:"name"`
	ID     string `json:"id"`
	APIKey string `json:"apiKey"`
}

type chimeraModelMeta struct {
	DisplayName string `json:"displayName"`
	Name        string `json:"name"`
	Label       string `json:"label"`
}

type chimeraParsedConfig struct {
	readable     bool
	readErr      string
	defaultModel string
	providers    map[string]chimeraProviderConfig
	models       []LaunchModelOption
}

func (a *ChimeraAdapter) readChimeraConfig(workingDir string, reqEnv map[string]string) chimeraParsedConfig {
	readFile := a.readFile
	if readFile == nil {
		readFile = os.ReadFile
	}
	getenv := a.getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	home := reqEnv["HOME"]
	if home == "" {
		home = getenv("HOME")
	}
	if home == "" {
		home, _ = os.UserHomeDir()
	}

	out := chimeraParsedConfig{
		providers: map[string]chimeraProviderConfig{},
	}
	modelMap := map[string]LaunchModelOption{}

	var paths []string
	if home != "" {
		paths = append(paths, filepath.Join(home, ".chimera", "config.json"))
	}
	if wd := strings.TrimSpace(workingDir); wd != "" {
		projectPath := filepath.Join(wd, ".chimera", "config.json")
		if len(paths) == 0 || paths[0] != projectPath {
			paths = append(paths, projectPath)
		}
	}

	for idx, path := range paths {
		data, err := readFile(path)
		if err != nil {
			if idx == 0 {
				if errors.Is(err, os.ErrNotExist) {
					out.readErr = "no ~/.chimera/config.json found"
				} else {
					out.readErr = fmt.Sprintf("could not read %s: %v", path, err)
				}
			}
			continue
		}
		var doc struct {
			DefaultModel string                     `json:"defaultModel"`
			Providers    json.RawMessage            `json:"providers"`
			Models       map[string]json.RawMessage `json:"models"`
		}
		if err := json.Unmarshal(data, &doc); err != nil {
			out.readErr = fmt.Sprintf("%s is not valid JSON: %v", path, err)
			return out
		}
		out.readable = true
		out.readErr = ""
		if dm := strings.TrimSpace(doc.DefaultModel); dm != "" {
			out.defaultModel = dm
		}
		for name, prov := range parseChimeraProviders(doc.Providers) {
			out.providers[name] = prov
		}
		for id, raw := range doc.Models {
			trimmed := strings.TrimSpace(id)
			if trimmed == "" {
				continue
			}
			provider, _, _ := strings.Cut(trimmed, "/")
			var meta chimeraModelMeta
			_ = json.Unmarshal(raw, &meta)
			label := meta.DisplayName
			if label == "" {
				label = meta.Label
			}
			if label == "" {
				label = meta.Name
			}
			modelMap[trimmed] = LaunchModelOption{
				ID:       trimmed,
				Label:    label,
				Provider: provider,
				Source:   "config",
			}
		}
	}

	if out.defaultModel != "" {
		if _, ok := modelMap[out.defaultModel]; !ok {
			provider, _, _ := strings.Cut(out.defaultModel, "/")
			modelMap[out.defaultModel] = LaunchModelOption{
				ID:        out.defaultModel,
				Provider:  provider,
				IsDefault: true,
				Source:    "config",
			}
		}
	}

	keys := make([]string, 0, len(modelMap))
	for k := range modelMap {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	// Put defaultModel first when present.
	if out.defaultModel != "" {
		if opt, ok := modelMap[out.defaultModel]; ok {
			opt.IsDefault = true
			out.models = append(out.models, opt)
		}
	}
	for _, k := range keys {
		if k == out.defaultModel {
			continue
		}
		out.models = append(out.models, modelMap[k])
	}
	return out
}

func parseChimeraProviders(raw json.RawMessage) map[string]chimeraProviderConfig {
	out := map[string]chimeraProviderConfig{}
	if len(raw) == 0 {
		return out
	}
	var byName map[string]chimeraProviderConfig
	if json.Unmarshal(raw, &byName) == nil && len(byName) > 0 {
		for name, p := range byName {
			if trimmed := strings.TrimSpace(name); trimmed != "" {
				out[trimmed] = p
			}
		}
		return out
	}
	var list []chimeraProviderConfig
	if json.Unmarshal(raw, &list) == nil {
		for _, p := range list {
			name := strings.TrimSpace(p.Name)
			if name == "" {
				name = strings.TrimSpace(p.ID)
			}
			if name != "" {
				out[name] = p
			}
		}
	}
	return out
}

func sortedMapKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// ModelCapabilities describes launch-time model selection for Chimera.
func (a *ChimeraAdapter) ModelCapabilities(_ context.Context, workingDir string) ModelCapabilities {
	cfg := a.readChimeraConfig(workingDir, nil)
	options := append([]LaunchModelOption(nil), cfg.models...)
	for _, id := range configuredModelList(a.models, a.modelsSource) {
		provider, _, _ := strings.Cut(id, "/")
		options = append(options, LaunchModelOption{
			ID:       id,
			Provider: provider,
			Source:   "adapter_config",
		})
	}
	options = dedupeModelOptions(options, cfg.defaultModel)
	providers := sortedMapKeys(cfg.providers)

	note := ""
	switch {
	case cfg.readErr != "":
		note = "Chimera config unavailable (" + cfg.readErr + "). Enter a provider-qualified model (<provider>/<model>)."
	case len(options) == 0 && len(providers) > 0:
		note = "Providers configured (" + strings.Join(providers, ", ") + "). Enter a provider-qualified model (<provider>/<model>)."
	case len(options) > 0:
		note = "Models are provider-qualified (<provider>/<model>). Custom models on configured providers are also accepted."
	}

	return ModelCapabilities{
		Adapter:             a.Name(),
		SupportsSelection:   true,
		SupportsEnumeration: cfg.readable && len(options) > 0,
		AllowsCustom:        true,
		ProviderQualified:   true,
		DefaultModel:        cfg.defaultModel,
		Models:              options,
		Providers:           providers,
		Note:                note,
	}
}

// ResolveLaunchModel validates a provider-qualified Chimera model (preserving
// internal spaces, e.g. "local/My Model Name") against configured providers.
func (a *ChimeraAdapter) ResolveLaunchModel(_ context.Context, req LaunchModelRequest) (LaunchModelResolution, error) {
	model, err := validateRawModel(req.Model)
	if err != nil {
		return LaunchModelResolution{}, err
	}
	cfg := a.readChimeraConfig(req.WorkingDir, req.Env)
	provider, name, hasSlash := strings.Cut(model, "/")
	if !hasSlash || strings.TrimSpace(provider) == "" || strings.TrimSpace(name) == "" {
		example := "<provider>/<model>"
		if cfg.defaultModel != "" {
			example = cfg.defaultModel
		}
		return LaunchModelResolution{}, fmt.Errorf("%w: Chimera models must be provider-qualified (<provider>/<model>), for example %s", ErrInvalidModel, example)
	}
	if cfg.readErr != "" && strings.Contains(cfg.readErr, "not valid JSON") {
		return LaunchModelResolution{}, fmt.Errorf("%w: %s", ErrInvalidModel, cfg.readErr)
	}
	if cfg.readable && len(cfg.providers) > 0 {
		prov, ok := cfg.providers[provider]
		if !ok {
			available := sortedMapKeys(cfg.providers)
			return LaunchModelResolution{}, fmt.Errorf("%w: Chimera provider %q is not configured (available providers: %s)", ErrInvalidModel, provider, strings.Join(available, ", "))
		}
		if envName, ok := strings.CutPrefix(prov.APIKey, "env:"); ok {
			getenv := a.getenv
			if getenv == nil {
				getenv = os.Getenv
			}
			val := req.Env[envName]
			if val == "" {
				val = getenv(envName)
			}
			if val == "" {
				return LaunchModelResolution{}, fmt.Errorf("%w: Chimera provider %q requires %s, which is not set", ErrInvalidModel, provider, envName)
			}
		}
	}
	// Preserve canonical provider/model including internal spaces.
	return LaunchModelResolution{CanonicalModel: model, Provider: ""}, nil
}

// Keep slices imported only if used elsewhere — check not needed here.
var _ = slices.Contains[[]string, string]
