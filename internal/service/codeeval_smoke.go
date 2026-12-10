package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/engine/managedhooks"
	"github.com/cpave3/legato/internal/engine/plugins"
)

// CodeEvalSmoke checks a CodeEval release's folder before current is
// switched to it, and so before any agent's hook uses it. It runs only a
// release whose tarball matched its checksum:
//   - codeeval version says the version;
//   - codeeval analyze passes on a one-file repository;
//   - legato-hook/HOOK.yaml and legato-plugin/PLUGIN.yaml, when there, are
//     manifests Legato can use, named codeeval.
func CodeEvalSmoke(ctx context.Context, dir, version string) error {
	bin := filepath.Join(dir, "codeeval")
	out, err := runSmoke(ctx, 30*time.Second, "", bin, "version")
	if err != nil {
		return fmt.Errorf("codeeval version: %w", err)
	}
	if !strings.HasPrefix(strings.TrimSpace(out), "codeeval "+version) {
		return fmt.Errorf("codeeval version said %q, not %s", firstLine(strings.TrimSpace(out)), version)
	}
	fixture, err := os.MkdirTemp("", "legato-codeeval-smoke-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(fixture)
	if err := smokeFixture(ctx, fixture); err != nil {
		return fmt.Errorf("making a repository to analyze: %w", err)
	}
	if _, err := runSmoke(ctx, time.Minute, fixture, bin, "analyze", "--repo", fixture, "--rev", "HEAD", "--format", "none", "--no-cache"); err != nil {
		return fmt.Errorf("codeeval analyze on a one-file repository: %w", err)
	}
	return checkCodeEvalManifests(dir)
}

// checkCodeEvalManifests scans the release's hook and plugin as Legato's
// folders would list them, through a link named codeeval.
func checkCodeEvalManifests(dir string) error {
	scratch, err := os.MkdirTemp("", "legato-codeeval-manifests-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(scratch)
	scans := map[string]func(string) (string, error){"legato-hook": scanHookProblem, "legato-plugin": scanPluginProblem}
	for _, folder := range []string{"legato-hook", "legato-plugin"} {
		if err := checkCodeEvalManifest(dir, scratch, folder, scans[folder]); err != nil {
			return err
		}
	}
	return nil
}

// checkCodeEvalManifest scans one of the release's folders, when it has
// it, through a link named codeeval in a folder of its own under scratch.
func checkCodeEvalManifest(dir, scratch, folder string, scan func(string) (string, error)) error {
	src := filepath.Join(dir, folder)
	if _, err := os.Stat(src); err != nil {
		return nil
	}
	d := filepath.Join(scratch, folder)
	if err := os.Mkdir(d, 0o700); err != nil {
		return err
	}
	if err := os.Symlink(src, filepath.Join(d, "codeeval")); err != nil {
		return err
	}
	problem, err := scan(d)
	if err == nil && problem != "" {
		err = errors.New(problem)
	}
	if err != nil {
		return fmt.Errorf("%s: %w", folder, err)
	}
	return nil
}

func scanHookProblem(d string) (string, error) {
	hooks, err := managedhooks.Scan(d)
	return onlyProblem(hooks, err, func(h managedhooks.Hook) string { return h.Err })
}

func scanPluginProblem(d string) (string, error) {
	list, err := plugins.Scan(d)
	return onlyProblem(list, err, func(p plugins.Plugin) string { return p.Err })
}

// onlyProblem is why the one entry a scan of a part's folder lists is not
// usable: "" when it is, an error when the scan failed or listed other
// than one.
func onlyProblem[T any](list []T, err error, problem func(T) string) (string, error) {
	if err != nil || len(list) != 1 {
		return "", errors.Join(err, errors.New("not listed"))
	}
	return problem(list[0]), nil
}

// smokeFixture makes a git repository with one Go file and one commit,
// without the operator's git configuration.
func smokeFixture(ctx context.Context, dir string) error {
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		return err
	}
	for _, args := range [][]string{
		{"init", "-q"},
		{"add", "main.go"},
		{"-c", "user.name=Legato", "-c", "user.email=legato@localhost", "-c", "commit.gpgsign=false", "commit", "-q", "-m", "smoke"},
	} {
		if _, err := runSmoke(ctx, 30*time.Second, dir, "git", args...); err != nil {
			return err
		}
	}
	return nil
}

func runSmoke(ctx context.Context, limit time.Duration, dir, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.WaitDelay = time.Second
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return "", fmt.Errorf("did not finish in %s", limit)
		}
		if line := lastLine(stderr.String()); line != "" {
			return "", fmt.Errorf("%w: %s", err, line)
		}
		return "", err
	}
	return stdout.String(), nil
}

// CodeEvalVersionsInUse names the CodeEval versions running agents were
// given: each agent's managed hooks name, in their hook.env files under the
// capability folders, the folder current led to at its launch. It sees
// only this Legato's data folder; the install folder is shared by every
// Legato on the home, so another data folder's agents are not protected.
func CodeEvalVersionsInUse(capabilitiesDir, root string) func() map[string]bool {
	return func() map[string]bool {
		used := map[string]bool{}
		realRoot, err := filepath.EvalSymlinks(root)
		if err != nil {
			return used
		}
		files, _ := filepath.Glob(filepath.Join(capabilitiesDir, "*", "*", "*", "env", "*.env"))
		for _, file := range files {
			versionsNamedIn(file, realRoot+string(filepath.Separator), used)
		}
		return used
	}
}

// versionsNamedIn adds to used the version folders under prefix that a
// hook.env's values name (a value may be several paths joined with ":").
func versionsNamedIn(file, prefix string, used map[string]bool) {
	data, err := os.ReadFile(file)
	if err != nil {
		return
	}
	for _, line := range strings.Split(string(data), "\n") {
		_, value, _ := strings.Cut(line, "=")
		for _, path := range strings.Split(value, ":") {
			if rest, ok := strings.CutPrefix(path, prefix); ok {
				version, _, _ := strings.Cut(rest, string(filepath.Separator))
				used[version] = true
			}
		}
	}
}
