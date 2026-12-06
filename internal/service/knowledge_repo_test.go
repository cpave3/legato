package service

import (
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestARemoteGivesTheLastTwoSegmentsOfItsPath(t *testing.T) {
	t.Parallel()
	for url, want := range map[string]string{
		"git@github.com:o/r.git":                       "o/r",
		"git@github.com:o/r":                           "o/r",
		"github.com:Owner/Repo.git":                    "Owner/Repo",
		"https://github.com/cpave3/legato.git":         "cpave3/legato",
		"https://github.com/cpave3/legato/":            "cpave3/legato",
		"http://gitlab.example.com/group/sub/proj.git": "sub/proj",
		"https://user:secret@host.example/o/r.git":     "o/r",
		"ssh://git@host.example:2222/o/r.git":          "o/r",
		"ssh://host.example/deep/o/r":                  "o/r",
		"  git@github.com:o/r.git\n":                   "o/r",
	} {
		owner, name, ok := ParseRepoRemote(url)
		if !ok || owner+"/"+name != want {
			t.Errorf("%q = %q %q %v, want %s", url, owner, name, ok, want)
		}
	}
	for _, url := range []string{
		"", "file:///srv/git/o/r.git", "/srv/git/o/r.git", "../o/r", "o/r",
		"host:repo.git", "https://host/repo", "https://host/", "git://host/o/r.git",
		"user:secret@host:o/r.git",
	} {
		if owner, name, ok := ParseRepoRemote(url); ok {
			t.Errorf("%q = %q %q, want none", url, owner, name)
		}
	}
}

// fakeFiles is a file system of whole files for repoFromWorkDir: a path
// absent is fs.ErrNotExist.
type fakeFiles map[string]string

func (f fakeFiles) read(path string) ([]byte, error) {
	if s, ok := f[filepath.Clean(path)]; ok {
		return []byte(s), nil
	}
	return nil, fs.ErrNotExist
}

func TestTheWorkingDirectorysOriginIsFoundFromGitsFiles(t *testing.T) {
	t.Parallel()
	origin := "[core]\n\tbare = false\n[remote \"upstream\"]\n\turl = git@github.com:up/stream.git\n[Remote \"origin\"]\n\tfetch = +refs/heads/*:refs/remotes/origin/*\n\turl = \"git@github.com:o/r.git\" # the first\n\tURL = git@github.com:second/one.git\n[branch \"main\"]\n\tremote = origin\n"
	for name, c := range map[string]struct {
		files fakeFiles
		dir   string
		want  string
	}{
		"a checkout":         {fakeFiles{"/w/app/.git/config": origin}, "/w/app", "o/r"},
		"a folder inside it": {fakeFiles{"/w/app/.git/config": origin}, "/w/app/cmd/x", "o/r"},
		"a linked worktree": {fakeFiles{
			"/w/feature/.git":                         "gitdir: /w/app/.git/worktrees/feature\n",
			"/w/app/.git/worktrees/feature/commondir": "../..\n",
			"/w/app/.git/config":                      origin,
		}, "/w/feature", "o/r"},
		"a relative gitdir": {fakeFiles{
			"/w/app/.git":                "gitdir: ../.git/modules/app",
			"/w/.git/modules/app/config": "[remote \"origin\"]\n\turl = https://host.example/sub/module.git\n",
		}, "/w/app", "sub/module"},
		"no origin":       {fakeFiles{"/w/app/.git/config": "[remote \"upstream\"]\n\turl = git@github.com:up/stream.git\n"}, "/w/app", ""},
		"no repository":   {fakeFiles{}, "/w/app", ""},
		"the home's .git": {fakeFiles{"/home/me/.git/config": origin}, "/home/me/notes", ""},
		"a local origin":  {fakeFiles{"/w/app/.git/config": "[remote \"origin\"]\n\turl = /srv/git/o/r.git\n"}, "/w/app", ""},
	} {
		if got := repoFromWorkDir(c.dir, "/home/me", c.files.read); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

func TestTheOriginOfARealCheckoutIsFound(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	dir := t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"remote", "add", "origin", "git@github.com:Acme/Widgets.git"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	sub := filepath.Join(dir, "pkg")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := RepoFromWorkDir(sub); got != "Acme/Widgets" {
		t.Fatalf("%q", got)
	}
}

func TestAPageWithNoFolderGoesUnderItsRepositoryElseGeneral(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	ctx := context.Background()
	for repo, want := range map[string]string{
		"owner/repo":    "owner/repo/Page.md",
		"":              "general/Page.md",
		"owner/.github": "general/Page.md",
		"a/b/c":         "general/Page.md",
		"owner/re:po":   "general/Page.md",
	} {
		actor := agentActor
		actor.Repo = repo
		written, err := f.newService().Create(ctx, actor, CreatePage{Title: "Page", Body: "x"})
		if err != nil {
			t.Fatalf("%q: %v", repo, err)
		}
		if written.Path != want {
			t.Errorf("%q: %q, want %q", repo, written.Path, want)
		}
		if err := os.RemoveAll(filepath.Join(f.vault, strings.Split(want, "/")[0])); err != nil {
			t.Fatal(err)
		}
	}
	// The folder already made keeps its spelling.
	if err := os.MkdirAll(filepath.Join(f.vault, "Owner", "Repo"), 0o755); err != nil {
		t.Fatal(err)
	}
	actor := agentActor
	actor.Repo = "owner/repo"
	written, err := f.svc.Create(ctx, actor, CreatePage{Title: "Other", Body: "x"})
	if err != nil || written.Path != "Owner/Repo/Other.md" {
		t.Fatalf("%+v %v", written, err)
	}
}

func TestOnlyARepositoryOfTwoSafeSegmentsNamesAFolder(t *testing.T) {
	t.Parallel()
	for repo, want := range map[string]bool{
		"owner/repo": true, "Owner/My Repo": true,
		"": false, "repo": false, "a/b/c": false, "owner/.github": false, ".x/repo": false,
		"owner/repo.": false, "owner/ repo": false, "owner/re|po": false, "/repo": false,
	} {
		if got := SafeKnowledgeRepo(repo); got != want {
			t.Errorf("%q = %v", repo, got)
		}
	}
}
