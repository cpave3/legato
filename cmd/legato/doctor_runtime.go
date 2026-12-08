package main

import (
	"context"
	"sync"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

var (
	doctorOnce sync.Once
	doctorInst *service.Doctor
)

// processDoctor is this process's doctor: one, so a spawn reads the tool
// checks the start-up run and earlier spawns left. It checks the claude
// agents launch (cfg's, the first time it is asked).
func processDoctor(cfg *config.Config) *service.Doctor {
	doctorOnce.Do(func() { doctorInst = newDoctor(cfg) })
	return doctorInst
}

// newDoctor is a doctor for cfg's machine.
func newDoctor(cfg *config.Config) *service.Doctor {
	return service.NewDoctor(service.DoctorOptions{ToolCommand: claudeDoctorCommand(cfg)})
}

// agentsOffReason says why this process has no agent service, with the fix:
// the doctor's tmux check, or what else stopped tmux being used.
func agentsOffReason(ctx context.Context, cfg *config.Config) string {
	check, _ := processDoctor(cfg).CheckTool(ctx, "tmux")
	switch check.Result {
	case service.DoctorMissing:
		return "tmux not found: agents are off. " + check.Fix
	case service.DoctorOK:
		return "tmux could not be used: agents are off. Run legato doctor."
	}
	return "tmux cannot run: agents are off. " + check.Detail + ". " + check.Fix
}

// startDoctorReports gives a web server the doctor's reports, read with
// the effective configuration at each report, and runs the checks once at
// start.
func startDoctorReports(cfg *config.Config, db *store.Store) *service.DoctorReports {
	reports := service.NewDoctorReports(processDoctor(cfg), doctorReportsConfig(cfg, db))
	go reports.Recheck(context.Background())
	return reports
}

// doctorReportsConfig is what the settings require of the machine, read
// at each call from the live settings (the file, then the database), so
// the Settings doctor agrees with legato doctor after a change. cfg stands
// when the settings cannot be read.
func doctorReportsConfig(cfg *config.Config, db *store.Store) func() service.DoctorConfig {
	settings := settingsFor(db)
	return func() service.DoctorConfig {
		effective, err := settings.Effective(context.Background())
		// codeeval-ignore lost-errors/error-to-success: the start-up configuration is the doctor's fallback; Settings reports a settings read that fails on its own.
		if err != nil || effective == nil {
			effective = cfg
		}
		return doctorConfigFor(effective)
	}
}
