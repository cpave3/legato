package main

import (
	"path/filepath"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// evalEngramCopiesFor are the trials' engram copies of this data folder,
// <data_dir>/eval-engrams (LEG-922), copied from the operator's engram
// store.
func evalEngramCopiesFor(cfg *config.Config, db *store.Store) *service.EvalEngramCopies {
	return service.NewEvalEngramCopies(service.EvalEngramCopyOptions{
		Root:    filepath.Join(config.ResolveDataDir(cfg), service.EvalEngramCopiesFolder),
		Store:   db,
		Engrams: engramsFor(db),
	})
}

// giveAgentsEvalEngrams lets a trial's agent boot its engram in its trial's
// copy; without it such an agent is refused.
func giveAgentsEvalEngrams(agents service.AgentService, cfg *config.Config, db *store.Store) {
	if agents == nil {
		return
	}
	if setter, ok := agents.(interface {
		SetEvalEngrams(service.EvalEngramHomes)
	}); ok {
		setter.SetEvalEngrams(evalEngramCopiesFor(cfg, db))
	}
}
