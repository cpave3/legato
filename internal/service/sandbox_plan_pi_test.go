package service

import (
	"slices"
	"testing"

	"github.com/cpave3/legato/internal/engine/sandbox"
)

func TestAPiSandboxSeesPiStateAndPiModOnly(t *testing.T) {
	for _, kind := range []string{"pi", "quaver"} {
		t.Run(kind, func(t *testing.T) { checkPiSandbox(t, kind) })
	}
}
func checkPiSandbox(t *testing.T, kind string) {
	in := baseInput()
	in.AgentKind = kind
	fs := hostFS()
	fs["/var/home/me/.pi"] = "dir"
	fs[in.DataDir+"/pi-mod"] = "dir"
	in.FS = fs
	plan, err := BuildSandboxPlan(in)
	if err != nil {
		t.Fatal(err)
	}
	mounts := mounted(plan)
	if m, ok := mounts["/var/home/me/.pi"]; !ok || m.Kind != sandbox.ReadWrite {
		t.Errorf("~/.pi: %+v, want read-write", m)
	}
	if m, ok := mounts[in.DataDir+"/pi-mod"]; !ok || m.Kind != sandbox.ReadOnly {
		t.Errorf("pi-mod: %+v, want read-only", m)
	}

	// Another agent tool does not see ~/.pi.
	in.AgentKind = "codex"
	other, err := BuildSandboxPlan(in)
	if err != nil {
		t.Fatal(err)
	}
	if m, ok := mounted(other)["/var/home/me/.pi"]; ok && m.Kind != sandbox.Hide && m.Kind != sandbox.HideDir {
		t.Errorf("codex sees .pi: %+v", m)
	}

	// PI_CODING_AGENT_DIR moves Pi's state directory.
	got := toolStateDirs(kind, map[string]string{"PI_CODING_AGENT_DIR": "/tmp/custom-pi"}, "/var/home/me")
	if !slices.Equal(got, []string{"/tmp/custom-pi"}) {
		t.Fatalf("toolStateDirs(pi) = %v, want [/tmp/custom-pi]", got)
	}
}
