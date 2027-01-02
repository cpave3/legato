package service

import (
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/sandbox"
)

const workloadRoot = "/run/legato-workload"

//go:embed workload/flatpak.py
var flatpakLauncher string

var deploymentID = regexp.MustCompile(`^[0-9a-f]{64}(?:-[a-zA-Z0-9._-]+)?$`)

func workloadScript(p *sandbox.Plan, in SandboxPlanInput, name, dest, body string) error {
	dir := filepath.Join(in.RuntimeDir, "sandbox", in.ExecutionID)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	file := filepath.Join(dir, name)
	if err := os.WriteFile(file, []byte(body), 0700); err != nil {
		return err
	}
	p.Mounts = append(p.Mounts, sandbox.Mount{Kind: sandbox.ReadOnly, Path: file, Dest: dest})
	return nil
}

// Construct one disposable user installation. Only bind immutable deployments,
// never the repositories, exports, overrides, or the user's app state.
func addFlatpaks(p *sandbox.Plan, in SandboxPlanInput, w config.SandboxWorkload, user, system string) error {
	var apps []string
	for _, ref := range w.Flatpaks {
		parts := strings.Split(ref, "/")
		base := user
		if parts[0] == "system" {
			base = system
		}
		branch := filepath.Join(base, strings.Join(parts[1:], "/"))
		id, err := os.Readlink(filepath.Join(branch, "active"))
		if err != nil {
			return err
		}
		src := filepath.Join(branch, id)
		real, err := filepath.EvalSymlinks(src)
		if err != nil || real != src || !deploymentID.MatchString(id) {
			return fmt.Errorf("invalid Flatpak deployment %q", src)
		}
		for _, path := range p.Forbidden {
			if within(src, path) || within(path, src) {
				return fmt.Errorf("forbidden Flatpak deployment %q", src)
			}
		}
		dest := filepath.Join(workloadRoot, "user", strings.Join(parts[1:], "/"))
		p.Mounts = append(p.Mounts,
			sandbox.Mount{Kind: sandbox.ReadOnly, Path: src, Dest: filepath.Join(dest, id)},
			sandbox.Mount{Kind: sandbox.Symlink, Path: filepath.Join(dest, "active"), Target: id})
		if parts[1] == "app" {
			apps = append(apps, parts[2]+"="+parts[0])
			p.Mounts = append(p.Mounts, sandbox.Mount{Kind: sandbox.Symlink, Path: filepath.Join(workloadRoot, "user", "app", parts[2], "current"), Target: strings.Join(parts[3:], "/")})
		}
	}
	p.Setenv["FLATPAK_USER_DIR"] = workloadRoot + "/user"
	p.Setenv["FLATPAK_SYSTEM_DIR"] = workloadRoot + "/system"
	p.Mounts = append(p.Mounts, sandbox.Mount{Kind: sandbox.ReadOnly, Path: "/usr/bin/flatpak", Dest: workloadRoot + "/flatpak"})
	launcher := strings.NewReplacer("@APPS@", strings.Join(apps, " "), "@GATE@", w.Gate).Replace(flatpakLauncher)
	return workloadScript(p, in, "flatpak", "/usr/bin/flatpak", launcher)
}
