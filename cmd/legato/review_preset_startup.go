package main

import (
	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/service"
)

// checkReviewPresetAtStart refuses to start Legato (the TUI or serve) when
// config.yaml's review_passes.preset names a review preset that is not
// there or cannot be used (LEG-1073). cfg is the effective configuration,
// the database's saved presets included, so it runs after openStore.
//
// A default the database holds never stops Legato starting (ApplySettings'
// rule; Settings refuse to save one that does not resolve, but an older
// Legato may have): it is logged with logf instead, and Legato starts.
// Then the catalog's Resolve of the default ("") keeps refusing until the
// operator fixes it in Settings. Loops are unaffected for now, since each
// still freezes legato-v1; LEG-1074, which makes a loop open with the
// default, must decide what such a loop uses (legato-v1, or refusing the
// loop with the reason).
func checkReviewPresetAtStart(cfg *config.Config, logf func(string, ...any)) error {
	err := service.CheckDefaultReviewPreset(cfg, service.BuiltinReviewModules())
	if err == nil || cfg.Pinned("review_passes.preset") {
		return err
	}
	logf("config: %v (saved in Settings; Legato starts, fix it in Settings › Review passes)", err)
	return nil
}
