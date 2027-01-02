package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/leaf/launchmodel"
)

const defaultModelCacheTTL = 5 * time.Minute
const modelRevalidateTimeout = 10 * time.Second

// AdapterModelCapabilities and its option/request/resolution types describe
// launch-time model selection for each supported agent adapter.
type (
	AdapterModelCapabilities = launchmodel.Capabilities
	LaunchModelOption        = launchmodel.Option
	LaunchModelRequest       = launchmodel.Request
	LaunchModelResolution    = launchmodel.Resolution
)

// ErrInvalidModel is returned when a launch model is malformed, unsupported by
// the selected adapter, unavailable for its provider, or blocked by workspace trust.
var ErrInvalidModel = launchmodel.ErrInvalid

// ErrModelConflict is returned when an explicit launch model conflicts with a
// tier, launch_args --model, or a resumed/running session.
var ErrModelConflict = errors.New("model conflict")

// ModelCapabilityAdapter is an optional capability implemented by AI tool
// adapters to advertise launch-time model choices and validate/normalize a
// chosen model before the tool is started.
type ModelCapabilityAdapter interface {
	ModelCapabilities(ctx context.Context, workingDir string) AdapterModelCapabilities
	ResolveLaunchModel(ctx context.Context, req LaunchModelRequest) (LaunchModelResolution, error)
}

// AdapterModelCapabilitiesReader is implemented by AgentService to advertise
// launch-time model capabilities across registered adapters and shell.
type AdapterModelCapabilitiesReader interface {
	AdapterModelCapabilities(ctx context.Context, workingDir string) map[string]AdapterModelCapabilities
}

// AdapterModelCapabilitiesRefresher supports forcing a synchronous live
// revalidation of Legato's stale-while-revalidate model cache (?refresh=1).
type AdapterModelCapabilitiesRefresher interface {
	RefreshAdapterModelCapabilities(ctx context.Context, workingDir string) map[string]AdapterModelCapabilities
}

// ObservedModelRecorder feeds live model lists observed from running native
// sessions into Legato's persistent stale-while-revalidate launch model cache.
type ObservedModelRecorder interface {
	RecordObservedAdapterModels(ctx context.Context, adapterKind string, refs []ObservedModelRef)
}

// ObservedModelRef is one model entry reported by a running agent's /models endpoint.
type ObservedModelRef struct {
	Ref       string
	IsDefault bool
}

// LaunchModelValidator is implemented by AgentService to run preflight launch
// model validation before asynchronous clone spawns.
type LaunchModelValidator interface {
	ValidateLaunchModel(ctx context.Context, taskID string, opt AgentSpawnOptions) error
}

func (a *agentService) nowForModelCache() time.Time {
	if a.modelCacheNow != nil {
		return a.modelCacheNow().UTC()
	}
	return time.Now().UTC()
}

func (a *agentService) freshModelCacheTTL() time.Duration {
	if a.modelCacheTTL > 0 {
		return a.modelCacheTTL
	}
	return defaultModelCacheTTL
}

// AdapterModelCapabilities returns launch-time model capabilities keyed by
// adapter name for every registered adapter plus "shell", backed by Legato's
// persistent stale-while-revalidate model cache.
func (a *agentService) AdapterModelCapabilities(ctx context.Context, workingDir string) map[string]AdapterModelCapabilities {
	return a.adapterModelCapabilities(ctx, workingDir, false)
}

// RefreshAdapterModelCapabilities bypasses fresh/stale cache hits and probes
// adapters synchronously to update the persistent model cache.
func (a *agentService) RefreshAdapterModelCapabilities(ctx context.Context, workingDir string) map[string]AdapterModelCapabilities {
	return a.adapterModelCapabilities(ctx, workingDir, true)
}

func (a *agentService) adapterModelCapabilities(ctx context.Context, workingDir string, forceRefresh bool) map[string]AdapterModelCapabilities {
	names := a.RegisteredAdapters()
	if def := a.baseDefaultAdapter(); def != "" && !slices.Contains(names, def) {
		names = append(names, def)
	}
	out := make(map[string]AdapterModelCapabilities, len(names)+1)
	out["shell"] = launchmodel.ShellCapabilities()

	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, name := range names {
		adapter := a.resolveAdapter(name)
		if adapter == nil {
			continue
		}
		wg.Add(1)
		go func(kind string, ad AIToolAdapter) {
			defer wg.Done()
			caps := a.capabilitiesForAdapter(ctx, kind, ad, workingDir, forceRefresh)
			mu.Lock()
			out[kind] = caps
			mu.Unlock()
		}(name, adapter)
	}
	wg.Wait()
	return out
}

func modelCacheScope(kind, workingDir string) string {
	switch kind {
	case "codex", "chimera":
		return strings.TrimSpace(workingDir)
	default:
		return ""
	}
}

func adapterUsesLiveProbe(kind string) bool {
	return kind == "codex" || kind == "antigravity"
}

func (a *agentService) capabilitiesForAdapter(ctx context.Context, kind string, ad AIToolAdapter, workingDir string, forceRefresh bool) AdapterModelCapabilities {
	capAdapter, ok := ad.(ModelCapabilityAdapter)
	if !ok {
		return AdapterModelCapabilities{
			Adapter:           kind,
			SupportsSelection: false,
			Models:            []LaunchModelOption{},
			Note:              kind + " does not advertise launch model selection.",
		}
	}

	scope := modelCacheScope(kind, workingDir)
	cached := a.readModelCache(ctx, kind, scope)
	now := a.nowForModelCache()
	ttl := a.freshModelCacheTTL()

	// Stale-while-revalidate for adapters with live CLI/app-server probes:
	// serve cached models immediately and revalidate stale entries in the background.
	if adapterUsesLiveProbe(kind) && !forceRefresh && cached != nil && len(cached.Models) > 0 {
		stale := cached.UpdatedAt.IsZero() || now.Sub(cached.UpdatedAt) >= ttl
		refreshing := false
		if stale {
			refreshing = a.triggerModelRevalidate(kind, capAdapter, workingDir, scope)
		}
		var caps AdapterModelCapabilities
		if overlay, ok := ad.(interface {
			ModelCapabilitiesFromCache(workingDir string, cached []LaunchModelOption, cachedDefault string) AdapterModelCapabilities
		}); ok {
			caps = overlay.ModelCapabilitiesFromCache(workingDir, cached.Models, cached.DefaultModel)
		} else {
			caps = AdapterModelCapabilities{
				Adapter:             kind,
				SupportsSelection:   true,
				SupportsEnumeration: true,
				AllowsCustom:        kind != "antigravity",
				DefaultModel:        cached.DefaultModel,
				Models:              append([]LaunchModelOption(nil), cached.Models...),
			}
			if kind == "antigravity" {
				caps.Providers = []string{"google"}
			}
		}
		caps.Stale = stale
		caps.CachedAt = formatCacheTime(cached.UpdatedAt)
		caps.Refreshing = refreshing
		caps.Models = a.enrichWithObservedModels(ctx, kind, caps.Models, caps.DefaultModel, caps.Providers)
		return caps
	}

	// Cold cache, forced refresh, or fast config-backed adapter (claude-code, chimera):
	// query the adapter directly and merge cached + observed models.
	caps := capAdapter.ModelCapabilities(ctx, workingDir)
	if caps.Models == nil {
		caps.Models = []LaunchModelOption{}
	}

	if adapterUsesLiveProbe(kind) {
		if len(caps.Models) > 0 && caps.SupportsEnumeration {
			a.writeModelCache(ctx, kind, scope, caps.DefaultModel, caps.Models)
			caps.CachedAt = formatCacheTime(now)
		} else if cached != nil && len(cached.Models) > 0 {
			// Live refresh failed or returned empty: keep stale cache so the picker stays populated.
			caps.Models = mergeLaunchModels(caps.Models, cached.Models, firstNonEmpty(caps.DefaultModel, cached.DefaultModel))
			if caps.DefaultModel == "" {
				caps.DefaultModel = cached.DefaultModel
			}
			caps.Stale = true
			caps.CachedAt = formatCacheTime(cached.UpdatedAt)
		}
	} else {
		// Config-backed adapters (claude-code, chimera): merge previously observed
		// live-session models from the persistent cache (filtered by configured
		// providers for Chimera so removed providers don't linger).
		if cached != nil && len(cached.Models) > 0 {
			filtered := filterModelsByProviders(kind, cached.Models, caps.Providers)
			caps.Models = mergeLaunchModels(caps.Models, filtered, firstNonEmpty(caps.DefaultModel, cached.DefaultModel))
			caps.CachedAt = formatCacheTime(cached.UpdatedAt)
		}
	}

	caps.Models = a.enrichWithObservedModels(ctx, kind, caps.Models, caps.DefaultModel, caps.Providers)
	if caps.Models == nil {
		caps.Models = []LaunchModelOption{}
	}
	return caps
}

func (a *agentService) readModelCache(ctx context.Context, kind, scope string) *store.AdapterModelCacheRow {
	if a.store == nil {
		return nil
	}
	row, err := a.store.GetAdapterModelCache(ctx, kind, scope)
	if err == nil {
		return row
	}
	if scope != "" {
		if global, err := a.store.GetAdapterModelCache(ctx, kind, ""); err == nil {
			return global
		}
	}
	return nil
}

func (a *agentService) writeModelCache(ctx context.Context, kind, scope, defaultModel string, models []LaunchModelOption) {
	if a.store == nil || len(models) == 0 {
		return
	}
	row := store.AdapterModelCacheRow{
		Adapter:      kind,
		Scope:        scope,
		DefaultModel: defaultModel,
		Models:       models,
		UpdatedAt:    a.nowForModelCache(),
	}
	_ = a.store.PutAdapterModelCache(ctx, row)
	if scope != "" {
		// Also warm the global fallback entry when no global entry exists yet.
		if _, err := a.store.GetAdapterModelCache(ctx, kind, ""); errors.Is(err, store.ErrNotFound) {
			row.Scope = ""
			_ = a.store.PutAdapterModelCache(ctx, row)
		}
	}
}

func (a *agentService) triggerModelRevalidate(kind string, capAdapter ModelCapabilityAdapter, workingDir, scope string) bool {
	if a.store == nil {
		return false
	}
	key := kind + "|" + scope
	a.modelCacheMu.Lock()
	if a.modelCacheRefreshing == nil {
		a.modelCacheRefreshing = map[string]bool{}
	}
	if a.modelCacheRefreshing[key] {
		a.modelCacheMu.Unlock()
		return true
	}
	a.modelCacheRefreshing[key] = true
	a.modelCacheMu.Unlock()

	go func() {
		defer func() {
			a.modelCacheMu.Lock()
			delete(a.modelCacheRefreshing, key)
			a.modelCacheMu.Unlock()
		}()
		bgCtx, cancel := context.WithTimeout(context.Background(), modelRevalidateTimeout)
		defer cancel()
		fresh := capAdapter.ModelCapabilities(bgCtx, workingDir)
		if len(fresh.Models) > 0 && fresh.SupportsEnumeration {
			a.writeModelCache(bgCtx, kind, scope, fresh.DefaultModel, fresh.Models)
		}
	}()
	return true
}

// RecordObservedAdapterModels merges live model choices observed from a running
// native session (Chimera, Claude Code bridge, Codex bridge, ACP bridge) into
// Legato's persistent launch model cache.
func (a *agentService) RecordObservedAdapterModels(ctx context.Context, adapterKind string, refs []ObservedModelRef) {
	if a.store == nil || adapterKind == "" || adapterKind == "shell" || len(refs) == 0 {
		return
	}
	observed := make([]LaunchModelOption, 0, len(refs))
	defaultModel := ""
	for _, entry := range refs {
		id := normalizeObservedRef(adapterKind, entry.Ref)
		if id == "" {
			continue
		}
		provider := observedProvider(adapterKind, id)
		if entry.IsDefault && defaultModel == "" {
			defaultModel = id
		}
		observed = append(observed, LaunchModelOption{
			ID:        id,
			Provider:  provider,
			IsDefault: entry.IsDefault,
			Source:    "observed",
		})
	}
	if len(observed) == 0 {
		return
	}
	existing := a.readModelCache(ctx, adapterKind, "")
	var merged []LaunchModelOption
	if existing != nil {
		merged = mergeLaunchModels(observed, existing.Models, firstNonEmpty(defaultModel, existing.DefaultModel))
		if defaultModel == "" {
			defaultModel = existing.DefaultModel
		}
	} else {
		merged = mergeLaunchModels(observed, nil, defaultModel)
	}
	a.writeModelCache(ctx, adapterKind, "", defaultModel, merged)
}

func (a *agentService) enrichWithObservedModels(ctx context.Context, kind string, current []LaunchModelOption, defaultModel string, allowedProviders []string) []LaunchModelOption {
	if a.store == nil {
		return current
	}
	observedIDs, err := a.store.ListObservedModelsByTool(ctx, kind, 25)
	if err != nil || len(observedIDs) == 0 {
		return current
	}
	extra := make([]LaunchModelOption, 0, len(observedIDs))
	for _, raw := range observedIDs {
		id := normalizeObservedRef(kind, raw)
		if id == "" {
			continue
		}
		extra = append(extra, LaunchModelOption{
			ID:       id,
			Provider: observedProvider(kind, id),
			Source:   "observed",
		})
	}
	extra = filterModelsByProviders(kind, extra, allowedProviders)
	return mergeLaunchModels(current, extra, defaultModel)
}

func normalizeObservedRef(adapterKind, raw string) string {
	id := strings.TrimSpace(raw)
	if id == "" {
		return ""
	}
	switch adapterKind {
	case "claude-code":
		id = strings.TrimPrefix(id, "anthropic/")
	case "codex":
		id = strings.TrimPrefix(id, "openai/")
	case "antigravity":
		id = strings.TrimPrefix(id, "google/")
	case "chimera":
		if !strings.Contains(id, "/") {
			return ""
		}
	}
	return strings.TrimSpace(id)
}

func observedProvider(adapterKind, id string) string {
	switch adapterKind {
	case "claude-code":
		return "anthropic"
	case "antigravity":
		return "google"
	case "chimera":
		prov, _, _ := strings.Cut(id, "/")
		return prov
	case "codex":
		if prov, _, ok := strings.Cut(id, "/"); ok {
			return prov
		}
		return "openai"
	default:
		return ""
	}
}

func filterModelsByProviders(kind string, models []LaunchModelOption, allowedProviders []string) []LaunchModelOption {
	if kind != "chimera" || len(allowedProviders) == 0 {
		return models
	}
	out := make([]LaunchModelOption, 0, len(models))
	for _, m := range models {
		prov, _, ok := strings.Cut(m.ID, "/")
		if ok && slices.Contains(allowedProviders, prov) {
			out = append(out, m)
		}
	}
	return out
}

func mergeLaunchModels(primary, secondary []LaunchModelOption, defaultModel string) []LaunchModelOption {
	out := make([]LaunchModelOption, 0, len(primary)+len(secondary))
	seen := map[string]int{}
	add := func(list []LaunchModelOption) {
		for _, opt := range list {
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
	}
	add(primary)
	add(secondary)
	return out
}

func formatCacheTime(at time.Time) string {
	if at.IsZero() {
		return ""
	}
	return at.UTC().Format(time.RFC3339)
}

// ValidateLaunchModel runs planSpawn's agent and model validation without
// creating executions, clones, or tmux sessions — used by HTTP handlers ahead
// of background clone launches and by SpawnEphemeralAgent ahead of creating an
// ephemeral task row.
func (a *agentService) ValidateLaunchModel(ctx context.Context, taskID string, opt AgentSpawnOptions) error {
	rawModel := strings.TrimSpace(opt.Model)
	if rawModel == "" {
		return nil
	}
	s := &agentSpawn{a: a, taskID: taskID, opt: opt, rawModel: rawModel}
	s.reeve = taskID != "" && IsReeveTask(ctx, a.store, taskID)
	if s.opt.SessionPolicy == "resume" && !s.reeve && s.opt.Start != StartReview {
		return fmt.Errorf("%w: cannot set a launch model when resuming a saved session; start a new session or switch models inside the session", ErrModelConflict)
	}
	if err := s.chooseAgent(ctx); err != nil {
		return err
	}
	s.workDir = s.opt.WorkingDir
	if s.workDir == "" {
		s.workDir = a.workDir
	}
	return s.checkModel(ctx)
}

func (s *agentSpawn) checkModel(ctx context.Context) error {
	model := strings.TrimSpace(s.opt.Model)
	s.opt.Model = model
	if model == "" {
		return nil
	}
	if s.rawModel == "" {
		s.rawModel = model
	}
	if strings.TrimSpace(s.opt.Tier) != "" {
		return fmt.Errorf("%w: choose either a model or a tier, not both", ErrModelConflict)
	}
	if s.opt.SessionPolicy == "resume" && !s.reeve && s.opt.Start != StartReview {
		return fmt.Errorf("%w: cannot set a launch model when resuming a saved session; start a new session or switch models inside the session", ErrModelConflict)
	}
	if launchmodel.ArgsContainModel(s.opt.LaunchArgs) {
		return fmt.Errorf("%w: launch_args already sets --model", ErrModelConflict)
	}
	if s.adapter == nil {
		return fmt.Errorf("%w: %s sessions do not accept a model", ErrInvalidModel, s.agentKind)
	}
	if capAdapter, ok := s.adapter.(ModelCapabilityAdapter); ok {
		res, err := capAdapter.ResolveLaunchModel(ctx, LaunchModelRequest{
			Model:      s.rawModel,
			WorkingDir: s.workDir,
		})
		if err != nil {
			return err
		}
		s.opt.Model = res.CanonicalModel
		s.modelProvider = res.Provider
	}
	return nil
}
