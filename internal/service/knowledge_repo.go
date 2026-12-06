package service

import (
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/cpave3/legato/internal/engine/obsidianvault"
	"github.com/cpave3/legato/internal/leaf/regularfile"
)

// The repository a page with no folder goes under (LEG-840): the writer's
// repository as <owner>/<name>, from its job clone, its task's code
// context, or the origin remote of its working directory, read from git's
// files without running git. See docs/ai/knowledge.md § Page rules.

// SafeKnowledgeRepo says whether a repository can name a page's folder:
// exactly owner/name, each a folder name the vault engine would make.
func SafeKnowledgeRepo(repo string) bool {
	owner, name, ok := strings.Cut(repo, "/")
	if !ok || strings.Contains(name, "/") {
		return false
	}
	return obsidianvault.CheckFolderName(owner) == nil && obsidianvault.CheckFolderName(name) == nil
}

// defaultPageFolder is the folder of a page created with none: the
// actor's repository when it is safe, else general.
func defaultPageFolder(actor KnowledgeActor) string {
	if SafeKnowledgeRepo(actor.Repo) {
		return actor.Repo
	}
	return defaultKnowledgeFolder
}

// ParseRepoRemote reads a git remote's owner and name: the last two
// segments of its path, without ".git", on any host. It reads https://,
// http://, ssh:// and scp-style [user@]host:path remotes; file:// and
// local paths are none, as is a path of fewer than two segments.
// Credentials in a URL are never part of the result.
func ParseRepoRemote(remote string) (owner, name string, ok bool) {
	remote = strings.TrimSpace(remote)
	var p string
	if scheme, _, found := strings.Cut(remote, "://"); found {
		switch strings.ToLower(scheme) {
		case "https", "http", "ssh":
		default:
			return "", "", false
		}
		u, err := url.Parse(remote)
		if err != nil || u.Host == "" {
			return "", "", false
		}
		p = u.Path
	} else {
		colon := strings.IndexByte(remote, ':')
		if colon <= 0 || strings.Contains(remote[:colon], "/") {
			return "", "", false
		}
		p = remote[colon+1:]
	}
	var segs []string
	for _, seg := range strings.Split(p, "/") {
		if seg != "" {
			segs = append(segs, seg)
		}
	}
	if len(segs) < 2 {
		return "", "", false
	}
	owner, name = segs[len(segs)-2], strings.TrimSuffix(segs[len(segs)-1], ".git")
	// A colon or @ left in either is part of a host or credentials that
	// scp-style syntax does not allow.
	if owner == "" || name == "" || strings.ContainsAny(owner+name, ":@") {
		return "", "", false
	}
	return owner, name, true
}

// RepoFromWorkDir is the owner/name of the origin remote of the checkout
// dir is in, "" when there is none. It walks up from dir to the first
// .git, stopping before the home directory and at the file system's root,
// and reads the first url of [remote "origin"] in git's config, without
// applying insteadOf or includes.
func RepoFromWorkDir(dir string) string {
	// codeeval-ignore lost-errors/error-to-success: with no home directory known, the walk stops at the file system's root alone.
	home, _ := os.UserHomeDir()
	return repoFromWorkDir(dir, home, readGitFile)
}

// maxGitFile bounds what is read of one of git's files in a checkout.
const maxGitFile = 1 << 20

// readGitFile reads one of git's small files in a checkout an agent can
// write, only when it is a regular file, so a FIFO or a device there
// cannot hang the call, and at most maxGitFile bytes of it.
func readGitFile(path string) ([]byte, error) {
	file, err := regularfile.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return io.ReadAll(io.LimitReader(file, maxGitFile))
}

func repoFromWorkDir(dir, home string, readFile func(string) ([]byte, error)) string {
	if dir == "" {
		return ""
	}
	if home != "" {
		home = filepath.Clean(home)
	}
	for d := filepath.Clean(dir); d != home; {
		if config, found := gitConfigOf(d, readFile); found {
			owner, name, ok := ParseRepoRemote(originURL(config))
			if !ok {
				return ""
			}
			return owner + "/" + name
		}
		parent := filepath.Dir(d)
		if parent == d {
			break
		}
		d = parent
	}
	return ""
}

// gitConfigOf is the config of the repository whose .git is in dir: its
// .git folder's, or, for a .git file, that of the folder its gitdir names
// (its commondir's for a linked worktree).
func gitConfigOf(dir string, readFile func(string) ([]byte, error)) ([]byte, bool) {
	gitPath := filepath.Join(dir, ".git")
	if config, err := readFile(filepath.Join(gitPath, "config")); err == nil {
		return config, true
	}
	link, err := readFile(gitPath)
	if err != nil {
		return nil, false
	}
	gitdir, ok := strings.CutPrefix(strings.TrimSpace(string(link)), "gitdir:")
	if !ok {
		return nil, false
	}
	gitdir = relativeTo(dir, strings.TrimSpace(gitdir))
	if common, err := readFile(filepath.Join(gitdir, "commondir")); err == nil {
		gitdir = relativeTo(gitdir, strings.TrimSpace(string(common)))
	}
	config, err := readFile(filepath.Join(gitdir, "config"))
	return config, err == nil
}

func relativeTo(base, p string) string {
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Join(base, p)
}

// originURL is the first url of [remote "origin"] in a git config, "" when
// it has none. Section names ignore case, the subsection does not.
func originURL(config []byte) string {
	in := false
	for _, line := range strings.Split(string(config), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			in = isOriginSection(line)
			continue
		}
		if !in {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if ok && strings.EqualFold(strings.TrimSpace(key), "url") {
			return configValue(value)
		}
	}
	return ""
}

func isOriginSection(line string) bool {
	inner, ok := strings.CutSuffix(strings.TrimPrefix(line, "["), "]")
	if !ok {
		return false
	}
	section, sub, ok := strings.Cut(inner, " ")
	return ok && strings.EqualFold(section, "remote") && strings.TrimSpace(sub) == `"origin"`
}

// configValue is a config value without its quotes or a trailing comment.
func configValue(v string) string {
	v = strings.TrimSpace(v)
	if strings.HasPrefix(v, `"`) {
		if end := strings.IndexByte(v[1:], '"'); end >= 0 {
			return v[1 : end+1]
		}
		return strings.TrimPrefix(v, `"`)
	}
	if i := strings.IndexAny(v, "#;"); i >= 0 {
		v = v[:i]
	}
	return strings.TrimSpace(v)
}
