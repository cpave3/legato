package hooks

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/pelletier/go-toml/v2"
)

const (
	codexModelProbeTimeout = 4 * time.Second
	codexModelCacheTTL     = 60 * time.Second
	codexModelLineLimit    = 4 << 20
)

type codexModelCacheEntry struct {
	models  []LaunchModelOption
	err     error
	expires time.Time
}

// SetModels configures additional model choices offered for Codex launches.
func (a *CodexAdapter) SetModels(models []string) {
	a.models = append([]string(nil), models...)
}

// SetModelsSource reads adapters.codex.models live on each capability read.
func (a *CodexAdapter) SetModelsSource(source func() []string) {
	a.modelsSource = source
}

// SetConfigReader overrides how Codex config.toml and env vars are read (for tests).
func (a *CodexAdapter) SetConfigReader(readFile func(string) ([]byte, error), getenv func(string) string) {
	a.readFile = readFile
	a.getenv = getenv
}

// SetModelLister overrides how Codex models are enumerated via `codex app-server` (for tests).
func (a *CodexAdapter) SetModelLister(lister func(ctx context.Context, workingDir string, env map[string]string) ([]LaunchModelOption, error)) {
	a.modelLister = lister
}

type codexConfigDoc struct {
	Model          string                         `toml:"model"`
	ModelProvider  string                         `toml:"model_provider"`
	ModelProviders map[string]map[string]any      `toml:"model_providers"`
	Projects       map[string]codexProjectTrust   `toml:"projects"`
}

type codexProjectTrust struct {
	TrustLevel string `toml:"trust_level"`
}

type codexParsedConfig struct {
	codexHome          string
	activeProvider     string
	defaultModel       string
	availableProviders map[string]bool
	untrustedProviders []string
	projectTrusted     bool
	untrustedProjModel string
	untrustedProjProv  string
}

func (a *CodexAdapter) readCodexConfig(workingDir string, reqEnv map[string]string) codexParsedConfig {
	readFile := a.readFile
	if readFile == nil {
		readFile = os.ReadFile
	}
	getenv := a.getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	codexHome := reqEnv["CODEX_HOME"]
	if codexHome == "" {
		codexHome = getenv("CODEX_HOME")
	}
	if codexHome == "" {
		home := reqEnv["HOME"]
		if home == "" {
			home = getenv("HOME")
		}
		if home == "" {
			home, _ = os.UserHomeDir()
		}
		if home != "" {
			codexHome = filepath.Join(home, ".codex")
		}
	}

	out := codexParsedConfig{
		codexHome:          codexHome,
		activeProvider:     "openai",
		availableProviders: map[string]bool{"openai": true},
	}

	var global codexConfigDoc
	if codexHome != "" {
		if data, err := readFile(filepath.Join(codexHome, "config.toml")); err == nil {
			_ = toml.Unmarshal(data, &global)
		}
	}
	if dm := strings.TrimSpace(global.Model); dm != "" {
		out.defaultModel = dm
	}
	if mp := strings.TrimSpace(global.ModelProvider); mp != "" {
		out.activeProvider = mp
		out.availableProviders[mp] = true
	}
	for name := range global.ModelProviders {
		if trimmed := strings.TrimSpace(name); trimmed != "" {
			out.availableProviders[trimmed] = true
		}
	}

	wd := strings.TrimSpace(workingDir)
	if wd == "" {
		return out
	}
	out.projectTrusted = codexWorkspaceTrusted(wd, global.Projects)

	data, err := readFile(filepath.Join(wd, ".codex", "config.toml"))
	if err != nil {
		return out
	}
	var project codexConfigDoc
	if toml.Unmarshal(data, &project) != nil {
		return out
	}
	if out.projectTrusted {
		if dm := strings.TrimSpace(project.Model); dm != "" {
			out.defaultModel = dm
		}
		if mp := strings.TrimSpace(project.ModelProvider); mp != "" {
			out.activeProvider = mp
			out.availableProviders[mp] = true
		}
		for name := range project.ModelProviders {
			if trimmed := strings.TrimSpace(name); trimmed != "" {
				out.availableProviders[trimmed] = true
			}
		}
		return out
	}

	// Untrusted workspace: project-only providers and project model overrides are ignored by Codex.
	untrusted := map[string]bool{}
	for name := range project.ModelProviders {
		trimmed := strings.TrimSpace(name)
		if trimmed != "" && !out.availableProviders[trimmed] {
			untrusted[trimmed] = true
		}
	}
	if mp := strings.TrimSpace(project.ModelProvider); mp != "" && !out.availableProviders[mp] {
		untrusted[mp] = true
	}
	out.untrustedProviders = sortedMapKeys(untrusted)
	if mp := strings.TrimSpace(project.ModelProvider); untrusted[mp] {
		out.untrustedProjProv = mp
		out.untrustedProjModel = strings.TrimSpace(project.Model)
	}
	return out
}

func codexWorkspaceTrusted(workDir string, projects map[string]codexProjectTrust) bool {
	if len(projects) == 0 || workDir == "" {
		return false
	}
	resolved := canonicalPath(workDir)
	trusted := map[string]bool{}
	for rawPath, entry := range projects {
		if strings.EqualFold(strings.TrimSpace(entry.TrustLevel), "trusted") {
			trusted[canonicalPath(rawPath)] = true
		}
	}
	cur := resolved
	for {
		if trusted[cur] {
			return true
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return false
}

func canonicalPath(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		abs = filepath.Clean(p)
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		return real
	}
	return abs
}

func (a *CodexAdapter) listCodexModels(ctx context.Context, workingDir string, reqEnv map[string]string, cfg codexParsedConfig) ([]LaunchModelOption, error) {
	if a.modelLister != nil {
		return a.modelLister(ctx, workingDir, reqEnv)
	}
	cacheKey := cfg.codexHome + "|" + cfg.activeProvider + "|"
	if cfg.projectTrusted {
		cacheKey += canonicalPath(workingDir)
	}
	now := time.Now()
	a.modelCacheMu.Lock()
	if entry, ok := a.modelCache[cacheKey]; ok && now.Before(entry.expires) {
		a.modelCacheMu.Unlock()
		return append([]LaunchModelOption(nil), entry.models...), entry.err
	}
	a.modelCacheMu.Unlock()

	models, err := probeCodexAppServerModels(ctx, workingDir, reqEnv, a.getenv)
	a.modelCacheMu.Lock()
	if a.modelCache == nil {
		a.modelCache = map[string]codexModelCacheEntry{}
	}
	a.modelCache[cacheKey] = codexModelCacheEntry{
		models:  append([]LaunchModelOption(nil), models...),
		err:     err,
		expires: now.Add(codexModelCacheTTL),
	}
	a.modelCacheMu.Unlock()
	return models, err
}

func probeCodexAppServerModels(ctx context.Context, workingDir string, reqEnv map[string]string, getenv func(string) string) ([]LaunchModelOption, error) {
	path, err := exec.LookPath("codex")
	if err != nil {
		return nil, errors.New("codex is not on PATH")
	}
	probeCtx, cancel := context.WithTimeout(ctx, codexModelProbeTimeout)
	defer cancel()

	cmd := exec.Command(path, "app-server")
	if workingDir != "" {
		cmd.Dir = workingDir
	}
	env := os.Environ()
	for k, v := range reqEnv {
		env = append(env, k+"="+v)
	}
	if getenv != nil {
		if ch := getenv("CODEX_HOME"); ch != "" && reqEnv["CODEX_HOME"] == "" {
			env = append(env, "CODEX_HOME="+ch)
		}
	}
	cmd.Env = env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()
	defer func() {
		_ = stdin.Close()
		select {
		case <-exited:
		case <-time.After(300 * time.Millisecond):
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			<-exited
		}
	}()

	type outcome struct {
		models []LaunchModelOption
		err    error
	}
	done := make(chan outcome, 1)
	go func() {
		models, err := codexAppServerModelList(stdin, stdout)
		done <- outcome{models, err}
	}()
	select {
	case out := <-done:
		return out.models, out.err
	case <-probeCtx.Done():
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		return nil, errors.New("codex app-server did not answer model/list in time")
	}
}

func codexAppServerModelList(in io.Writer, out io.Reader) ([]LaunchModelOption, error) {
	type rpcFrame struct {
		ID     *int64          `json:"id,omitempty"`
		Method string          `json:"method,omitempty"`
		Params any             `json:"params,omitempty"`
		Result json.RawMessage `json:"result,omitempty"`
		Error  *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error,omitempty"`
	}
	scanner := bufio.NewScanner(out)
	scanner.Buffer(make([]byte, 64<<10), codexModelLineLimit)
	send := func(f rpcFrame) error {
		data, err := json.Marshal(f)
		if err != nil {
			return err
		}
		_, err = in.Write(append(data, '\n'))
		return err
	}
	await := func(id int64) (rpcFrame, error) {
		for scanner.Scan() {
			var f rpcFrame
			if json.Unmarshal(scanner.Bytes(), &f) != nil || f.ID == nil || *f.ID != id || f.Method != "" {
				continue
			}
			return f, nil
		}
		return rpcFrame{}, errors.New("codex app-server closed before answering")
	}
	one, two := int64(1), int64(2)
	if err := send(rpcFrame{ID: &one, Method: "initialize", Params: map[string]any{
		"clientInfo": map[string]any{"name": "legato", "title": "Legato", "version": "1"},
	}}); err != nil {
		return nil, err
	}
	reply, err := await(one)
	if err != nil {
		return nil, err
	}
	if reply.Error != nil {
		return nil, errors.New(reply.Error.Message)
	}
	if err := send(rpcFrame{Method: "initialized"}); err != nil {
		return nil, err
	}
	if err := send(rpcFrame{ID: &two, Method: "model/list", Params: map[string]any{}}); err != nil {
		return nil, err
	}
	reply, err = await(two)
	if err != nil {
		return nil, err
	}
	if reply.Error != nil {
		return nil, errors.New(reply.Error.Message)
	}
	var listed struct {
		Data []struct {
			ID          string `json:"id"`
			DisplayName string `json:"displayName"`
			IsDefault   bool   `json:"isDefault"`
			Hidden      bool   `json:"hidden"`
		} `json:"data"`
	}
	if err := json.Unmarshal(reply.Result, &listed); err != nil {
		return nil, err
	}
	models := make([]LaunchModelOption, 0, len(listed.Data))
	for _, item := range listed.Data {
		if item.Hidden || strings.TrimSpace(item.ID) == "" {
			continue
		}
		models = append(models, LaunchModelOption{
			ID:        item.ID,
			Label:     item.DisplayName,
			Provider:  "openai",
			IsDefault: item.IsDefault,
			Source:    "app_server",
		})
	}
	return models, nil
}

// ModelCapabilities describes launch-time model selection for Codex.
func (a *CodexAdapter) ModelCapabilities(ctx context.Context, workingDir string) ModelCapabilities {
	cfg := a.readCodexConfig(workingDir, nil)
	listed, listErr := a.listCodexModels(ctx, workingDir, nil, cfg)
	enumerated := listErr == nil && len(listed) > 0

	options := append([]LaunchModelOption(nil), listed...)
	if cfg.defaultModel != "" {
		options = append(options, LaunchModelOption{
			ID:        cfg.defaultModel,
			Provider:  cfg.activeProvider,
			IsDefault: true,
			Source:    "config",
		})
	}
	for _, id := range configuredModelList(a.models, a.modelsSource) {
		options = append(options, LaunchModelOption{
			ID:       id,
			Provider: cfg.activeProvider,
			Source:   "adapter_config",
		})
	}
	options = dedupeModelOptions(options, cfg.defaultModel)
	defaultModel := cfg.defaultModel
	if defaultModel == "" {
		for _, opt := range options {
			if opt.IsDefault {
				defaultModel = opt.ID
				break
			}
		}
	}

	var notes []string
	if len(cfg.untrustedProviders) > 0 {
		notes = append(notes, fmt.Sprintf("Project provider(s) %s in .codex/config.toml are unavailable until this workspace is trusted in ~/.codex/config.toml.", strings.Join(cfg.untrustedProviders, ", ")))
	}
	if listErr != nil {
		notes = append(notes, fmt.Sprintf("Live Codex model listing unavailable (%v); enter a model ID or <provider>/<model>.", listErr))
	}

	return ModelCapabilities{
		Adapter:             a.Name(),
		SupportsSelection:   true,
		SupportsEnumeration: enumerated,
		AllowsCustom:        true,
		ProviderQualified:   false,
		DefaultModel:        defaultModel,
		Models:              options,
		Providers:           sortedMapKeys(cfg.availableProviders),
		UntrustedProviders:  cfg.untrustedProviders,
		Note:                strings.Join(notes, " "),
	}
}

// ModelCapabilitiesFromCache builds Codex capabilities using cached enumerated
// models without spawning `codex app-server`, while still reading local
// config.toml so workspace trust warnings and configured providers stay live.
func (a *CodexAdapter) ModelCapabilitiesFromCache(workingDir string, cached []LaunchModelOption, cachedDefault string) ModelCapabilities {
	cfg := a.readCodexConfig(workingDir, nil)
	options := append([]LaunchModelOption(nil), cached...)
	if cfg.defaultModel != "" {
		options = append(options, LaunchModelOption{
			ID:        cfg.defaultModel,
			Provider:  cfg.activeProvider,
			IsDefault: true,
			Source:    "config",
		})
	}
	for _, id := range configuredModelList(a.models, a.modelsSource) {
		options = append(options, LaunchModelOption{
			ID:       id,
			Provider: cfg.activeProvider,
			Source:   "adapter_config",
		})
	}
	defaultModel := cfg.defaultModel
	if defaultModel == "" {
		defaultModel = cachedDefault
	}
	options = dedupeModelOptions(options, defaultModel)
	note := ""
	if len(cfg.untrustedProviders) > 0 {
		note = fmt.Sprintf("Project provider(s) %s in .codex/config.toml are unavailable until this workspace is trusted in ~/.codex/config.toml.", strings.Join(cfg.untrustedProviders, ", "))
	}
	return ModelCapabilities{
		Adapter:             a.Name(),
		SupportsSelection:   true,
		SupportsEnumeration: len(options) > 0,
		AllowsCustom:        true,
		ProviderQualified:   false,
		DefaultModel:        defaultModel,
		Models:              options,
		Providers:           sortedMapKeys(cfg.availableProviders),
		UntrustedProviders:  cfg.untrustedProviders,
		Note:                note,
	}
}

// ResolveLaunchModel validates and normalizes a Codex launch model, catching
// untrusted project providers before launch.
func (a *CodexAdapter) ResolveLaunchModel(ctx context.Context, req LaunchModelRequest) (LaunchModelResolution, error) {
	model, err := validateRawModel(req.Model)
	if err != nil {
		return LaunchModelResolution{}, err
	}
	cfg := a.readCodexConfig(req.WorkingDir, req.Env)
	configured := configuredModelList(a.models, a.modelsSource)
	listed, listErr := a.listCodexModels(ctx, req.WorkingDir, req.Env, cfg)

	untrustedErr := func(provider string) error {
		return fmt.Errorf("%w: Codex provider %q is defined in %s/.codex/config.toml, which Codex ignores until this workspace is trusted in ~/.codex/config.toml; trust the workspace first or choose a globally available model", ErrInvalidModel, provider, req.WorkingDir)
	}

	if prefix, rest, hasSlash := strings.Cut(model, "/"); hasSlash {
		rest = strings.TrimSpace(rest)
		if strings.TrimSpace(prefix) == "" || rest == "" {
			return LaunchModelResolution{}, fmt.Errorf("%w: malformed provider-qualified Codex model %q", ErrInvalidModel, model)
		}
		if slices.Contains(cfg.untrustedProviders, prefix) {
			return LaunchModelResolution{}, untrustedErr(prefix)
		}
		if prefix == "openai" {
			if cfg.activeProvider == "openai" && listErr == nil && len(listed) > 0 && !containsModelID(listed, rest) && !slices.Contains(configured, rest) && !slices.Contains(configured, model) && rest != cfg.defaultModel {
				return LaunchModelResolution{}, fmt.Errorf("%w: Codex model %q is not available (available models: %s)", ErrInvalidModel, rest, joinOptionIDs(listed, 8))
			}
			providerOverride := ""
			if cfg.activeProvider != "openai" {
				providerOverride = "openai"
			}
			return LaunchModelResolution{CanonicalModel: rest, Provider: providerOverride}, nil
		}
		if cfg.availableProviders[prefix] {
			return LaunchModelResolution{CanonicalModel: rest, Provider: prefix}, nil
		}
		if cfg.activeProvider == "openai" {
			return LaunchModelResolution{}, fmt.Errorf("%w: Codex provider %q is not configured (available providers: %s)", ErrInvalidModel, prefix, strings.Join(sortedMapKeys(cfg.availableProviders), ", "))
		}
		// Custom active provider (e.g. a gateway) may accept slashed model IDs directly.
		return LaunchModelResolution{CanonicalModel: model}, nil
	}

	if cfg.untrustedProjModel != "" && model == cfg.untrustedProjModel && !containsModelID(listed, model) && !slices.Contains(configured, model) && model != cfg.defaultModel {
		return LaunchModelResolution{}, untrustedErr(cfg.untrustedProjProv)
	}
	if listErr == nil && len(listed) > 0 && !containsModelID(listed, model) && !slices.Contains(configured, model) && model != cfg.defaultModel {
		return LaunchModelResolution{}, fmt.Errorf("%w: Codex model %q is not available (available models: %s)", ErrInvalidModel, model, joinOptionIDs(listed, 8))
	}
	return LaunchModelResolution{CanonicalModel: model}, nil
}
