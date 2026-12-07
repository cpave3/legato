package gitrepo

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
)

// fixtureIdentity and fixtureDate are the author, committer and time of a
// commit InitCommit makes, so the same files always make the same commit.
const (
	fixtureIdentity = "Legato"
	fixtureEmail    = "legato@localhost"
	fixtureDate     = "2000-01-01T00:00:00Z"
)

// InitCommit makes dir a repository on main whose one commit holds every
// file in it, and returns that commit. The author, committer and time are
// fixed, so the same files make the same commit. Nothing dir holds runs:
// git runs hardened, as every Runner call does.
func (r Runner) InitCommit(ctx context.Context, dir, message string) (string, error) {
	env := []string{"GIT_AUTHOR_NAME=" + fixtureIdentity, "GIT_AUTHOR_EMAIL=" + fixtureEmail, "GIT_AUTHOR_DATE=" + fixtureDate,
		"GIT_COMMITTER_NAME=" + fixtureIdentity, "GIT_COMMITTER_EMAIL=" + fixtureEmail, "GIT_COMMITTER_DATE=" + fixtureDate}
	for _, args := range [][]string{
		{"init", "--quiet", "--initial-branch=main"},
		{"add", "--all"},
		{"commit", "--quiet", "--no-verify", "--allow-empty", "--message", message},
	} {
		if _, err := r.runEnv(ctx, dir, env, args...); err != nil {
			return "", err
		}
	}
	return r.runEnv(ctx, dir, nil, "rev-parse", "HEAD")
}

// runEnv is run with more variables in git's environment.
func (r Runner) runEnv(ctx context.Context, dir string, env []string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, r.git(), append(append([]string{}, hardened...), args...)...)
	cmd.Dir = dir
	cmd.Env = append(r.env(), env...)
	out, err := cmd.Output()
	if err != nil {
		detail := ""
		if exit, ok := err.(*exec.ExitError); ok {
			detail = lastLine(string(exit.Stderr))
		}
		return "", fmt.Errorf("git %s: %w: %s", args[0], err, detail)
	}
	return strings.TrimSpace(string(out)), nil
}
