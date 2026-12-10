package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/codeevalrelease"
	"github.com/cpave3/legato/internal/service"
)

// cliCodeEvalReleases publishes versions, the last the latest.
type cliCodeEvalReleases struct{ versions []string }

func (r *cliCodeEvalReleases) Latest(context.Context) (codeevalrelease.Release, error) {
	v := r.versions[len(r.versions)-1]
	return codeevalrelease.Release{Tag: "v" + v, Version: v}, nil
}

func (r *cliCodeEvalReleases) Release(_ context.Context, version string) (codeevalrelease.Release, error) {
	v, err := codeevalrelease.VersionOf(version)
	return codeevalrelease.Release{Tag: "v" + v, Version: v}, err
}

func (r *cliCodeEvalReleases) Fetch(_ context.Context, rel codeevalrelease.Release, _, _, dir string) (codeevalrelease.Fetched, error) {
	work, err := os.MkdirTemp(dir, ".fetch-")
	if err != nil {
		return codeevalrelease.Fetched{}, err
	}
	out := filepath.Join(work, "release")
	_ = os.MkdirAll(filepath.Join(out, "legato-hook"), 0o755)
	_ = os.WriteFile(filepath.Join(out, "legato-hook", "HOOK.yaml"), []byte(rel.Version), 0o644)
	return codeevalrelease.Fetched{Dir: out}, os.WriteFile(filepath.Join(out, "codeeval"), []byte("#!/bin/sh\n"), 0o755)
}

func withCLICodeEval(t *testing.T) (codeevalrelease.Folder, string) {
	t.Helper()
	home := t.TempDir()
	folder := codeevalrelease.Folder{Root: filepath.Join(home, "codeeval")}
	hooks := filepath.Join(home, "managed-hooks")
	svc := service.NewCodeEvalService(service.CodeEvalOptions{
		Folder: folder, Releases: &cliCodeEvalReleases{versions: []string{"0.10.0", "0.11.0"}},
		HooksDir: hooks, PluginsDir: filepath.Join(home, "plugins"), SkillsDir: filepath.Join(home, "skills"),
		GOOS: "linux", GOARCH: "amd64",
		Smoke: func(context.Context, string, string) error { return nil },
	})
	old := cliCodeEval
	cliCodeEval = func() (*service.CodeEvalService, func(), error) { return svc, func() {}, nil }
	t.Cleanup(func() { cliCodeEval = old })
	return folder, hooks
}

func TestLegatoCodeEvalInstallsUpdatesAndRollsBack(t *testing.T) {
	folder, hooks := withCLICodeEval(t)

	out, code := runCapturingStdout(t, func() int { return runCodeEvalCmd("install", []string{"--version", "0.10.0"}) })
	if code != 0 || !strings.Contains(out, "CodeEval 0.10.0, kept by Legato") {
		t.Fatalf("install --version 0.10.0: %d %s", code, out)
	}
	out, code = runCapturingStdout(t, func() int { return runCodeEvalCmd("update", nil) })
	if code != 0 || !strings.Contains(out, "CodeEval 0.11.0") {
		t.Fatalf("update: %d %s", code, out)
	}
	if hook, _ := os.ReadFile(filepath.Join(hooks, "codeeval", "HOOK.yaml")); string(hook) != "0.11.0" {
		t.Fatalf("the hook is %q after the update", hook)
	}

	out, code = runCapturingStdout(t, func() int { return runCodeEvalCmd("status", []string{"--json"}) })
	var status struct {
		OK   bool                   `json:"ok"`
		Data service.CodeEvalStatus `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &status); err != nil || code != 0 || status.Data.Version != "0.11.0" || status.Data.Previous != "0.10.0" {
		t.Fatalf("status --json: %d %s", code, out)
	}

	if _, code := runCapturingStdout(t, func() int { return runCodeEvalCmd("rollback", nil) }); code != 0 {
		t.Fatalf("rollback: %d", code)
	}
	if c, _ := folder.Inspect(); c.Version != "0.10.0" {
		t.Fatalf("current after rollback = %+v", c)
	}
	if code := runCodeEvalCmd("unpin", nil); code == 0 {
		t.Fatal("unpin succeeded with nothing pinned")
	}
	if code := runCodeEvalCmd("pin", nil); code == 0 {
		t.Fatal("pin without a path succeeded")
	}
}

func TestLegatoCodeEvalRunsOnTheHostOnly(t *testing.T) {
	withCLICodeEval(t)
	t.Setenv("LEGATO_SANDBOXED", "1")
	if code := runCodeEvalCmd("status", nil); code != exitForbidden {
		t.Fatalf("exit %d in a sandbox", code)
	}
}

// A version that is not one is a usage error, before anything is looked up.
func TestLegatoCodeEvalInstallOfABadVersionIsAUsageError(t *testing.T) {
	withCLICodeEval(t)
	if _, code := runCapturingStdout(t, func() int { return runCodeEvalCmd("install", []string{"--version", "../x"}) }); code != exitUsage {
		t.Fatalf("install --version ../x: exit %d", code)
	}
}

func TestLegatoCodeEvalPinsAndUnpinsABuild(t *testing.T) {
	folder, hooks := withCLICodeEval(t)
	dev := filepath.Join(t.TempDir(), "dist")
	_ = os.MkdirAll(filepath.Join(dev, "legato-hook"), 0o755)
	_ = os.WriteFile(filepath.Join(dev, "legato-hook", "HOOK.yaml"), []byte("dev"), 0o644)
	_ = os.WriteFile(filepath.Join(dev, "codeeval"), []byte("#!/bin/sh\n"), 0o755)
	out, code := runCapturingStdout(t, func() int { return runCodeEvalCmd("pin", []string{dev}) })
	if code != 0 {
		t.Fatalf("pin: %d %s", code, out)
	}
	if hook, _ := os.ReadFile(filepath.Join(hooks, "codeeval", "HOOK.yaml")); string(hook) != "dev" {
		t.Fatalf("the hook is %q after the pin", hook)
	}
	if _, code := runCapturingStdout(t, func() int { return runCodeEvalCmd("unpin", nil) }); code != 0 {
		t.Fatalf("unpin: %d", code)
	}
	if c, _ := folder.Inspect(); c.Exists {
		t.Fatalf("current after unpinning with nothing to go back to = %+v", c)
	}
}
