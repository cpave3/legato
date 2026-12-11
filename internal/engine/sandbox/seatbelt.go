package sandbox

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

// Seatbelt is the macOS backend: sandbox-exec, with a profile made from the
// plan. Seatbelt allows or refuses real paths; it cannot put one folder in
// the place of another, so the plan's view is made of real paths:
//
//   - The home is the plan's HomeSource, which HOME names, and each mount
//     inside the real home is a link there to its real path. A folder of
//     the real home that is not mounted is not in it.
//   - The mount at /tmp is TMPDIR (and CLAUDE_CODE_TMPDIR, since Claude
//     Code ignores TMPDIR); /tmp itself is read-only.
//   - A mount over a path that is not there, or over an empty placeholder,
//     is a link there. One over a real command is a link of that name in a
//     folder put first on PATH; one over ssh's configuration, an ssh that
//     reads the copy (and GIT_SSH_COMMAND).
//   - An Overlay is an APFS clone of its path in its upper folder, which
//     the agent works in; the path itself is read-only.
//   - Reads are allowed, except under /Users, the per-user temporary
//     folders, /Volumes and the plan's Forbidden paths; then each mount is
//     allowed again, then Hide and HideDir refuse what they cover.
//   - Writes only to the home, the mounts that are read-write and the
//     terminals. Unix sockets only in the mounts, and the system's DNS. The
//     keychain's services are refused.
//
// It is weaker than bwrap: no PID namespace, so a process that leaves its
// session outlives the agent and the agent can read the arguments and
// environment of the person's other processes; a command put first on PATH
// can still be run by its full path.
type Seatbelt struct {
	// Path is sandbox-exec; /usr/bin/sandbox-exec when empty.
	Path string
	// GOOS is the system Available checks; runtime.GOOS when empty.
	GOOS string
}

const sandboxExec = "/usr/bin/sandbox-exec"

// seatbeltShimDir is the folder, in the scratch home, of the commands put
// first on PATH.
const seatbeltShimDir = ".legato-sandbox/bin"

// keychainServices are the Mach services a process reaches the keychain
// through; refusing its files alone leaves them open.
var keychainServices = []string{"com.apple.SecurityServer", "com.apple.securityd.xpc", "com.apple.security.agent", "com.apple.security.keychain-circle-notification"}

// seatbeltHidden are host folders no sandbox reads unless a mount gives a
// path in them: the people's homes, the per-user temporary and cache
// folders (Legato's own sockets among them), other disks, and the system
// keychains.
var seatbeltHidden = []string{"/Users", "/private/var/folders", "/Volumes", "/Library/Keychains", "/private/var/root"}

func (s Seatbelt) Name() string { return "seatbelt" }

func (s Seatbelt) binary() string {
	if s.Path != "" {
		return s.Path
	}
	return sandboxExec
}

func (s Seatbelt) Available() error {
	goos := s.GOOS
	if goos == "" {
		goos = runtime.GOOS
	}
	if goos != "darwin" {
		return fmt.Errorf("the seatbelt sandbox is macOS's sandbox-exec, and this is %s: use agents.sandbox.backend bwrap, or auto", goos)
	}
	if _, err := os.Stat(s.binary()); err != nil {
		return fmt.Errorf("sandbox-exec is not at %s, and Legato's macOS sandbox needs it: turn agents.sandbox.enabled off", s.binary())
	}
	return nil
}

// SupportsOverlay: a throwaway checkout is an APFS clone.
func (Seatbelt) SupportsOverlay() bool { return true }

// HidesKeychain: the keychain's services are refused.
func (Seatbelt) HidesKeychain() bool { return true }

// seatbeltLink is a link to make on the host: at, leading to target.
type seatbeltLink struct{ at, target string }

// seatbeltCover is a mount over a host path, made at Wrap from what is there.
type seatbeltCover struct{ dest, path string }

// seatbeltClone is a throwaway copy of src at dst.
type seatbeltClone struct{ src, dst string }

// seatbeltRead is what a denial of reading refuses and a mount allows again.
// Seatbelt lets a rule naming an operation outrank one naming its wildcard
// (file-read*) whatever their order, so both name the same operations;
// metadata stays readable everywhere, as tools walk up through folders
// they cannot list (git looking for its repository).
const seatbeltRead = "file-read-data file-read-xattr"

// seatbeltRule is one line of the profile.
type seatbeltRule struct {
	allow bool
	what  string // the operations
	path  string
}

// seatbeltLayout is what a plan becomes: the profile's rules, the host
// paths to make, and the environment.
type seatbeltLayout struct {
	home, homeSource string
	tmp              string
	chdir            string
	links            []seatbeltLink
	covers           []seatbeltCover
	clones           []seatbeltClone
	grants           []seatbeltRule // after the denials, in the plan's order
	hides            []string       // last
	forbidden        []string
	noNetwork        bool
}

// canonical is path as the kernel names it, which Seatbelt matches: links
// resolved (/tmp is /private/tmp), the part that does not exist yet kept.
func canonical(path string) string {
	path = filepath.Clean(path)
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	dir := filepath.Dir(path)
	if dir == path {
		return path
	}
	return filepath.Join(canonical(dir), filepath.Base(path))
}

func within(path, dir string) bool {
	return path == dir || strings.HasPrefix(path, dir+string(filepath.Separator))
}

// layout reads a plan, making nothing.
func (s Seatbelt) layout(plan Plan) seatbeltLayout {
	l := seatbeltLayout{noNetwork: plan.NoNetwork}
	if plan.Home != "" {
		l.home = canonical(plan.Home)
	}
	if plan.HomeSource != "" {
		l.homeSource = canonical(plan.HomeSource)
	}
	for _, f := range plan.Forbidden {
		l.forbidden = append(l.forbidden, canonical(f))
	}
	grant := func(path string, write bool) {
		path = canonical(path)
		l.grants = append(l.grants, seatbeltRule{allow: true, what: seatbeltRead, path: path})
		if write {
			l.grants = append(l.grants, seatbeltRule{allow: true, what: "file-write*", path: path})
		} else {
			l.grants = append(l.grants, seatbeltRule{what: "file-write*", path: path})
		}
	}
	// place makes dest, as the agent names it, lead to target.
	place := func(dest, target string) {
		dest, target = canonical(dest), canonical(target)
		switch {
		case l.home != "" && within(dest, l.home):
			rel, _ := filepath.Rel(l.home, dest)
			if rel == "." {
				return
			}
			l.links = append(l.links, seatbeltLink{at: filepath.Join(l.homeSource, rel), target: target})
		case dest == "/private/tmp" || dest == "/tmp":
			l.tmp = target
		case dest != target:
			l.covers = append(l.covers, seatbeltCover{dest: dest, path: target})
			// The link itself is read on the way to its target.
			l.grants = append(l.grants, seatbeltRule{allow: true, what: seatbeltRead, path: dest})
		}
	}
	for _, m := range plan.Mounts {
		dest := m.Dest
		if dest == "" {
			dest = m.Path
		}
		if m.Optional {
			if _, err := os.Stat(m.Path); err != nil {
				continue
			}
		}
		switch m.Kind {
		case ReadOnly, ReadWrite:
			grant(m.Path, m.Kind == ReadWrite)
			place(dest, m.Path)
		case Symlink:
			// A link outside the home is the host's own, already there.
			if d := canonical(dest); l.home != "" && within(d, l.home) && d != l.home {
				rel, _ := filepath.Rel(l.home, d)
				l.links = append(l.links, seatbeltLink{at: filepath.Join(l.homeSource, rel), target: m.Target})
			}
		case Hide, HideDir:
			l.hides = append(l.hides, canonical(dest))
		case Overlay:
			grant(m.Path, false)
			if m.Upper == "" {
				place(dest, m.Path)
				continue
			}
			clone := filepath.Join(canonical(m.Upper), "tree")
			grant(clone, true)
			l.clones = append(l.clones, seatbeltClone{src: canonical(m.Path), dst: clone})
			place(dest, clone)
		}
	}
	if plan.Chdir != "" {
		l.chdir = l.cloned(canonical(plan.Chdir))
	}
	return l
}

// cloned is path in the clone that holds it, or path.
func (l seatbeltLayout) cloned(path string) string {
	for _, c := range l.clones {
		if within(path, c.src) {
			rel, _ := filepath.Rel(c.src, path)
			return filepath.Join(c.dst, rel)
		}
	}
	return path
}

// sbplString quotes s for a profile.
func sbplString(s string) string {
	return `"` + strings.ReplaceAll(strings.ReplaceAll(s, `\`, `\\`), `"`, `\"`) + `"`
}

// profile is the sandbox's SBPL. Seatbelt applies the last rule that
// matches, so the denials come first, then the mounts, then the covers.
func (s Seatbelt) profile(l seatbeltLayout) string {
	var b strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	deny := seatbeltRead + " file-write*"
	line("(version 1)")
	line("(allow default)")
	line("(deny file-write*)")
	line(`(allow file-write* (literal "/dev/null") (literal "/dev/zero") (literal "/dev/dtracehelper") (regex #"^/dev/tty") (literal "/dev/ptmx") (regex #"^/dev/fd/"))`)
	for _, p := range seatbeltHidden {
		line("(deny %s (subpath %s))", deny, sbplString(p))
	}
	if l.home != "" {
		// Wherever the home is: only its mounts are seen.
		line("(deny %s (subpath %s))", deny, sbplString(l.home))
	}
	for _, p := range l.forbidden {
		line("(deny %s (subpath %s))", deny, sbplString(p))
	}
	services := make([]string, len(keychainServices))
	for i, name := range keychainServices {
		services[i] = "(global-name " + sbplString(name) + ")"
	}
	line("(deny mach-lookup %s)", strings.Join(services, " "))
	if l.noNetwork {
		line("(deny network*)")
	} else {
		line("(deny network-outbound (remote unix-socket))")
		line(`(allow network-outbound (remote unix-socket (literal "/private/var/run/mDNSResponder")))`)
	}
	if l.homeSource != "" {
		line("(allow %s file-write* (subpath %s))", seatbeltRead, sbplString(l.homeSource))
	}
	for _, g := range l.grants {
		verb := "deny"
		if g.allow {
			verb = "allow"
		}
		line("(%s %s (subpath %s))", verb, g.what, sbplString(g.path))
		if g.allow && g.what == seatbeltRead {
			line("(allow network-outbound (remote unix-socket (subpath %s)))", sbplString(g.path))
		}
	}
	for _, p := range l.hides {
		line("(deny %s (subpath %s))", deny, sbplString(p))
		line("(deny network-outbound (remote unix-socket (subpath %s)))", sbplString(p))
	}
	return b.String()
}

// make puts on the host what the layout needs: the home's links, the
// covers, the clones. It returns the commands to put first on PATH, as a
// folder, and the ssh configuration git is sent to; a clone that cannot be
// made (not APFS) leaves its path read-only, the checkout as it is.
func (s Seatbelt) make(l *seatbeltLayout) (shims, sshConfig string, err error) {
	links := append([]seatbeltLink{}, l.links...)
	sort.SliceStable(links, func(i, j int) bool {
		return strings.Count(links[i].at, "/") < strings.Count(links[j].at, "/")
	})
	for _, link := range links {
		if err := makeLink(l.homeSource, link); err != nil {
			return "", "", err
		}
	}
	shimDir := filepath.Join(l.homeSource, seatbeltShimDir)
	for _, c := range l.covers {
		made, err := cover(shimDir, c)
		if err != nil {
			return "", "", err
		}
		switch made {
		case coveredByShim:
			shims = shimDir
		case coveredBySSH:
			shims, sshConfig = shimDir, c.path
		}
	}
	var kept []seatbeltClone
	for _, c := range l.clones {
		if _, err := os.Lstat(c.dst); err == nil {
			kept = append(kept, c)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(c.dst), 0o700); err != nil {
			return "", "", err
		}
		if err := cloneTree(c.src, c.dst); err != nil {
			// Read-only, as a backend without overlays shows it.
			l.grants = append(l.grants, seatbeltRule{what: "file-write*", path: c.dst})
			continue
		}
		kept = append(kept, c)
	}
	l.clones = kept
	if l.chdir != "" {
		l.chdir = l.cloned(l.chdir)
	}
	for _, c := range l.clones {
		if err := repointGitFile(c, l.clones); err != nil {
			return "", "", err
		}
	}
	return shims, sshConfig, nil
}

// How a cover was made.
const (
	coveredByLink = iota
	coveredByShim
	coveredBySSH
	coveredNot
)

// cover makes dest lead to path where it can: a link where nothing (or an
// empty placeholder) is; a command of that name first on PATH over a real
// command; an ssh that reads the copy over ssh's configuration. Any other
// file the host's programs read as they are (an ssh_config include) is
// shown at its own path only.
func cover(shimDir string, c seatbeltCover) (int, error) {
	info, err := os.Lstat(c.dest)
	switch {
	case errors.Is(err, os.ErrNotExist):
		if err := os.Symlink(c.path, c.dest); err != nil {
			return 0, fmt.Errorf("the sandbox's %s: %w", c.dest, err)
		}
		return coveredByLink, nil
	case err != nil:
		return 0, err
	case info.Mode()&os.ModeSymlink != 0:
		if target, _ := os.Readlink(c.dest); target == c.path {
			return coveredByLink, nil // made by an earlier start
		}
		// The host's own link, to a command (Homebrew's bin): covered as
		// the command is.
		if real, err := os.Stat(c.dest); err == nil && real.Mode().IsRegular() && real.Mode()&0o111 != 0 {
			return coveredByShim, shim(shimDir, c)
		}
		return coveredNot, nil
	case info.Mode().IsRegular() && info.Size() == 0:
		if err := os.Remove(c.dest); err != nil {
			return 0, err
		}
		if err := os.Symlink(c.path, c.dest); err != nil {
			return 0, fmt.Errorf("the sandbox's %s: %w", c.dest, err)
		}
		return coveredByLink, nil
	case filepath.Base(c.dest) == "ssh_config" && (filepath.Dir(c.dest) == "/private/etc/ssh" || filepath.Dir(c.dest) == "/etc/ssh"):
		// ssh reads the system's file whoever owns it here; the copy names
		// the hosts Legato's SSH agent knows.
		if err := os.MkdirAll(shimDir, 0o700); err != nil {
			return 0, err
		}
		script := "#!/bin/sh\nexec /usr/bin/ssh -F " + shellQuoteWord(c.path) + " \"$@\"\n"
		return coveredBySSH, os.WriteFile(filepath.Join(shimDir, "ssh"), []byte(script), 0o700)
	case info.Mode().IsRegular() && info.Mode()&0o111 != 0:
		return coveredByShim, shim(shimDir, c)
	}
	return coveredNot, nil
}

// makeLink makes one link of the home, unless a folder above it is already
// a link: the host's tree there holds it.
func makeLink(home string, link seatbeltLink) error {
	for dir := filepath.Dir(link.at); within(dir, home) && dir != home; dir = filepath.Dir(dir) {
		if info, err := os.Lstat(dir); err == nil && info.Mode()&os.ModeSymlink != 0 {
			return nil
		}
	}
	if info, err := os.Lstat(link.at); err == nil {
		if info.Mode()&os.ModeSymlink == 0 {
			return nil // what an earlier start of this execution left
		}
		if target, _ := os.Readlink(link.at); target == link.target {
			return nil
		}
		if err := os.Remove(link.at); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(filepath.Dir(link.at), 0o700); err != nil {
		return err
	}
	return os.Symlink(link.target, link.at)
}

// shim puts c's path first on PATH under the name of the command it covers.
func shim(dir string, c seatbeltCover) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	at := filepath.Join(dir, filepath.Base(c.dest))
	_ = os.Remove(at)
	return os.Symlink(c.path, at)
}

// repointGitFile makes a cloned worktree's .git lead to the clone of its
// git folder, when that was cloned too, so commits stay in the throwaway.
func repointGitFile(c seatbeltClone, clones []seatbeltClone) error {
	file := filepath.Join(c.dst, ".git")
	info, err := os.Lstat(file)
	if err != nil || !info.Mode().IsRegular() {
		return nil
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	gitdir, ok := strings.CutPrefix(strings.TrimSpace(string(data)), "gitdir: ")
	if !ok || !filepath.IsAbs(gitdir) {
		return nil
	}
	moved := seatbeltLayout{clones: clones}.cloned(canonical(gitdir))
	if moved == canonical(gitdir) {
		return nil
	}
	return os.WriteFile(file, []byte("gitdir: "+moved+"\n"), info.Mode().Perm())
}

// seatbeltRunner starts the command in its folder, after the commands put
// first on PATH: sandbox-exec has no --chdir, and env cannot extend PATH.
const seatbeltRunner = `cd -- "$1" || exit 1; shift; [ "$1" = -- ] && shift; if [ -n "$LEGATO_SANDBOX_PATH_FIRST" ]; then PATH="$LEGATO_SANDBOX_PATH_FIRST:$PATH"; export PATH; fi; unset LEGATO_SANDBOX_PATH_FIRST; exec "$@"`

func (s Seatbelt) Wrap(plan Plan, command []string) ([]string, error) {
	if len(command) == 0 {
		return nil, errors.New("no command to run in the sandbox")
	}
	if plan.Home != "" && plan.HomeSource == "" {
		return nil, errors.New("the seatbelt sandbox needs a scratch folder for the agent's home (agents.sandbox.scratch_dir)")
	}
	for _, p := range []string{plan.Home, plan.HomeSource, plan.Chdir} {
		if p != "" && !filepath.IsAbs(p) {
			return nil, fmt.Errorf("%q is not an absolute path", p)
		}
	}
	for _, m := range plan.Mounts {
		if !filepath.IsAbs(m.Path) || (m.Dest != "" && !filepath.IsAbs(m.Dest)) {
			return nil, fmt.Errorf("mount %q is not an absolute path", m.Path)
		}
		if m.Kind == Symlink && m.Target == "" {
			return nil, fmt.Errorf("symlink %q has no target", m.Path)
		}
	}
	l := s.layout(plan)
	shims, sshConfig, err := s.make(&l)
	if err != nil {
		return nil, err
	}
	env := map[string]string{}
	for k, v := range plan.Setenv {
		env[k] = v
	}
	if l.homeSource != "" {
		env["HOME"] = l.homeSource
	}
	if l.tmp != "" {
		env["TMPDIR"] = l.tmp + "/"
	} else if l.homeSource != "" {
		tmp := filepath.Join(l.homeSource, ".tmp")
		if err := os.MkdirAll(tmp, 0o700); err != nil {
			return nil, err
		}
		env["TMPDIR"] = tmp + "/"
	}
	if _, set := env["xcrun_db"]; !set && env["TMPDIR"] != "" {
		// Apple's command shims (/usr/bin/git) cache where xcrun finds its
		// tools in the per-user temporary folder, which the host's xcrun
		// trusts: the sandbox keeps a cache of its own.
		env["xcrun_db"] = filepath.Join(env["TMPDIR"], "xcrun_db")
	}
	if env["TMPDIR"] != "" {
		// Claude Code makes its shell's folder, claude-<uid>/<project>, in
		// CLAUDE_CODE_TMPDIR, else in /tmp whatever TMPDIR says; /tmp is
		// read-only here, so every Bash call would fail before it ran. The
		// plan's /tmp is the mount TMPDIR names, as TMPDIR's own is.
		env["CLAUDE_CODE_TMPDIR"] = strings.TrimSuffix(env["TMPDIR"], "/")
	}
	if shims != "" {
		env["LEGATO_SANDBOX_PATH_FIRST"] = shims
	}
	if sshConfig != "" {
		env["GIT_SSH_COMMAND"] = "/usr/bin/ssh -F " + shellQuoteWord(sshConfig)
	}
	args := []string{s.binary(), "-p", s.profile(l), "/usr/bin/env"}
	for _, k := range plan.Unsetenv {
		if _, set := env[k]; !set {
			args = append(args, "-u", k)
		}
	}
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if strings.ContainsRune(k, '=') {
			return nil, fmt.Errorf("variable %q has = in its name", k)
		}
		args = append(args, k+"="+env[k])
	}
	chdir := l.chdir
	if chdir == "" {
		chdir = "."
	}
	args = append(args, "/bin/sh", "-c", seatbeltRunner, "sh", chdir, "--")
	return append(args, command...), nil
}

// ArgsFileCommand writes args to file as a shell script that runs them
// with the command given after it, and returns the line that runs it.
func (Seatbelt) ArgsFileCommand(args []string, file string) (string, error) {
	var b strings.Builder
	b.WriteString("#!/bin/sh\nexec")
	for _, a := range args {
		if strings.ContainsRune(a, 0) {
			return "", fmt.Errorf("sandbox option %q holds a NUL byte", a)
		}
		b.WriteString(" " + shellQuoteWord(a))
	}
	b.WriteString(" \"$@\"\n")
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return "", err
	}
	if err := os.WriteFile(file, []byte(b.String()), 0o600); err != nil {
		return "", err
	}
	return "/bin/sh " + shellQuoteWord(file), nil
}

// AgentView is the plan as the agent sees it: every path where it really
// is, the scratch home and TMPDIR as themselves, a throwaway checkout as its
// clone.
func (s Seatbelt) AgentView(plan Plan) Plan {
	l := s.layout(plan)
	view := Plan{Setenv: plan.Setenv, Unsetenv: plan.Unsetenv, NoNetwork: plan.NoNetwork, Forbidden: plan.Forbidden, Chdir: l.chdir}
	if l.homeSource != "" {
		view.Mounts = append(view.Mounts, Mount{Kind: ReadWrite, Path: l.homeSource})
	}
	for _, m := range plan.Mounts {
		dest := m.Dest
		if dest == "" {
			dest = m.Path
		}
		switch m.Kind {
		case ReadOnly, ReadWrite:
			view.Mounts = append(view.Mounts, Mount{Kind: m.Kind, Path: canonical(m.Path), Optional: m.Optional})
		case Overlay:
			view.Mounts = append(view.Mounts, Mount{Kind: ReadOnly, Path: canonical(m.Path)})
			if m.Upper != "" {
				view.Mounts = append(view.Mounts, Mount{Kind: ReadWrite, Path: filepath.Join(canonical(m.Upper), "tree")})
			}
		case Hide, HideDir:
			view.Mounts = append(view.Mounts, Mount{Kind: m.Kind, Path: canonical(dest)})
		}
	}
	return view
}

// shellQuoteWord quotes a word for sh.
func shellQuoteWord(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
