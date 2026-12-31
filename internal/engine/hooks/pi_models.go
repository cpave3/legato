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

// SetModels configures additional model choices offered for Pi launches.
func (a *PiAdapter) SetModels(models []string) {
	a.models = append([]string(nil), models...)
}

// SetModelsSource reads adapters.pi.models live on each capability read.
func (a *PiAdapter) SetModelsSource(source func() []string) {
	a.modelsSource = source
}

// SetModelsFileReader overrides how models.json is read and the environment
// consulted (for tests).
func (a *PiAdapter) SetModelsFileReader(readFile func(string) ([]byte, error), getenv func(string) string) {
	a.readFile = readFile
	a.getenv = getenv
}

type piModelEntry struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type piProviderConfig struct {
	Models []piModelEntry `json:"models"`
}

type piParsedModels struct {
	readable  bool
	readErr   string
	providers []string
	models    []LaunchModelOption
}

func (a *PiAdapter) agentDir(reqEnv map[string]string) string {
	getenv := a.getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	if dir := strings.TrimSpace(reqEnv["PI_CODING_AGENT_DIR"]); dir != "" {
		return dir
	}
	if dir := strings.TrimSpace(getenv("PI_CODING_AGENT_DIR")); dir != "" {
		return dir
	}
	home := strings.TrimSpace(reqEnv["HOME"])
	if home == "" {
		home = strings.TrimSpace(getenv("HOME"))
	}
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	if home == "" {
		return ""
	}
	return filepath.Join(home, ".pi", "agent")
}

// readPiModels reads the providers and model IDs Pi declares in its agent
// directory's models.json. A missing file is not an error for capability
// reporting: Pi also ships built-in providers that never appear in the file.
func (a *PiAdapter) readPiModels(workingDir string, reqEnv map[string]string) piParsedModels {
	_ = workingDir
	readFile := a.readFile
	if readFile == nil {
		readFile = os.ReadFile
	}
	out := piParsedModels{}
	dir := a.agentDir(reqEnv)
	if dir == "" {
		out.readErr = "no agent directory for Pi models.json"
		return out
	}
	path := filepath.Join(dir, "models.json")
	data, err := readFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			out.readErr = "no models.json found"
		} else {
			out.readErr = fmt.Sprintf("could not read %s: %v", path, err)
		}
		return out
	}
	var doc struct {
		Providers map[string]piProviderConfig `json:"providers"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		out.readErr = fmt.Sprintf("%s is not valid JSON: %v", path, err)
		return out
	}
	out.readable = true
	names := make([]string, 0, len(doc.Providers))
	for name := range doc.Providers {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		out.providers = append(out.providers, name)
		for _, model := range doc.Providers[name].Models {
			id := strings.TrimSpace(model.ID)
			if id == "" {
				continue
			}
			out.models = append(out.models, LaunchModelOption{
				ID:       name + "/" + id,
				Label:    strings.TrimSpace(model.Name),
				Provider: name,
				Source:   "models.json",
			})
		}
	}
	return out
}

// ModelCapabilities describes launch-time model selection for Pi. Models are
// provider-qualified (<provider>/<model>); Pi's model IDs may contain spaces.
func (a *PiAdapter) ModelCapabilities(_ context.Context, workingDir string) ModelCapabilities {
	cfg := a.readPiModels(workingDir, nil)
	options := append([]LaunchModelOption(nil), cfg.models...)
	for _, id := range configuredModelList(a.models, a.modelsSource) {
		provider, _, _ := strings.Cut(id, "/")
		options = append(options, LaunchModelOption{
			ID:       id,
			Provider: provider,
			Source:   "adapter_config",
		})
	}
	options = dedupeModelOptions(options, "")

	note := ""
	switch {
	case cfg.readErr != "" && strings.Contains(cfg.readErr, "not valid JSON"):
		note = "models.json is not valid JSON (" + cfg.readErr + "). Enter a provider-qualified model (<provider>/<model>)."
	case len(options) > 0:
		note = "Models are provider-qualified (<provider>/<model>). Custom models on configured providers are also accepted."
	default:
		note = "Enter a provider-qualified model (<provider>/<model>)."
	}
	return ModelCapabilities{
		Adapter:             a.Name(),
		SupportsSelection:   true,
		SupportsEnumeration: cfg.readable && len(options) > 0,
		AllowsCustom:        true,
		ProviderQualified:   true,
		Models:              options,
		Providers:           cfg.providers,
		Note:                note,
	}
}

// ResolveLaunchModel validates a provider-qualified Pi model. Pi warns and
// carries on when the model is unknown, so a launch-time choice that names
// a provider models.json does not configure is rejected here instead of
// silently starting on Pi's default.
func (a *PiAdapter) ResolveLaunchModel(_ context.Context, req LaunchModelRequest) (LaunchModelResolution, error) {
	model, err := validateRawModel(req.Model)
	if err != nil {
		return LaunchModelResolution{}, err
	}
	cfg := a.readPiModels(req.WorkingDir, req.Env)
	provider, name, hasSlash := strings.Cut(model, "/")
	if !hasSlash || strings.TrimSpace(provider) == "" || strings.TrimSpace(name) == "" {
		return LaunchModelResolution{}, fmt.Errorf("%w: Pi models must be provider-qualified (<provider>/<model>), for example %s", ErrInvalidModel, firstModelID(cfg.models))
	}
	if strings.Contains(cfg.readErr, "not valid JSON") {
		return LaunchModelResolution{}, fmt.Errorf("%w: %s", ErrInvalidModel, cfg.readErr)
	}
	if cfg.readable && len(cfg.providers) > 0 && !slices.Contains(cfg.providers, provider) {
		return LaunchModelResolution{}, fmt.Errorf("%w: Pi provider %q is not configured in models.json (available providers: %s)", ErrInvalidModel, provider, strings.Join(cfg.providers, ", "))
	}
	return LaunchModelResolution{CanonicalModel: model}, nil
}

func firstModelID(models []LaunchModelOption) string {
	if len(models) > 0 {
		return models[0].ID
	}
	return "<provider>/<model>"
}
