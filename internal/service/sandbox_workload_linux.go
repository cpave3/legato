package service

import (
	"path/filepath"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/sandbox"
)

func addWorkload(p *sandbox.Plan, in SandboxPlanInput, w config.SandboxWorkload) error {
	return workloadMounts(p, in, w, filepath.Join(p.Home, ".local/share/flatpak"), "/var/lib/flatpak")
}

func workloadMounts(p *sandbox.Plan, in SandboxPlanInput, w config.SandboxWorkload, user, system string) error {
	p.Unsetenv = append(p.Unsetenv, "DISPLAY", "WAYLAND_DISPLAY", "XAUTHORITY", "DBUS_SESSION_BUS_ADDRESS", "PULSE_SERVER", "PIPEWIRE_REMOTE")
	if w.Gate != "" {
		if err := addGate(p, in, w.Gate); err != nil {
			return err
		}
	}
	if w.AMDPCI != "" {
		if err := addAMD(p, "/sys", w.AMDPCI, verifyRenderNode); err != nil {
			return err
		}
	}
	if w.AMDPCI != "" || len(w.Flatpaks) > 0 {
		p.Setenv["XDG_RUNTIME_DIR"] = workloadRoot + "/run"
		p.Mounts = append(p.Mounts, sandbox.Mount{Kind: sandbox.PrivateTmpfs, Path: p.Setenv["XDG_RUNTIME_DIR"]})
	}
	if len(w.Flatpaks) > 0 {
		return addFlatpaks(p, in, w, user, system)
	}
	return nil
}
