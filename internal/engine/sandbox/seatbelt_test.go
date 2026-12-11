package sandbox

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// seatbeltFixture is a host with a home, a scratch folder and a work folder,
// every path where it really is.
type seatbeltFixture struct {
	root, home, scratchHome, tmp, work, secret string
}

func newSeatbeltFixture(t *testing.T) seatbeltFixture {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := seatbeltFixture{
		root:        root,
		home:        filepath.Join(root, "home"),
		scratchHome: filepath.Join(root, "scratch", "x1", "home"),
		tmp:         filepath.Join(root, "scratch", "x1", "tmp"),
		work:        filepath.Join(root, "home", "work"),
		secret:      filepath.Join(root, "home", ".ssh"),
	}
	for _, dir := range []string{f.scratchHome, f.tmp, f.work, f.secret, filepath.Join(f.home, ".claude", "skills", "mine")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

func (f seatbeltFixture) plan() Plan {
	return Plan{
		Home: f.home, HomeSource: f.scratchHome, Chdir: f.work,
		Setenv:   map[string]string{"TMPDIR": "/tmp", "LEGATO_SANDBOXED": "1"},
		Unsetenv: []string{"GITHUB_TOKEN"},
		Mounts: []Mount{
			{Kind: ReadWrite, Path: f.tmp, Dest: "/tmp"},
			{Kind: ReadWrite, Path: f.work},
			{Kind: ReadWrite, Path: filepath.Join(f.home, ".claude")},
			{Kind: ReadOnly, Path: filepath.Join(f.home, ".claude", "skills", "mine")},
			{Kind: Hide, Path: filepath.Join(f.work, ".env")},
		},
		Forbidden: []string{f.secret, filepath.Join(f.root, "scratch")},
	}
}

func TestSeatbeltWrapRunsTheCommandInItsProfile(t *testing.T) {
	t.Parallel()
	f := newSeatbeltFixture(t)
	args, err := Seatbelt{}.Wrap(f.plan(), []string{"claude", "--resume", "x"})
	if err != nil {
		t.Fatal(err)
	}
	if args[0] != "/usr/bin/sandbox-exec" || args[1] != "-p" {
		t.Fatalf("not sandbox-exec with an inline profile: %q", args[:2])
	}
	if got := args[len(args)-4:]; strings.Join(got, " ") != "-- claude --resume x" {
		t.Fatalf("the command does not follow --: %q", got)
	}
	joined := strings.Join(args[3:], "\x00")
	for _, want := range []string{"-u\x00GITHUB_TOKEN", "HOME=" + f.scratchHome, "TMPDIR=" + f.tmp + "/", "xcrun_db=" + f.tmp + "/xcrun_db", "LEGATO_SANDBOXED=1", "\x00" + f.work + "\x00--"} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %q in %q", want, args[3:])
		}
	}
	if strings.Contains(joined+"\x00", "TMPDIR=/tmp\x00") || strings.Contains(joined+"\x00", "TMPDIR=/tmp/\x00") {
		t.Error("TMPDIR is still /tmp, which the sandbox cannot write")
	}
}

// Claude Code makes its shell's folder under CLAUDE_CODE_TMPDIR, else under
// /tmp whatever TMPDIR says, and /tmp is read-only under Seatbelt.
func TestSeatbeltPointsClaudeCodesTempFolderAtTheExecutionsOwn(t *testing.T) {
	t.Parallel()
	f := newSeatbeltFixture(t)
	args, err := Seatbelt{}.Wrap(f.plan(), []string{"claude"})
	if err != nil {
		t.Fatal(err)
	}
	if joined := strings.Join(args[3:], "\x00"); !strings.Contains(joined, "\x00CLAUDE_CODE_TMPDIR="+f.tmp+"\x00") {
		t.Fatalf("CLAUDE_CODE_TMPDIR is not the execution's own /tmp in %q", args[3:])
	}

	// The plan names /tmp, as it does for bwrap; here /tmp is read-only.
	plan := f.plan()
	plan.Setenv["CLAUDE_CODE_TMPDIR"] = "/tmp"
	args, err = Seatbelt{}.Wrap(plan, []string{"claude"})
	if err != nil {
		t.Fatal(err)
	}
	if joined := strings.Join(args[3:], "\x00"); !strings.Contains(joined, "\x00CLAUDE_CODE_TMPDIR="+f.tmp+"\x00") {
		t.Fatalf("CLAUDE_CODE_TMPDIR=/tmp from the plan was kept in %q", args[3:])
	}
}

func TestSeatbeltProfileDeniesFirstThenAllowsTheMountsThenHides(t *testing.T) {
	t.Parallel()
	f := newSeatbeltFixture(t)
	profile := Seatbelt{}.profile(Seatbelt{}.layout(f.plan()))
	order := []string{
		`(deny file-write*)`,
		`(deny file-read-data file-read-xattr file-write* (subpath "/Users"))`,
		`(deny file-read-data file-read-xattr file-write* (subpath "` + f.secret + `"))`,
		`(deny mach-lookup (global-name "com.apple.SecurityServer")`,
		`(deny network-outbound (remote unix-socket))`,
		`(allow file-read-data file-read-xattr file-write* (subpath "` + f.scratchHome + `"))`,
		`(allow file-read-data file-read-xattr (subpath "` + f.tmp + `"))`,
		`(allow file-write* (subpath "` + f.work + `"))`,
		`(deny file-write* (subpath "` + filepath.Join(f.home, ".claude", "skills", "mine") + `"))`,
		`(deny file-read-data file-read-xattr file-write* (subpath "` + filepath.Join(f.work, ".env") + `"))`,
	}
	at := 0
	for _, want := range order {
		i := strings.Index(profile[at:], want)
		if i < 0 {
			t.Fatalf("%q missing or out of order in:\n%s", want, profile)
		}
		at += i + len(want)
	}
}

func TestSeatbeltProfileEscapesPaths(t *testing.T) {
	t.Parallel()
	if got := sbplString(`/a "b"\c`); got != `"/a \"b\"\\c"` {
		t.Fatalf("got %s", got)
	}
}

func TestSeatbeltLinksTheHomesMountsIntoTheScratchHome(t *testing.T) {
	t.Parallel()
	f := newSeatbeltFixture(t)
	if _, err := (Seatbelt{}).Wrap(f.plan(), []string{"true"}); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(f.scratchHome, ".claude")
	if target, err := os.Readlink(link); err != nil || target != filepath.Join(f.home, ".claude") {
		t.Fatalf("~/.claude in the scratch home: %q, %v", target, err)
	}
	// Inside a linked folder: the real tree already holds it.
	if _, err := os.Lstat(filepath.Join(f.scratchHome, ".claude", "skills", "mine")); err != nil {
		t.Fatalf("a mount inside a linked folder should be reached through the link: %v", err)
	}
	if target, _ := os.Readlink(filepath.Join(f.scratchHome, "work")); target != f.work {
		t.Fatalf("the work folder in the scratch home leads to %q", target)
	}
	if _, err := os.Lstat(filepath.Join(f.scratchHome, ".ssh")); !os.IsNotExist(err) {
		t.Fatalf("a folder not mounted must not be in the scratch home: %v", err)
	}
}

func TestSeatbeltRefusesAPlanWithoutAScratchHome(t *testing.T) {
	t.Parallel()
	f := newSeatbeltFixture(t)
	plan := f.plan()
	plan.HomeSource = ""
	if _, err := (Seatbelt{}).Wrap(plan, []string{"true"}); err == nil {
		t.Fatal("a home in memory cannot be made by Seatbelt")
	}
}

func TestSeatbeltMountOverAPlaceholderBecomesALink(t *testing.T) {
	t.Parallel()
	f := newSeatbeltFixture(t)
	real := filepath.Join(f.root, "bin", "gh")
	placeholder := filepath.Join(f.root, "runtime", "gh-real")
	for _, p := range []string{real, placeholder} {
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(real, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(placeholder, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	wrapper := filepath.Join(f.root, "wrappers", "gh")
	if err := os.MkdirAll(filepath.Dir(wrapper), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(wrapper, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	plan := f.plan()
	plan.Mounts = append(plan.Mounts,
		Mount{Kind: ReadOnly, Path: real, Dest: placeholder},
		Mount{Kind: ReadOnly, Path: wrapper, Dest: real})
	args, err := Seatbelt{}.Wrap(plan, []string{"true"})
	if err != nil {
		t.Fatal(err)
	}
	if target, err := os.Readlink(placeholder); err != nil || target != real {
		t.Fatalf("the placeholder should lead to the real command: %q, %v", target, err)
	}
	shim := filepath.Join(f.scratchHome, seatbeltShimDir, "gh")
	if target, err := os.Readlink(shim); err != nil || target != wrapper {
		t.Fatalf("the wrapper should be first on PATH as gh: %q, %v", target, err)
	}
	if !strings.Contains(strings.Join(args, " "), filepath.Join(f.scratchHome, seatbeltShimDir)) {
		t.Fatal("the shim folder is not put first on PATH")
	}
	if b, _ := os.ReadFile(real); string(b) != "#!/bin/sh\n" {
		t.Fatal("the real command was changed")
	}
}

func TestSeatbeltSSHReadsTheCopiedConfiguration(t *testing.T) {
	t.Parallel()
	f := newSeatbeltFixture(t)
	copied := filepath.Join(f.root, "runtime", "ssh", "ssh_config")
	if err := os.MkdirAll(filepath.Dir(copied), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(copied, []byte("UserKnownHostsFile /x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	plan := f.plan()
	plan.Mounts = append(plan.Mounts, Mount{Kind: ReadOnly, Path: copied, Dest: "/etc/ssh/ssh_config"})
	args, err := Seatbelt{}.Wrap(plan, []string{"true"})
	if err != nil {
		t.Fatal(err)
	}
	script, err := os.ReadFile(filepath.Join(f.scratchHome, seatbeltShimDir, "ssh"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(script), "-F "+shellQuoteWord(copied)) {
		t.Fatalf("ssh does not read the copy: %s", script)
	}
	if !strings.Contains(strings.Join(args, "\x00"), "GIT_SSH_COMMAND=") {
		t.Fatal("git is not sent to the copy")
	}
}

func TestSeatbeltAgentViewIsThePathsTheAgentUses(t *testing.T) {
	t.Parallel()
	f := newSeatbeltFixture(t)
	plan := f.plan()
	upper := filepath.Join(f.root, "scratch", "x1", "overlay", "0", "upper")
	plan.Mounts = append(plan.Mounts, Mount{Kind: Overlay, Path: f.work, Upper: upper, Work: upper + "-work"})
	view := Seatbelt{}.AgentView(plan)
	if view.Home != "" || view.HomeSource != "" {
		t.Fatal("the agent's home is a real folder, not one mounted over another")
	}
	has := func(kind Kind, path string) bool {
		for _, m := range view.Mounts {
			if m.Kind == kind && m.Path == path && m.Dest == "" {
				return true
			}
		}
		return false
	}
	if !has(ReadWrite, f.scratchHome) || !has(ReadWrite, f.tmp) || !has(ReadWrite, filepath.Join(upper, "tree")) {
		t.Fatalf("view: %+v", view.Mounts)
	}
	if view.Chdir != filepath.Join(upper, "tree") {
		t.Fatalf("the agent works in the clone, not %q", view.Chdir)
	}
}

func TestSeatbeltArgsFileRunsTheOptionsFromAPrivateFile(t *testing.T) {
	t.Parallel()
	f := newSeatbeltFixture(t)
	args, err := Seatbelt{}.Wrap(f.plan(), []string{"true"})
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(f.root, "runtime", "x1", "seatbelt.args")
	line, err := Seatbelt{}.ArgsFileCommand(args[:len(args)-1], file)
	if err != nil {
		t.Fatal(err)
	}
	if line != "/bin/sh "+shellQuoteWord(file) {
		t.Fatalf("line %q", line)
	}
	info, err := os.Stat(file)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("the file holds the session's variables and must be private: %v %v", info, err)
	}
	body, _ := os.ReadFile(file)
	if !strings.HasSuffix(strings.TrimSpace(string(body)), `'--' "$@"`) {
		t.Fatalf("the command is not passed on after --: %s", body)
	}
}
