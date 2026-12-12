package main

import (
	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/service"
)

// checkReviewPresetAtStart refuses to start Legato (the TUI or serve) when
// review_passes.preset names a review preset that is not there or cannot
// be used (LEG-1073). cfg is the effective configuration, the database's
// saved presets included, so it runs after openStore.
func checkReviewPresetAtStart(cfg *config.Config) error {
	return service.CheckDefaultReviewPreset(cfg, service.BuiltinReviewModules())
}
