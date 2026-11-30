package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// setup-go saves its cache under a key made from the Go version and the
// dependency files, and never updates a key that exists: the first job to
// finish decides what every later run restores. So only the jobs that build
// and test everything may cache (LEG-723).

// fullGoJobs are the jobs that vet, test and build all of Legato.
var fullGoJobs = []string{"ci.yml go", "release.yml release"}

// setupGoSteps finds each setup-go step of every workflow, by "file job".
func setupGoSteps(t *testing.T) map[string]ghStep {
	t.Helper()
	files, err := filepath.Glob(filepath.Join("..", "..", ".github", "workflows", "*.y*ml"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no workflows: %v", err)
	}
	steps := map[string]ghStep{}
	for _, file := range files {
		name := filepath.Base(file)
		for job, j := range readWorkflow(t, name).Jobs {
			for _, step := range j.Steps {
				if strings.HasPrefix(step.Uses, "actions/setup-go@") {
					steps[name+" "+job] = step
				}
			}
		}
	}
	return steps
}

func TestOnlyTheFullGoJobsCache(t *testing.T) {
	t.Parallel()
	steps := setupGoSteps(t)
	for job, step := range steps {
		cached := step.With["cache"] != "false"
		if full := slices.Contains(fullGoJobs, job); cached != full {
			t.Errorf("%s: setup-go caches: %v, want %v (a job that builds only a few packages needs cache: false)", job, cached, full)
		}
	}
	for _, job := range fullGoJobs {
		if _, ok := steps[job]; !ok {
			t.Errorf("no setup-go step in %s", job)
		}
	}
}

// A job that saves the cache must have filled it, and the full jobs share one
// key, so the release restores what CI on main saved, or the other way round.
func TestTheFullGoJobsShareOneFullCache(t *testing.T) {
	t.Parallel()
	steps := setupGoSteps(t)
	for _, job := range fullGoJobs {
		if got, want := steps[job].With["cache-dependency-path"], steps[fullGoJobs[0]].With["cache-dependency-path"]; got != want || !strings.Contains(got, "go.sum") {
			t.Errorf("%s: cache-dependency-path %q, want %q, with go.sum", job, got, want)
		}
		file, name, _ := strings.Cut(job, " ")
		var firstGo string
		for _, step := range readWorkflow(t, file).Jobs[name].Steps {
			if strings.HasPrefix(step.Run, "go ") {
				firstGo = strings.TrimSpace(step.Run)
				break
			}
		}
		if firstGo != "go mod download" {
			t.Errorf("%s: first go command is %q, want go mod download: the cache it saves must hold every module", job, firstGo)
		}
	}
}

// A full cache holds test results too. A gate must run its tests, not report
// an earlier run's: some depend on tmux, node or npm, which Go's cache does
// not see.
func TestTheFullGoJobsRunTheirTests(t *testing.T) {
	t.Parallel()
	for _, job := range fullGoJobs {
		file, name, _ := strings.Cut(job, " ")
		var found bool
		for _, step := range readWorkflow(t, file).Jobs[name].Steps {
			for _, line := range strings.Split(step.Run, "\n") {
				if !strings.HasPrefix(line, "go test ") {
					continue
				}
				found = true
				if !strings.Contains(line, "-count=1") {
					t.Errorf("%s: %q may report cached results; pass -count=1", job, line)
				}
			}
		}
		if !found {
			t.Errorf("%s runs no tests", job)
		}
	}
}

// Go keeps packages compiled with -trimpath apart from those without, so the
// builds that fill the cache in CI must use the release's compile flag or the
// release compiles everything again.
func TestThePlatformBuildsCompileAsTheReleaseDoes(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile(filepath.Join("..", "..", "Taskfile.yml"))
	if err != nil {
		t.Fatal(err)
	}
	_, task, ok := strings.Cut(string(data), "\n  build:release:")
	if !ok {
		t.Fatal("Taskfile.yml has no build:release task")
	}
	_, cmd, _ := strings.Cut(task, "- go build ")
	cmd, _, _ = strings.Cut(cmd, "\n")
	if got := strings.Contains(" "+cmd+" ", " -trimpath "); got != slices.Contains(buildArgs("legato"), "-trimpath") {
		t.Errorf("build:release uses -trimpath: %v; TestLegatoBuilds* runs go %v", got, buildArgs("legato"))
	}
}
