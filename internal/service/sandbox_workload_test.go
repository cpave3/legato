package service

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/cpave3/legato/config"
)

func TestWorkloadUsesCloneRecordOrPinnedCheckoutOnly(t *testing.T) {
	trusted, other := t.TempDir(), t.TempDir()
	for _, dir := range []string{trusted, other} {
		if err := os.Mkdir(filepath.Join(dir, ".git"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, ".git/config"), []byte("[remote \"origin\"]\nurl = https://github.com/acme/test.git\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	settings := SandboxSettings{}
	if settings.workload(sandboxLaunch{}, trusted, "") != nil {
		t.Fatal("on by default")
	}
	settings.Workloads = []config.SandboxWorkload{{Repo: "github.com/acme/test", Checkout: trusted, Gate: "test"}}
	for _, tc := range []struct {
		path, job string
		launch    sandboxLaunch
		want      bool
	}{
		{trusted, "", sandboxLaunch{agentKind: "codex"}, true},
		{other, "", sandboxLaunch{}, false},
		{trusted + "/sub", "", sandboxLaunch{}, false},
		{other, "acme/test", sandboxLaunch{}, true},
		{trusted, "unrelated/test", sandboxLaunch{}, false},
		{trusted, "", sandboxLaunch{readOnly: true}, false},
		{trusted, "", sandboxLaunch{evalTrial: true}, false},
	} {
		if got := settings.workload(tc.launch, tc.path, tc.job); (got != nil) != tc.want {
			t.Errorf("%+v: got %v", tc, got)
		}
	}
}
