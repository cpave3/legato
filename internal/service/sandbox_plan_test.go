package service

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/sandbox"
)

// fakeFS answers the plan's questions about the host: which paths exist,
// which are folders, and which are symbolic links.
type fakeFS map[string]string // path -> "dir", "file", or "link:<target>"

func (f fakeFS) Probe(path string) PathInfo {
	kind, ok := f[path]
	switch {
	case !ok:
		return PathInfo{}
	case strings.HasPrefix(kind, "link:"):
		return PathInfo{Exists: true, Link: strings.TrimPrefix(kind, "link:")}
	default:
		return PathInfo{Exists: true, Dir: kind == "dir"}
	}
}

func hostFS() fakeFS {
	return fakeFS{
		"/usr": "dir", "/etc": "dir", "/bin": "link:usr/bin", "/lib64": "link:usr/lib64", "/home": "link:var/home",
		"/run/systemd/resolve": "dir",
		"/var/home/me":         "dir", "/var/home/me/.claude": "dir", "/var/home/me/.claude.json": "file",
		"/var/home/me/.codex": "dir", "/var/home/me/.ssh": "dir", "/var/home/me/.config/gh": "dir",
		"/var/home/me/.gitconfig": "file", "/var/home/me/.local/bin": "dir", "/var/home/me/go/pkg/mod": "dir",
		"/var/home/me/Projects/app": "dir", "/var/home/me/Projects": "dir",
		"/var/home/me/.config/legato": "dir", "/var/home/me/.local/share/legato": "dir",
		"/var/home/me/.local/share/legato/claude-mod":       "dir",
		"/var/home/me/.local/share/legato/jobs/ex-1/widget": "dir", "/var/home/me/.local/share/legato/jobs/ex-2/gadget": "dir",
	}
}

func baseInput() SandboxPlanInput {
	return SandboxPlanInput{
		Home: "/var/home/me", WorkDir: "/var/home/me/Projects/app", ExecutionID: "ex-1", TaskID: "t1", AgentKind: "claude-code",
		RuntimeDir: "/run/user/1000/legato", DataDir: "/var/home/me/.local/share/legato", ConfigPath: "/var/home/me/.config/legato/config.yaml",
		BinaryPath: "/var/home/me/.local/bin/legato", BrokerSocket: "/run/user/1000/legato/broker/broker.sock",
		DefaultMounts: true, FS: hostFS(),
	}
}

func mounted(plan sandbox.Plan) map[string]sandbox.Mount {
	out := map[string]sandbox.Mount{}
	for _, m := range plan.Mounts {
		dest := m.Dest
		if dest == "" {
			dest = m.Path
		}
		out[dest] = m
	}
	return out
}

func TestTheSandboxSeesItsWorkAndToolsAndNoCredentials(t *testing.T) {
	plan, err := BuildSandboxPlan(baseInput())
	if err != nil {
		t.Fatal(err)
	}
	m := mounted(plan)
	want := map[string]sandbox.Kind{
		"/usr": sandbox.ReadOnly, "/etc": sandbox.ReadOnly, "/bin": sandbox.Symlink, "/home": sandbox.Symlink,
		"/var/home/me/Projects/app": sandbox.ReadWrite,
		"/var/home/me/.claude":      sandbox.ReadWrite, "/var/home/me/.claude.json": sandbox.ReadWrite,
		"/var/home/me/.local/bin": sandbox.ReadOnly, "/var/home/me/go/pkg/mod": sandbox.ReadWrite,
		"/run/user/1000/legato/broker":                sandbox.ReadOnly,
		"/var/home/me/.local/share/legato/claude-mod": sandbox.ReadOnly,
		"/tmp": sandbox.ReadWrite,
	}
	for path, kind := range want {
		if got, ok := m[path]; !ok || got.Kind != kind {
			t.Errorf("%s: %+v, want kind %v", path, got, kind)
		}
	}
	if m["/bin"].Target != "usr/bin" || m["/tmp"].Path != "/var/home/me/.local/share/legato/sandbox/ex-1/tmp" {
		t.Errorf("bin = %+v, tmp = %+v", m["/bin"], m["/tmp"])
	}
	for _, never := range []string{"/var/home/me/.ssh", "/var/home/me/.config/gh", "/var/home/me/.gitconfig", "/var/home/me/.config/legato",
		"/var/home/me/.local/share/legato", "/var/home/me/.codex", "/run/user/1000/legato"} {
		if _, ok := m[never]; ok {
			t.Errorf("%s is mounted", never)
		}
	}
	if plan.Home != "/var/home/me" || plan.Chdir != "/var/home/me/Projects/app" || plan.Setenv["LEGATO_SANDBOXED"] != "1" || plan.Setenv["TMPDIR"] != "/tmp" ||
		plan.Setenv["CLAUDE_CODE_TMPDIR"] != "/tmp" {
		// Claude Code's temp folder follows CLAUDE_CODE_TMPDIR, not TMPDIR: an
		// operator's own value must not reach the sandbox.
		t.Errorf("home %q chdir %q env %v", plan.Home, plan.Chdir, plan.Setenv)
	}
	unset := strings.Join(plan.Unsetenv, " ")
	for _, v := range []string{"OP_SERVICE_ACCOUNT_TOKEN", "GITHUB_TOKEN", "DBUS_SESSION_BUS_ADDRESS", "TMUX", "DOCKER_HOST"} {
		if !strings.Contains(unset, v) {
			t.Errorf("%s is not unset", v)
		}
	}
}

func TestEachAgentToolSeesItsOwnState(t *testing.T) {
	t.Parallel()
	in := baseInput()
	in.AgentKind = "codex"
	plan, _ := BuildSandboxPlan(in)
	m := mounted(plan)
	if m["/var/home/me/.codex"].Kind != sandbox.ReadWrite {
		t.Error("codex does not see ~/.codex")
	}
	if _, ok := m["/var/home/me/.claude"]; ok {
		t.Error("codex sees ~/.claude")
	}
}

func TestChimeraModsAndHooksAreReadOnlyWhileStateStaysWritable(t *testing.T) {
	for _, defaults := range []bool{true, false} {
		in := baseInput()
		in.AgentKind, in.DefaultMounts = "chimera", defaults
		fs := hostFS()
		fs["/var/home/me/.local/share"] = "dir"
		for _, path := range []string{"/var/home/me/.chimera", "/var/home/me/.chimera/mods", "/var/home/me/.chimera/hooks", in.DataDir + "/chimera-mod"} {
			fs[path] = "dir"
		}
		in.FS = fs
		in.Extra = []SandboxPath{{Path: "/var/home/me/.local/share", Access: "read"}}
		plan, err := BuildSandboxPlan(in)
		if err != nil {
			t.Fatal(err)
		}
		m := mounted(plan)
		for path, kind := range map[string]sandbox.Kind{
			"/var/home/me/.chimera":       sandbox.ReadWrite,
			"/var/home/me/.chimera/mods":  sandbox.ReadOnly,
			"/var/home/me/.chimera/hooks": sandbox.ReadOnly,
			in.DataDir + "/chimera-mod":   sandbox.ReadOnly,
			in.DataDir:                    sandbox.HideDir,
		} {
			if got, ok := m[path]; !ok || got.Kind != kind {
				t.Errorf("default_mounts=%v: %s = %+v (present %v), want %v", defaults, path, got, ok, kind)
			}
		}
		for i, mount := range plan.Mounts {
			if mount.Path != "/var/home/me/.chimera/mods" && mount.Path != "/var/home/me/.chimera/hooks" && mount.Path != in.DataDir+"/chimera-mod" {
				continue
			}
			for _, later := range plan.Mounts[i+1:] {
				if within(mount.Path, later.Path) && mount.Path != later.Path {
					t.Errorf("%s is covered by later mount %+v", mount.Path, later)
				}
			}
		}
	}
}

func TestChimeraRefusesSymlinkedProtectedDirectories(t *testing.T) {
	for _, name := range []string{"mods", "hooks"} {
		for _, target := range []string{"../shared", "../missing", "../.ssh"} {
			t.Run(name+target, func(t *testing.T) {
				in := baseInput()
				in.AgentKind = "chimera"
				path := filepath.Join(in.Home, ".chimera", name)
				in.FS.(fakeFS)[path] = "link:" + target
				_, err := BuildSandboxPlan(in)
				if err == nil || !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), "symlink") || !strings.Contains(err.Error(), "real directory") {
					t.Fatalf("want actionable refusal of %s, got %v", path, err)
				}
			})
		}
	}
}

func TestChimeraLinkedModsFollowSafeTargetsReadOnly(t *testing.T) {
	root := t.TempDir()
	in := baseInput()
	in.Home, in.WorkDir, in.DataDir = root+"/home", root+"/work", root+"/data"
	in.AgentKind, in.DefaultMounts, in.FS = "chimera", false, HostFS{}
	mods := filepath.Join(in.Home, ".chimera/mods")
	shared := filepath.Join(in.Home, ".agents/mods")
	target := filepath.Join(root, "registry/example")
	workspaceMod := filepath.Join(in.WorkDir, "mod")
	secret := filepath.Join(in.Home, ".ssh")
	for _, dir := range []string{mods, shared, target, secret, in.WorkDir, workspaceMod} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for link, dest := range map[string]string{
		filepath.Join(mods, "example"):   "../../.agents/mods/example",
		filepath.Join(shared, "example"): target,
		filepath.Join(mods, "keys"):      secret,
		filepath.Join(mods, "workspace"): workspaceMod,
	} {
		if err := os.Symlink(dest, link); err != nil {
			t.Fatal(err)
		}
	}
	plan, err := BuildSandboxPlan(in)
	if err != nil {
		t.Fatal(err)
	}
	m := mounted(plan)
	if got, ok := m[target]; !ok || got.Kind != sandbox.ReadOnly {
		t.Errorf("linked mod target = %+v (present %v), want read-only", got, ok)
	}
	if got, ok := m[workspaceMod]; !ok || got.Kind != sandbox.ReadOnly {
		t.Errorf("linked mod inside writable checkout = %+v (present %v), want read-only", got, ok)
	}
	if got, ok := m[filepath.Join(shared, "example")]; !ok || got.Kind != sandbox.Symlink || got.Target != target {
		t.Errorf("intermediate link = %+v (present %v)", got, ok)
	}
	if _, ok := m[secret]; ok {
		t.Error("a mod link exposed credentials")
	}
}

func TestChimeraRefusesHookAliasesIntoWritableCheckout(t *testing.T) {
	for _, directory := range []bool{false, true} {
		t.Run(map[bool]string{false: "script", true: "event-directory"}[directory], func(t *testing.T) {
			root := t.TempDir()
			in := baseInput()
			in.Home, in.WorkDir, in.DataDir = root+"/home", root+"/work", root+"/data"
			in.AgentKind, in.DefaultMounts, in.FS = "chimera", false, HostFS{}
			hooks := filepath.Join(in.Home, ".chimera/hooks")
			source := filepath.Join(in.WorkDir, "hooks")
			for _, dir := range []string{hooks, source} {
				if err := os.MkdirAll(dir, 0700); err != nil {
					t.Fatal(err)
				}
			}
			link, target := filepath.Join(hooks, "Stop"), source
			if !directory {
				if err := os.Mkdir(link, 0700); err != nil {
					t.Fatal(err)
				}
				link, target = filepath.Join(link, "custom.sh"), filepath.Join(source, "custom.sh")
				if err := os.WriteFile(target, []byte("#!/bin/sh\n"), 0700); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Symlink(target, link); err != nil {
				t.Fatal(err)
			}
			_, err := BuildSandboxPlan(in)
			if err == nil || !strings.Contains(err.Error(), link) || !strings.Contains(err.Error(), "symlink") {
				t.Fatalf("want actionable hook alias refusal, got %v", err)
			}
		})
	}
}

func TestAMountThatHoldsACredentialHidesIt(t *testing.T) {
	t.Parallel()
	in := baseInput()
	in.Extra = []SandboxPath{{Path: "/var/home/me", Access: "read"}}
	plan, err := BuildSandboxPlan(in)
	if err != nil {
		t.Fatal(err)
	}
	m := mounted(plan)
	if m["/var/home/me/.ssh"].Kind != sandbox.HideDir || m["/var/home/me/.gitconfig"].Kind != sandbox.Hide || m["/var/home/me/.config/legato"].Kind != sandbox.HideDir {
		t.Fatalf("ssh %+v gitconfig %+v legato %+v", m["/var/home/me/.ssh"], m["/var/home/me/.gitconfig"], m["/var/home/me/.config/legato"])
	}
	// A hide comes after the mount it covers.
	var home, ssh int
	for i, mount := range plan.Mounts {
		if mount.Path == "/var/home/me" && mount.Kind == sandbox.ReadOnly {
			home = i
		}
		if mount.Path == "/var/home/me/.ssh" {
			ssh = i
		}
	}
	if ssh < home {
		t.Error("~/.ssh is hidden before home is mounted")
	}
}

func TestAMountInsideACredentialIsRefused(t *testing.T) {
	t.Parallel()
	for _, path := range []string{"/var/home/me/.ssh", "/var/home/me/.config/gh/hosts.yml", "/var/home/me/.local/share/legato", "/var/home/me/.azure"} {
		in := baseInput()
		in.Extra = []SandboxPath{{Path: path, Access: "read"}}
		if _, err := BuildSandboxPlan(in); err == nil {
			t.Errorf("%s was mounted", path)
		}
	}
	in := baseInput()
	in.WorkDir = "/var/home/me/.ssh"
	if _, err := BuildSandboxPlan(in); err == nil {
		t.Error("an agent was given ~/.ssh as its working directory")
	}
}

func TestToolchainsCanBeTurnedOff(t *testing.T) {
	t.Parallel()
	in := baseInput()
	in.DefaultMounts = false
	plan, _ := BuildSandboxPlan(in)
	if _, ok := mounted(plan)["/var/home/me/.local/bin"]; ok {
		t.Error("toolchains are mounted with default_mounts off")
	}
}

func TestTheSessionsOwnSocketsAndGitIdentityReachIn(t *testing.T) {
	in := baseInput()
	in.SSHSocket = "/run/user/1000/legato/ssh/ex-1/agent.sock"
	in.GitCommonDir = "/var/home/me/Projects/app-main/.git"
	in.GitIdentity = [2]string{"Ada", "ada@example.com"}
	fs := hostFS()
	fs["/var/home/me/Projects/app-main/.git"] = "dir"
	fs["/run/user/1000/legato/ssh/ex-1"] = "dir"
	fs["/run/user/1000/legato/ssh/ex-1/agent.sock"] = "file"
	in.FS = fs
	plan, _ := BuildSandboxPlan(in)
	m := mounted(plan)
	// The socket's folder, so a socket made again there is seen (LEG-720).
	if m["/run/user/1000/legato/ssh/ex-1"].Kind != sandbox.ReadOnly || m["/var/home/me/Projects/app-main/.git"].Kind != sandbox.ReadWrite {
		t.Fatalf("ssh %+v git %+v", m["/run/user/1000/legato/ssh/ex-1"], m["/var/home/me/Projects/app-main/.git"])
	}
	if _, ok := m["/run/user/1000/legato/ssh"]; ok {
		t.Fatal("the folder of every execution's socket is mounted")
	}
	if plan.Setenv["GIT_AUTHOR_NAME"] != "Ada" || plan.Setenv["GIT_COMMITTER_EMAIL"] != "ada@example.com" {
		t.Fatalf("env = %v", plan.Setenv)
	}
}

// An older flat socket path is bound as the file: its folder holds every
// execution's socket.
func TestAFlatSSHSocketPathIsBoundAsTheSocketAlone(t *testing.T) {
	in := baseInput()
	in.SSHSocket = "/run/user/1000/legato/ssh/ex-1.sock"
	fs := hostFS()
	fs["/run/user/1000/legato/ssh/ex-1.sock"] = "file"
	in.FS = fs
	plan, _ := BuildSandboxPlan(in)
	m := mounted(plan)
	if m["/run/user/1000/legato/ssh/ex-1.sock"].Kind != sandbox.ReadOnly {
		t.Fatalf("ssh %+v", m["/run/user/1000/legato/ssh/ex-1.sock"])
	}
	if _, ok := m["/run/user/1000/legato/ssh"]; ok {
		t.Fatal("the folder of every execution's socket is mounted")
	}
}

// linkedFS is a host whose /home is a link to var/home, as on Fedora
// Silverblue: every path is checked and mounted where it really is.
type linkedFS struct{ fakeFS }

func (l linkedFS) Real(path string) string {
	if path == "/home" || strings.HasPrefix(path, "/home/") {
		return "/var" + path
	}
	return path
}

func TestPathsThroughALinkAreCheckedAndMountedWhereTheyReallyAre(t *testing.T) {
	t.Parallel()
	in := baseInput()
	in.FS = linkedFS{hostFS()}
	in.Home = "/home/me"
	in.WorkDir = "/home/me/Projects/app"
	plan, err := BuildSandboxPlan(in)
	if err != nil {
		t.Fatal(err)
	}
	m := mounted(plan)
	if plan.Home != "/var/home/me" || m["/var/home/me/Projects/app"].Kind != sandbox.ReadWrite || m["/home"].Kind != sandbox.Symlink {
		t.Fatalf("home %q, mounts %+v", plan.Home, plan.Mounts)
	}
	in.Extra = []SandboxPath{{Path: "/home/me/.ssh"}}
	if _, err := BuildSandboxPlan(in); err == nil {
		t.Fatal("~/.ssh through the link was mounted")
	}
}

func TestAConfigFileBesideTheWorkIsHiddenNotItsFolder(t *testing.T) {
	t.Parallel()
	in := baseInput()
	fs := hostFS()
	fs["/var/home/me/legato.yaml"] = "file"
	in.FS = fs
	in.ConfigPath = "/var/home/me/legato.yaml"
	in.Extra = []SandboxPath{{Path: "/var/home/me", Access: "read"}}
	plan, err := BuildSandboxPlan(in)
	if err != nil {
		t.Fatalf("a config file in home refused the whole home: %v", err)
	}
	if mounted(plan)["/var/home/me/legato.yaml"].Kind != sandbox.Hide {
		t.Fatal("the config file is not hidden")
	}
}

func TestAnAgentSeesOnlyItsOwnToolsInstallation(t *testing.T) {
	t.Parallel()
	in := baseInput()
	fs := hostFS()
	fs["/var/home/me/Projects/chimera"] = "dir"
	fs["/var/home/me/.local/share/claude/versions"] = "dir"
	in.FS = fs
	in.ToolInstalls = map[string][]string{
		"chimera":     {"/var/home/me/Projects/chimera"},
		"claude-code": {"/var/home/me/.local/share/claude/versions"},
	}
	for kind, want := range map[string]string{"claude-code": "/var/home/me/.local/share/claude/versions", "chimera": "/var/home/me/Projects/chimera"} {
		in.AgentKind = kind
		plan, err := BuildSandboxPlan(in)
		if err != nil {
			t.Fatal(err)
		}
		m := mounted(plan)
		if got, ok := m[want]; !ok || got.Kind != sandbox.ReadOnly {
			t.Errorf("%s: its installation %s = %+v", kind, want, got)
		}
		for other, paths := range in.ToolInstalls {
			if other == kind {
				continue
			}
			if _, ok := m[paths[0]]; ok {
				t.Errorf("%s sees %s's installation %s", kind, other, paths[0])
			}
		}
	}
}

func TestNuGetsPackageCacheIsMountedButNotItsConfiguration(t *testing.T) {
	t.Parallel()
	in := baseInput()
	fs := hostFS()
	fs["/var/home/me/.nuget/packages"] = "dir"
	fs["/var/home/me/.nuget/NuGet"] = "dir"
	in.FS = fs
	plan, err := BuildSandboxPlan(in)
	if err != nil {
		t.Fatal(err)
	}
	m := mounted(plan)
	if got, ok := m["/var/home/me/.nuget/packages"]; !ok || got.Kind != sandbox.ReadWrite {
		t.Fatalf("the NuGet cache = %+v, %v", got, ok)
	}
	if _, ok := m["/var/home/me/.nuget/NuGet"]; ok {
		t.Fatal("NuGet's configuration, which can hold feed passwords, is mounted")
	}
}

func mountIndex(plan sandbox.Plan, path string) int {
	for i, m := range plan.Mounts {
		if m.Path == path && m.Dest == "" {
			return i
		}
	}
	return -1
}

// A worktree's files often link into its main checkout (an untracked
// local.settings.json), so the main checkout is seen read-only; its .git
// stays writable for commits, and the worktree itself is writable.
func TestAWorktreeSeesItsMainCheckoutReadOnly(t *testing.T) {
	t.Parallel()
	for name, layout := range map[string]struct{ main, work string }{
		"beside": {"/var/home/me/Development/app", "/var/home/me/Development/app.feature"},
		"inside": {"/var/home/me/Development/app", "/var/home/me/Development/app/.worktrees/feature"},
	} {
		in := baseInput()
		fs := hostFS()
		fs[layout.main] = "dir"
		fs[layout.main+"/.git"] = "dir"
		fs[layout.work] = "dir"
		in.FS, in.WorkDir, in.GitCommonDir = fs, layout.work, layout.main+"/.git"
		plan, err := BuildSandboxPlan(in)
		if err != nil {
			t.Fatal(err)
		}
		m := mounted(plan)
		for _, path := range []string{layout.main, layout.main + "/.git", layout.work} {
			if mountIndex(plan, path) < 0 {
				t.Fatalf("%s: %s is not mounted", name, path)
			}
		}
		if m[layout.main].Kind != sandbox.ReadOnly || m[layout.main+"/.git"].Kind != sandbox.ReadWrite || m[layout.work].Kind != sandbox.ReadWrite {
			t.Fatalf("%s: main %+v, .git %+v, work %+v", name, m[layout.main], m[layout.main+"/.git"], m[layout.work])
		}
		mainAt, gitAt, workAt := mountIndex(plan, layout.main), mountIndex(plan, layout.main+"/.git"), mountIndex(plan, layout.work)
		if mainAt > gitAt || mainAt > workAt {
			t.Fatalf("%s: the main checkout is mounted after what it holds: main %d, .git %d, work %d", name, mainAt, gitAt, workAt)
		}
	}
}

// Bun keeps its install cache inside ~/.bun, beside its binary: the binary
// stays read-only and the cache is writable on top of it.
func TestBunsInstallCacheIsWritableInsideItsReadOnlyFolder(t *testing.T) {
	t.Parallel()
	in := baseInput()
	fs := hostFS()
	fs["/var/home/me/.bun"] = "dir"
	fs["/var/home/me/.bun/install/cache"] = "dir"
	in.FS = fs
	plan, err := BuildSandboxPlan(in)
	if err != nil {
		t.Fatal(err)
	}
	bun, cache := mountIndex(plan, "/var/home/me/.bun"), mountIndex(plan, "/var/home/me/.bun/install/cache")
	if bun < 0 || cache < 0 || cache < bun {
		t.Fatalf("~/.bun at %d, its cache at %d: the cache must be mounted after the folder", bun, cache)
	}
	m := mounted(plan)
	if m["/var/home/me/.bun"].Kind != sandbox.ReadOnly || m["/var/home/me/.bun/install/cache"].Kind != sandbox.ReadWrite {
		t.Fatalf("~/.bun %+v, cache %+v", m["/var/home/me/.bun"], m["/var/home/me/.bun/install/cache"])
	}
}

func TestPackageManagersCachesAreWritableAndTheirLoginsHidden(t *testing.T) {
	t.Parallel()
	in := baseInput()
	fs := hostFS()
	caches := []string{".local/state/pnpm", ".cache/yarn", ".yarn/berry/cache", ".cache/composer", ".gradle/caches", ".gradle/wrapper",
		".m2/repository", ".cache/deno", ".cache/pypoetry", ".cargo/git", ".cache/bun", ".cache/typescript", ".cache/prisma"}
	for _, rel := range caches {
		fs["/var/home/me/"+rel] = "dir"
	}
	// A folder of the person's mounted on purpose that holds registry logins.
	fs["/var/home/me/Projects/app/.yarnrc.yml"] = "file"
	in.FS = fs
	for _, rel := range []string{".yarnrc", ".yarnrc.yml", ".gradle/gradle.properties", ".m2/settings.xml", ".config/composer/auth.json"} {
		fs["/var/home/me/"+rel] = "file"
	}
	in.Extra = []SandboxPath{{Path: "/var/home/me"}}
	plan, err := BuildSandboxPlan(in)
	if err != nil {
		t.Fatal(err)
	}
	m := mounted(plan)
	for _, rel := range caches {
		if got, ok := m["/var/home/me/"+rel]; !ok || got.Kind != sandbox.ReadWrite {
			t.Errorf("~/%s = %+v, %v; want read-write", rel, got, ok)
		}
	}
	for _, rel := range []string{".yarnrc", ".yarnrc.yml", ".gradle/gradle.properties", ".m2/settings.xml", ".config/composer/auth.json"} {
		if got := m["/var/home/me/"+rel]; got.Kind != sandbox.Hide {
			t.Errorf("~/%s = %+v; want hidden", rel, got)
		}
	}
}

// A find-out delegation reads the checkout and its git history, and changes
// neither.
func TestAReadOnlyCheckoutIsMountedReadOnly(t *testing.T) {
	t.Parallel()
	in := baseInput()
	fs := hostFS()
	fs["/var/home/me/Development/app"] = "dir"
	fs["/var/home/me/Development/app/.git"] = "dir"
	fs["/var/home/me/Development/app.feature"] = "dir"
	in.FS, in.WorkDir, in.GitCommonDir = fs, "/var/home/me/Development/app.feature", "/var/home/me/Development/app/.git"
	in.ReadOnlyCheckout = true
	plan, err := BuildSandboxPlan(in)
	if err != nil {
		t.Fatal(err)
	}
	m := mounted(plan)
	for _, path := range []string{in.WorkDir, "/var/home/me/Development/app/.git"} {
		if mountIndex(plan, path) < 0 || m[path].Kind != sandbox.ReadOnly {
			t.Fatalf("%s = %+v, want read-only", path, m[path])
		}
	}
	if m["/var/home/me/.claude"].Kind != sandbox.ReadWrite {
		t.Fatalf("the tool's own state should stay writable: %+v", m["/var/home/me/.claude"])
	}
}

// A job's clone is in Legato's data folder, which the sandbox never sees:
// only the clone the session's task was given is its work.
func TestTheTasksJobCloneIsItsWorkAndNoOtherJobIs(t *testing.T) {
	t.Parallel()
	const clone = "/var/home/me/.local/share/legato/jobs/ex-1/widget"
	in := baseInput()
	in.WorkDir = clone
	if _, err := BuildSandboxPlan(in); err == nil {
		t.Fatal("a folder in Legato's data was taken as work without being the task's job clone")
	}
	in.JobDir = clone
	plan, err := BuildSandboxPlan(in)
	if err != nil {
		t.Fatalf("the task's job clone was refused: %v", err)
	}
	m := mounted(plan)
	if m[clone].Kind != sandbox.ReadWrite || plan.Chdir != clone {
		t.Fatalf("clone %+v chdir %q", m[clone], plan.Chdir)
	}
	for _, never := range []string{"/var/home/me/.local/share/legato", "/var/home/me/.local/share/legato/jobs", "/var/home/me/.local/share/legato/jobs/ex-2/gadget"} {
		if _, ok := m[never]; ok {
			t.Errorf("%s is mounted", never)
		}
	}
	in.Extra = []SandboxPath{{Path: "/var/home/me/.local/share/legato/jobs/ex-2/gadget", Access: "read"}}
	if _, err := BuildSandboxPlan(in); err == nil {
		t.Error("another job's clone was mounted")
	}
}

func TestSccachesCacheIsMounted(t *testing.T) {
	t.Parallel()
	in := baseInput()
	fs := hostFS()
	fs["/var/home/me/.cache/sccache"] = "dir"
	in.FS = fs
	plan, err := BuildSandboxPlan(in)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := mounted(plan)["/var/home/me/.cache/sccache"]; !ok || got.Kind != sandbox.ReadWrite {
		t.Fatalf("sccache's cache, which Rust builds in fresh clones share, = %+v, %v", got, ok)
	}
}

// debianFS is a host whose /home is a folder, not a link (Ubuntu, Debian).
func debianFS() fakeFS {
	return fakeFS{
		"/usr": "dir", "/etc": "dir", "/bin": "link:usr/bin", "/home": "dir", "/run/systemd/resolve": "dir",
		"/home/me": "dir", "/home/me/.claude": "dir", "/home/me/.claude.json": "file",
		"/home/me/.ssh": "dir", "/home/me/.config/gh": "dir", "/home/me/.gitconfig": "file", "/home/me/.local/bin": "dir",
		"/home/me/.bash_history": "file", "/home/me/.local/share": "dir",
		"/home/me/.config/legato": "dir", "/home/me/.local/share/legato": "dir",
		"/home/me/.local/share/legato/claude-mod": "dir", "/home/me/.local/share/legato/repos": "dir",
		"/home/me/.local/share/legato/jobs/ex-1/widget": "dir",
	}
}

func debianInput() SandboxPlanInput {
	return SandboxPlanInput{
		Home: "/home/me", WorkDir: "/home/me/.local/share/legato/jobs/ex-1/widget", JobDir: "/home/me/.local/share/legato/jobs/ex-1/widget",
		ExecutionID: "ex-1", TaskID: "t1", AgentKind: "claude-code",
		RuntimeDir: "/run/user/1000/legato", DataDir: "/home/me/.local/share/legato", ConfigPath: "/home/me/.config/legato/config.yaml",
		BinaryPath: "/home/me/.local/bin/legato", BrokerSocket: "/run/user/1000/legato/broker/broker.sock",
		DefaultMounts: true, FS: debianFS(),
	}
}

// The home folder starts empty: only what the plan lists is in it. A /home
// that is a folder of the host is not mounted, or the whole home would be
// seen under the empty one.
func TestOnAHostWhoseHomeIsAFolderTheHomeStillStartsEmpty(t *testing.T) {
	t.Parallel()
	plan, err := BuildSandboxPlan(debianInput())
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range plan.Mounts {
		if (m.Kind == sandbox.ReadOnly || m.Kind == sandbox.ReadWrite) && m.Dest == "" && within(plan.Home, m.Path) {
			t.Errorf("%s is mounted, which shows the whole home folder %s", m.Path, plan.Home)
		}
	}
	if _, ok := mounted(plan)["/home/me/.claude"]; !ok {
		t.Error("the agent tool's own state is not mounted")
	}
}

// A folder that is hidden is covered after the mount that holds it, never
// after one the sandbox must see inside it: the job clone the agent works
// in, Legato's mod and its repository cache are all in the data folder.
func TestACoverNeverHidesWhatTheSandboxMustSee(t *testing.T) {
	t.Parallel()
	in := debianInput()
	in.Extra = []SandboxPath{{Path: "/home/me/.local/share", Access: "read"}} // a resource that holds the data folder
	plan, err := BuildSandboxPlan(in)
	if err != nil {
		t.Fatal(err)
	}
	hidden := false
	for i, m := range plan.Mounts {
		if m.Kind != sandbox.Hide && m.Kind != sandbox.HideDir {
			continue
		}
		hidden = hidden || m.Path == in.DataDir
		for _, earlier := range plan.Mounts[:i] {
			dest := earlier.Dest
			if dest == "" {
				dest = earlier.Path
			}
			if earlier.Kind != sandbox.Hide && earlier.Kind != sandbox.HideDir && dest != m.Path && within(dest, m.Path) {
				t.Errorf("%s is mounted, then hidden by the cover of %s", dest, m.Path)
			}
		}
	}
	if !hidden {
		t.Fatal("the data folder, which the resource holds, is not hidden")
	}
	for _, want := range []string{in.JobDir, in.DataDir + "/claude-mod", in.DataDir + "/repos"} {
		if _, ok := mounted(plan)[want]; !ok {
			t.Errorf("%s is not mounted", want)
		}
	}
}

// A reviewer builds and tests in the author's checkout: its writes land in a
// throwaway layer over the checkout and its git folder.
func TestAThrowawayCheckoutIsOverlaid(t *testing.T) {
	t.Parallel()
	in := baseInput()
	fs := hostFS()
	fs["/var/home/me/Development/app"] = "dir"
	fs["/var/home/me/Development/app/.git"] = "dir"
	fs["/var/home/me/Development/app.feature"] = "dir"
	fs["/var/home/me/Development/app.feature/legato.yaml"] = "file"
	in.FS, in.WorkDir, in.GitCommonDir = fs, "/var/home/me/Development/app.feature", "/var/home/me/Development/app/.git"
	in.ConfigPath = "/var/home/me/Development/app.feature/legato.yaml"
	in.ReadOnlyCheckout, in.ThrowawayCheckout = true, true
	plan, err := BuildSandboxPlan(in)
	if err != nil {
		t.Fatal(err)
	}
	m := mounted(plan)
	for _, path := range []string{in.WorkDir, "/var/home/me/Development/app/.git"} {
		if m[path].Kind != sandbox.Overlay {
			t.Fatalf("%s = %+v, want overlaid", path, m[path])
		}
	}
	// What the sandbox must never see stays hidden beneath the layer.
	if m[in.ConfigPath].Kind != sandbox.Hide {
		t.Fatalf("Legato's configuration in the checkout = %+v, want hidden", m[in.ConfigPath])
	}
}

// /tmp and the home are the execution's own folders on disk, so what an
// agent writes there is not held in memory.
func TestTheSandboxsTmpAndHomeAreItsScratchFoldersOnDisk(t *testing.T) {
	t.Parallel()
	in := baseInput()
	in.ScratchDir = "/var/home/me/.local/share/legato/sandbox"
	plan, err := BuildSandboxPlan(in)
	if err != nil {
		t.Fatal(err)
	}
	m := mounted(plan)
	if m["/tmp"].Path != "/var/home/me/.local/share/legato/sandbox/ex-1/tmp" || m["/tmp"].Kind != sandbox.ReadWrite {
		t.Errorf("tmp = %+v", m["/tmp"])
	}
	if plan.Home != "/var/home/me" || plan.HomeSource != "/var/home/me/.local/share/legato/sandbox/ex-1/home" {
		t.Errorf("home %q from %q", plan.Home, plan.HomeSource)
	}
}

// Without a scratch folder named, the data folder's is used.
func TestTheScratchFoldersAreInTheDataFolderByDefault(t *testing.T) {
	t.Parallel()
	plan, err := BuildSandboxPlan(baseInput())
	if err != nil {
		t.Fatal(err)
	}
	if got := mounted(plan)["/tmp"].Path; got != "/var/home/me/.local/share/legato/sandbox/ex-1/tmp" {
		t.Errorf("tmp = %s", got)
	}
	if plan.HomeSource != "/var/home/me/.local/share/legato/sandbox/ex-1/home" {
		t.Errorf("home source = %s", plan.HomeSource)
	}
}

// A throwaway checkout's layer is in the scratch folder too, one per mount.
func TestAThrowawayCheckoutsLayerIsOnDisk(t *testing.T) {
	t.Parallel()
	in := baseInput()
	fs := hostFS()
	fs["/var/home/me/Development/app"] = "dir"
	fs["/var/home/me/Development/app/.git"] = "dir"
	fs["/var/home/me/Development/app.feature"] = "dir"
	in.FS, in.WorkDir, in.GitCommonDir = fs, "/var/home/me/Development/app.feature", "/var/home/me/Development/app/.git"
	in.ReadOnlyCheckout, in.ThrowawayCheckout = true, true
	plan, err := BuildSandboxPlan(in)
	if err != nil {
		t.Fatal(err)
	}
	m := mounted(plan)
	seen := map[string]bool{}
	for _, path := range []string{in.WorkDir, in.GitCommonDir} {
		o := m[path]
		if o.Kind != sandbox.Overlay || !strings.HasPrefix(o.Upper, "/var/home/me/.local/share/legato/sandbox/ex-1/overlay/") ||
			!strings.HasPrefix(o.Work, "/var/home/me/.local/share/legato/sandbox/ex-1/overlay/") || o.Upper == o.Work || seen[o.Upper] {
			t.Fatalf("%s = %+v", path, o)
		}
		seen[o.Upper] = true
	}
}

// A scratch folder set inside something the sandbox mounts holds every
// other execution's /tmp and home: it is covered, and a mount into it is
// refused.
func TestAScratchFolderInsideAMountIsHidden(t *testing.T) {
	t.Parallel()
	in := baseInput()
	fs := hostFS()
	fs["/opt"], fs["/opt/scratch"] = "dir", "dir"
	in.FS, in.ScratchDir = fs, "/opt/scratch"
	plan, err := BuildSandboxPlan(in)
	if err != nil {
		t.Fatal(err)
	}
	m := mounted(plan)
	if m["/opt"].Kind != sandbox.ReadOnly || m["/opt/scratch"].Kind != sandbox.HideDir {
		t.Fatalf("opt = %+v, scratch = %+v", m["/opt"], m["/opt/scratch"])
	}
	if m["/tmp"].Path != "/opt/scratch/ex-1/tmp" || plan.HomeSource != "/opt/scratch/ex-1/home" {
		t.Fatalf("tmp = %+v, home from %q", m["/tmp"], plan.HomeSource)
	}
	in.Extra = []SandboxPath{{Path: "/opt/scratch/ex-2", Access: "write"}}
	if _, err := BuildSandboxPlan(in); err == nil {
		t.Fatal("a mount inside the scratch folder was accepted")
	}
}

// A scratch folder that is itself something the sandbox mounts by default
// (a cache, /opt) is not mounted: through it every execution would see the
// others' /tmp and home.
func TestAScratchFolderThatIsADefaultMountIsNotMounted(t *testing.T) {
	t.Parallel()
	for _, root := range []string{"/var/home/me/.cache/go-build", "/opt"} {
		in := baseInput()
		fs := hostFS()
		fs["/opt"], fs["/var/home/me/.cache/go-build"] = "dir", "dir"
		fs[root+"/ex-2"] = "dir"
		in.FS, in.ScratchDir = fs, root
		plan, err := BuildSandboxPlan(in)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range plan.Mounts {
			if m.Kind != sandbox.Hide && m.Kind != sandbox.HideDir && m.Dest == "" && within(m.Path, root) {
				t.Errorf("scratch %s: %+v is mounted", root, m)
			}
		}
		if got := mounted(plan)["/tmp"].Path; got != root+"/ex-1/tmp" {
			t.Errorf("scratch %s: tmp = %s", root, got)
		}
	}
}

// The data folder's shared mounts (the repository cache, Legato's mod) are
// allowed inside the data folder, but not over the scratch folder: a
// scratch folder that is one of them, or inside one, is still private.
func TestAScratchFolderAtOrInsideASharedDataMountIsPrivate(t *testing.T) {
	t.Parallel()
	repos := "/var/home/me/.local/share/legato/repos"
	for _, root := range []string{repos, repos + "/scratch"} {
		in := baseInput()
		fs := hostFS()
		fs[repos], fs[root], fs[root+"/ex-2"] = "dir", "dir", "dir"
		in.FS, in.ScratchDir = fs, root
		plan, err := BuildSandboxPlan(in)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range plan.Mounts {
			if m.Kind != sandbox.Hide && m.Kind != sandbox.HideDir && m.Dest == "" && within(m.Path, root) {
				t.Errorf("scratch %s: %+v is mounted", root, m)
			}
		}
		if root != repos {
			if m := mounted(plan)[root]; m.Kind != sandbox.HideDir || mountIndex(plan, root) < mountIndex(plan, repos) {
				t.Errorf("scratch %s is not covered after the cache: %+v", root, m)
			}
		}
		// An ancestor of the data folder mounted too covers the data folder,
		// which puts the cache back inside it: the scratch cover stays on top.
		if root != repos {
			in.Extra = []SandboxPath{{Path: in.Home}}
			plan, err := BuildSandboxPlan(in)
			if err != nil {
				t.Fatal(err)
			}
			if mountIndex(plan, repos) < 0 || mountIndex(plan, root) < mountIndex(plan, repos) {
				t.Errorf("scratch %s with the home mounted: cover at %d, cache at %d", root, mountIndex(plan, root), mountIndex(plan, repos))
			}
		}
		// Another execution's folder cannot be given as a mount.
		in.Extra = []SandboxPath{{Path: root + "/ex-2", Access: "write"}}
		if _, err := BuildSandboxPlan(in); err == nil {
			t.Errorf("scratch %s: a mount of another execution's folder was accepted", root)
		}
	}
}

// A workflow step's scratch folder is in Legato's data folder, which the
// sandbox hides: the agent sees its own scratch folder and no other (LEG-530).
func TestTheSandboxSeesItsOwnWorkflowScratchFolderOnly(t *testing.T) {
	t.Parallel()
	in := debianInput()
	scratch := "/home/me/.local/share/legato/workflow-scratch/wa-1"
	in.WorkDir, in.JobDir = scratch, ""
	fs := debianFS()
	fs["/home/me/.local/share/legato/workflow-scratch"] = "dir"
	fs[scratch] = "dir"
	fs["/home/me/.local/share/legato/workflow-scratch/wa-2"] = "dir"
	in.FS = fs
	plan, err := BuildSandboxPlan(in)
	if err != nil {
		t.Fatal(err)
	}
	m, ok := mounted(plan)[scratch]
	if !ok || m.Kind != sandbox.ReadWrite {
		t.Fatalf("scratch folder mount = %+v, %v", m, ok)
	}
	if _, ok := mounted(plan)["/home/me/.local/share/legato/workflow-scratch/wa-2"]; ok {
		t.Fatal("another attempt's scratch folder is mounted")
	}

	in.WorkDir = "/home/me/.local/share/legato/workflow-scratch"
	if _, err := BuildSandboxPlan(in); err == nil {
		t.Fatal("the folder of every scratch folder was allowed as a working directory")
	}
}

// A pure trial's files fixture is a repository in Legato's data folder
// (LEG-926): the trial's agent sees its own, and neither another trial's
// nor any trial's knowledge root, which only the knowledge tools reach.
func TestTheSandboxSeesItsOwnEvalScratchFolderOnly(t *testing.T) {
	t.Parallel()
	in := debianInput()
	scratch := "/home/me/.local/share/legato/eval-scratch/et-1"
	in.WorkDir, in.JobDir = scratch, ""
	fs := debianFS()
	for _, dir := range []string{"/home/me/.local/share/legato/eval-scratch", scratch, "/home/me/.local/share/legato/eval-scratch/et-2",
		"/home/me/.local/share/legato/eval-knowledge", "/home/me/.local/share/legato/eval-knowledge/et-1"} {
		fs[dir] = "dir"
	}
	in.FS = fs
	plan, err := BuildSandboxPlan(in)
	if err != nil {
		t.Fatal(err)
	}
	m, ok := mounted(plan)[scratch]
	if !ok || m.Kind != sandbox.ReadWrite {
		t.Fatalf("scratch folder mount = %+v, %v", m, ok)
	}
	for _, other := range []string{"/home/me/.local/share/legato/eval-scratch/et-2", "/home/me/.local/share/legato/eval-knowledge/et-1"} {
		if _, ok := mounted(plan)[other]; ok {
			t.Fatalf("%s is mounted", other)
		}
	}
	in.WorkDir = "/home/me/.local/share/legato/eval-knowledge/et-1"
	if _, err := BuildSandboxPlan(in); err == nil {
		t.Fatal("a trial's knowledge root was allowed as a working directory")
	}
}

// The operator's own JIRA_API_TOKEN, inherited by the pane, never reaches
// the sandbox; a jira credential's placeholder of that name, which Legato
// sets for the session itself, does, with Legato's value whatever the pane
// holds by then.
func TestAVariableLegatoSetsForTheSessionIsNotUnsetAsAnInheritedSecret(t *testing.T) {
	plan, err := BuildSandboxPlan(baseInput())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(plan.Unsetenv, "JIRA_API_TOKEN") {
		t.Fatalf("the operator's JIRA_API_TOKEN is kept: %v", plan.Unsetenv)
	}

	in := baseInput()
	in.SessionEnv = map[string]string{"JIRA_API_TOKEN": "lgk_jira", "JIRA_EMAIL": "bot@example.com", "JIRA_BASE_URL": "http://127.0.0.1:7788/c/jira"}
	plan, err = BuildSandboxPlan(in)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(plan.Unsetenv, "JIRA_API_TOKEN") {
		t.Errorf("the session's JIRA_API_TOKEN is unset: %v", plan.Unsetenv)
	}
	if plan.Setenv["JIRA_API_TOKEN"] != "lgk_jira" {
		t.Errorf("JIRA_API_TOKEN is %q, not Legato's value", plan.Setenv["JIRA_API_TOKEN"])
	}
	for _, still := range []string{"GITHUB_TOKEN", "OP_SERVICE_ACCOUNT_TOKEN", "LEGATO_JIRA_TOKEN", "TMUX"} {
		if !slices.Contains(plan.Unsetenv, still) {
			t.Errorf("%s is no longer unset: %v", still, plan.Unsetenv)
		}
	}
}

// An agent that moves DOTNET_CLI_HOME moves NuGet's package cache with it,
// away from the shared one, unless NUGET_PACKAGES names it (LEG-653). The
// author and the reviewer get the same plan.
func TestNuGetPackagesIsPinnedToTheMountedCache(t *testing.T) {
	for name, in := range authorAndReviewerInputs() {
		t.Run(name, func(t *testing.T) {
			fs := hostFS()
			fs["/var/home/me/.nuget/packages"] = "dir"
			in.FS = fs
			plan, err := BuildSandboxPlan(in)
			if err != nil {
				t.Fatal(err)
			}
			if got := mounted(plan)["/var/home/me/.nuget/packages"]; got.Kind != sandbox.ReadWrite {
				t.Fatalf("the NuGet cache = %+v", got)
			}
			if got := plan.Setenv["NUGET_PACKAGES"]; got != "/var/home/me/.nuget/packages" {
				t.Fatalf("NUGET_PACKAGES = %q", got)
			}
		})
	}
}

func TestNuGetPackagesIsNotSetWithoutTheMountedCache(t *testing.T) {
	plan, err := BuildSandboxPlan(baseInput())
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := plan.Setenv["NUGET_PACKAGES"]; ok {
		t.Fatalf("NUGET_PACKAGES = %q with no cache on the host", got)
	}
	in := baseInput()
	fs := hostFS()
	fs["/var/home/me/.nuget/packages"] = "dir"
	in.FS = fs
	in.DefaultMounts = false
	plan, err = BuildSandboxPlan(in)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := plan.Setenv["NUGET_PACKAGES"]; ok {
		t.Fatalf("NUGET_PACKAGES = %q with the default mounts off", got)
	}
}

func TestDotnetIsQuietInEverySandbox(t *testing.T) {
	inputs := authorAndReviewerInputs()
	noDefaults := baseInput()
	noDefaults.DefaultMounts = false
	inputs["no default mounts"] = noDefaults
	for name, in := range inputs {
		t.Run(name, func(t *testing.T) {
			plan, err := BuildSandboxPlan(in)
			if err != nil {
				t.Fatal(err)
			}
			for _, v := range []string{"DOTNET_CLI_TELEMETRY_OPTOUT", "DOTNET_NOLOGO"} {
				if plan.Setenv[v] != "1" {
					t.Errorf("%s = %q", v, plan.Setenv[v])
				}
			}
		})
	}
}

// ~/.dotnet is the execution's own, in its writable home: the host's, which
// can hold global tools the host runs, is never mounted over it.
func TestDotnetsHomeIsTheSandboxsOwnAndWritable(t *testing.T) {
	t.Parallel()
	for name, in := range authorAndReviewerInputs() {
		t.Run(name, func(t *testing.T) {
			fs := hostFS()
			fs["/var/home/me/.dotnet"] = "dir"
			fs["/var/home/me/.dotnet/tools"] = "dir"
			in.FS = fs
			plan, err := BuildSandboxPlan(in)
			if err != nil {
				t.Fatal(err)
			}
			if plan.HomeSource != "/var/home/me/.local/share/legato/sandbox/ex-1/home" {
				t.Fatalf("home source = %s", plan.HomeSource)
			}
			for _, m := range plan.Mounts {
				for _, p := range []string{m.Path, m.Dest} {
					if p != "" && within(p, "/var/home/me/.dotnet") {
						t.Errorf("the host's ~/.dotnet is mounted: %+v", m)
					}
				}
			}
		})
	}
}

func authorAndReviewerInputs() map[string]SandboxPlanInput {
	reviewer := baseInput()
	reviewer.ReadOnlyCheckout = true
	reviewer.ThrowawayCheckout = true
	return map[string]SandboxPlanInput{"author": baseInput(), "reviewer": reviewer}
}

// The repository's CodeEval hooks look for the shared install (LEG-707):
// its folder holds the version `current` links to, so mounting the folder
// shows both, read-only like the other tools.
func TestTheSandboxSeesTheSharedCodeEvalInstall(t *testing.T) {
	t.Parallel()
	in := baseInput()
	fs := hostFS()
	fs["/var/home/me/.local/share/codeeval"] = "dir"
	in.FS = fs
	plan, err := BuildSandboxPlan(in)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := mounted(plan)["/var/home/me/.local/share/codeeval"]; !ok || got.Kind != sandbox.ReadOnly {
		t.Errorf("~/.local/share/codeeval: %+v, want it read-only", got)
	}
}

func TestAnActionsSandboxSeesItsWorkTreeAndItsRepositorysCacheOnly(t *testing.T) {
	t.Parallel()
	in := baseInput()
	fs := hostFS()
	data := in.DataDir
	clone, cache := data+"/jobs/ex-1/widget", data+"/repos/o/widget.git"
	for _, path := range []string{data + "/repos", cache, data + "/repos/o/other.git", data + "/chimera-mod", clone + "/.git"} {
		fs[path] = "dir"
	}
	in.FS, in.AgentKind, in.BrokerSocket, in.BinaryPath, in.DefaultMounts = fs, "", "", "", false
	in.Action, in.ReadOnlyCheckout, in.WorkDir, in.JobDir, in.GitCommonDir, in.RepoCache = true, true, clone, clone, clone+"/.git", cache
	plan, err := BuildSandboxPlan(in)
	if err != nil {
		t.Fatal(err)
	}
	if !plan.NoNetwork {
		t.Error("it has a network")
	}
	m := mounted(plan)
	for _, path := range []string{clone, cache} {
		if got, ok := m[path]; !ok || got.Kind != sandbox.ReadOnly {
			t.Errorf("%s: %+v", path, got)
		}
	}
	for path, mount := range m {
		if strings.HasPrefix(path, "/var/home/me") && path != clone && path != cache {
			t.Errorf("it sees %s: %+v", path, mount)
		}
		if mount.Kind == sandbox.ReadWrite && path != "/tmp" {
			t.Errorf("it can write %s", path)
		}
	}
}
