package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/cpave3/legato/internal/engine/hooks"
)

// AdapterModelCapabilities and its option/request/resolution types describe
// launch-time model selection for each supported agent adapter.
type (
	AdapterModelCapabilities = hooks.ModelCapabilities
	LaunchModelOption        = hooks.LaunchModelOption
	LaunchModelRequest       = hooks.LaunchModelRequest
	LaunchModelResolution    = hooks.LaunchModelResolution
)

// ErrInvalidModel is returned when a launch model is malformed, unsupported by
// the selected adapter, unavailable for its provider, or blocked by workspace trust.
var ErrInvalidModel = hooks.ErrInvalidModel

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

// LaunchModelValidator is implemented by AgentService to run preflight launch
// model validation before asynchronous clone spawns.
type LaunchModelValidator interface {
	ValidateLaunchModel(ctx context.Context, taskID string, opt AgentSpawnOptions) error
}

// AdapterModelCapabilities returns launch-time model capabilities keyed by
// adapter name for every registered adapter plus "shell". Probes run
// concurrently so slow CLIs do not add latency serially.
func (a *agentService) AdapterModelCapabilities(ctx context.Context, workingDir string) map[string]AdapterModelCapabilities {
	names := a.RegisteredAdapters()
	if def := a.baseDefaultAdapter(); def != "" {
		found := false
		for _, n := range names {
			if n == def {
				found = true
				break
			}
		}
		if !found {
			names = append(names, def)
		}
	}
	out := make(map[string]AdapterModelCapabilities, len(names)+1)
	out["shell"] = hooks.ShellCapabilities()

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
			var caps AdapterModelCapabilities
			if capAdapter, ok := ad.(ModelCapabilityAdapter); ok {
				caps = capAdapter.ModelCapabilities(ctx, workingDir)
			} else {
				caps = AdapterModelCapabilities{
					Adapter:           kind,
					SupportsSelection: false,
					Models:            []LaunchModelOption{},
					Note:              kind + " does not advertise launch model selection.",
				}
			}
			if caps.Models == nil {
				caps.Models = []LaunchModelOption{}
			}
			mu.Lock()
			out[kind] = caps
			mu.Unlock()
		}(name, adapter)
	}
	wg.Wait()
	return out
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
	if hooks.LaunchArgsContainModel(s.opt.LaunchArgs) {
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
