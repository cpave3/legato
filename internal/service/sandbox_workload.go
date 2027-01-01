package service

import (
	_ "embed"
	"fmt"
	"os"
	"path/filepath"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/sandbox"
)

// Only the clone record or an exact operator-pinned working directory can
// grant a workload. A checkout's origin and task metadata are mutable.
func (s *SandboxSettings) workload(l sandboxLaunch, dir, jobRepo string) *config.SandboxWorkload {
	if l.readOnly || l.blind != nil || l.evalTrial {
		return nil
	}
	repo, _ := config.NormalizeRepository(jobRepo)
	for i := range s.Workloads {
		w := &s.Workloads[i]
		if (jobRepo != "" && repo == w.Repo) || (jobRepo == "" && w.Checkout != "" && w.Checkout == dir) {
			return w
		}
	}
	return nil
}

//go:embed workload/gate.py
var gateScript string

func addGate(p *sandbox.Plan, in SandboxPlanInput, name string) error {
	dir := filepath.Join(in.RuntimeDir, "workloads", name)
	real, err := filepath.EvalSymlinks(dir)
	if err != nil || real != dir {
		return fmt.Errorf("missing or linked workload gate %s", dir)
	}
	info, err := os.Lstat(filepath.Join(dir, "status.sock"))
	if err != nil || info.Mode()&os.ModeSocket == 0 {
		return fmt.Errorf("missing workload gate socket in %s", dir)
	}
	p.Mounts = append(p.Mounts, sandbox.Mount{Kind: sandbox.ReadOnly, Path: dir, Dest: workloadRoot + "/gate"})
	p.Setenv["LEGATO_GATE"] = workloadRoot + "/gate.py"
	return workloadScript(p, in, "gate.py", p.Setenv["LEGATO_GATE"], gateScript)
}
