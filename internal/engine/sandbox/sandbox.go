// Package sandbox wraps a command so that it runs with a chosen view of the
// filesystem: bubblewrap, with the host's network (unless the plan has none)
// and user, in a fresh PID
// namespace that ends with the command's parent. What the view holds (the
// plan) is decided by the caller; this package only renders it.
package sandbox

import (
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Kind is how one path appears in the sandbox.
type Kind int

const (
	// ReadOnly binds a host path read-only.
	ReadOnly Kind = iota
	// ReadWrite binds a host path read-write.
	ReadWrite
	// Symlink makes Path a symbolic link to Target, as the host's root has
	// (/bin -> usr/bin).
	Symlink
	// Hide covers a file with an empty one.
	Hide
	// HideDir covers a folder with an empty one.
	HideDir
	// Overlay shows a host path read-only beneath a throwaway layer: what
	// is written there lands in the mount's Upper folder on the host, or in
	// memory without one, and never in the host path. It needs a bwrap with
	// overlays (SupportsOverlay).
	Overlay
	// RenderNode gives access to exactly one DRM render node.
	RenderNode
	// PrivateTmpfs creates an owner-only, per-launch runtime directory.
	PrivateTmpfs
)

// Mount is one path of the plan. A bind's host path and its path inside are
// the same unless Dest names another.
type Mount struct {
	Kind Kind
	Path string
	Dest string
	// Target is a Symlink's target.
	Target string
	// Optional skips a bind whose host path does not exist.
	Optional bool
	// Upper and Work are an Overlay's writable layer and overlayfs's work
	// folder, empty folders on one host filesystem. Without them the layer
	// is a tmpfs, held in memory.
	Upper, Work string
}

// Plan is what a sandbox sees, in order: a later mount covers an earlier one.
type Plan struct {
	// Home is the person's home folder; it starts empty and writable, and
	// only what Mounts bind into it is seen.
	Home string
	// HomeSource is the empty host folder the home is, so what is written
	// there lands on disk; a tmpfs, held in memory, when empty.
	HomeSource string
	Mounts     []Mount
	Setenv     map[string]string
	Unsetenv   []string
	Chdir      string
	// NoNetwork gives the sandbox a network namespace of its own with
	// nothing in it: no host network, no abstract sockets.
	NoNetwork bool
	// Forbidden are host paths the sandbox must never see. A backend that
	// shows only what Mounts give (bwrap) needs nothing more; one that
	// starts from the host's own files (Seatbelt) refuses them, before the
	// mounts that may sit inside them.
	Forbidden []string
}

// Backend builds a sandbox around a command.
type Backend interface {
	Name() string
	// Available says why the backend cannot be used, or nil.
	Available() error
	// Wrap returns the command line that runs command in a sandbox with plan.
	Wrap(plan Plan, command []string) ([]string, error)
}

// ArgsFiler is a backend whose options go in a private file rather than on
// the command line typed into a terminal (which cuts a line at 4096 bytes):
// ArgsFileCommand writes args, a Wrap result without its command, to file
// and returns the short line that runs them; the command follows it.
// Backends without it get bwrap's --args file.
type ArgsFiler interface {
	ArgsFileCommand(args []string, file string) (string, error)
}

// AgentViewer is a backend whose sandbox shows paths other than the plan's
// mounts say: AgentView is the plan as the agent sees it, for what must
// map the agent's paths to the host's (the Docker proxy).
type AgentViewer interface {
	AgentView(plan Plan) Plan
}

// KeychainHider is a backend that keeps the agent from the system's
// keychain, where an agent tool may keep its own login (Claude Code's on a
// Mac): the tool must then be given its login another way.
type KeychainHider interface {
	HidesKeychain() bool
}

var errNotFound = errors.New("not found")

// Bwrap is the bubblewrap backend.
type Bwrap struct {
	// Path is the bwrap binary; found on PATH when empty.
	Path string
	// LookPath finds it; exec.LookPath when nil.
	LookPath func(string) (string, error)
	// Help returns the binary's --help; running it when nil.
	Help func(binary string) (string, error)
}

// OverlaySupporter is a backend that may show a path beneath a throwaway
// layer (Overlay mounts).
type OverlaySupporter interface {
	SupportsOverlay() bool
}

// SupportsOverlay says whether this bwrap has overlays (--tmp-overlay,
// since bubblewrap 0.10.0), read from its --help.
func (b Bwrap) SupportsOverlay() bool {
	bin, err := b.binary()
	if err != nil {
		return false
	}
	help := b.Help
	if help == nil {
		help = func(binary string) (string, error) {
			out, err := exec.Command(binary, "--help").CombinedOutput()
			return string(out), err
		}
	}
	text, err := help(bin)
	return err == nil && strings.Contains(text, "--tmp-overlay")
}

func (b Bwrap) Name() string { return "bwrap" }

func (b Bwrap) binary() (string, error) {
	if b.Path != "" {
		return b.Path, nil
	}
	look := b.LookPath
	if look == nil {
		look = exec.LookPath
	}
	path, err := look("bwrap")
	if err != nil {
		return "", fmt.Errorf("bubblewrap (bwrap) is not installed, and Legato's sandbox needs it: install it (dnf install bubblewrap, apt install bubblewrap), or turn agents.sandbox.enabled off")
	}
	return path, nil
}

func (b Bwrap) Available() error {
	_, err := b.binary()
	return err
}

func (b Bwrap) Wrap(plan Plan, command []string) ([]string, error) {
	if len(command) == 0 {
		return nil, errors.New("no command to run in the sandbox")
	}
	bin, err := b.binary()
	if err != nil {
		return nil, err
	}
	args := append([]string{bin}, namespaces(plan)...)
	if plan.Home != "" {
		if !filepath.IsAbs(plan.Home) {
			return nil, fmt.Errorf("home %q is not absolute", plan.Home)
		}
		if plan.HomeSource != "" {
			if !filepath.IsAbs(plan.HomeSource) {
				return nil, fmt.Errorf("home source %q is not absolute", plan.HomeSource)
			}
			args = append(args, "--bind", plan.HomeSource, plan.Home)
		} else {
			args = append(args, "--tmpfs", plan.Home)
		}
	}
	for _, m := range plan.Mounts {
		if !filepath.IsAbs(m.Path) || (m.Dest != "" && !filepath.IsAbs(m.Dest)) {
			return nil, fmt.Errorf("mount %q is not an absolute path", m.Path)
		}
		dest := m.Dest
		if dest == "" {
			dest = m.Path
		}
		switch m.Kind {
		case RenderNode:
			minor, err := strconv.Atoi(strings.TrimPrefix(m.Path, "/dev/dri/renderD"))
			if err != nil || minor < 128 || minor > 191 || m.Path != "/dev/dri/renderD"+strconv.Itoa(minor) || m.Dest != "" || m.Optional {
				return nil, fmt.Errorf("invalid render node %q", m.Path)
			}
			args = append(args, "--dev-bind", m.Path, m.Path)
		case ReadOnly:
			args = append(args, bindFlag("--ro-bind", m.Optional), m.Path, dest)
		case ReadWrite:
			args = append(args, bindFlag("--bind", m.Optional), m.Path, dest)
		case Symlink:
			if m.Target == "" {
				return nil, fmt.Errorf("symlink %q has no target", m.Path)
			}
			args = append(args, "--symlink", m.Target, dest)
		case Hide:
			args = append(args, "--ro-bind", "/dev/null", dest)
		case PrivateTmpfs:
			args = append(args, "--perms", "0700", "--tmpfs", dest)
		case HideDir:
			args = append(args, "--tmpfs", dest)
		case Overlay:
			if m.Upper != "" && m.Work != "" {
				args = append(args, "--overlay-src", m.Path, "--overlay", m.Upper, m.Work, dest)
			} else {
				args = append(args, "--overlay-src", m.Path, "--tmp-overlay", dest)
			}
		default:
			return nil, fmt.Errorf("mount %q has an unknown kind", m.Path)
		}
	}
	keys := make([]string, 0, len(plan.Setenv))
	for k := range plan.Setenv {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		args = append(args, "--setenv", k, plan.Setenv[k])
	}
	for _, k := range plan.Unsetenv {
		args = append(args, "--unsetenv", k)
	}
	if plan.Chdir != "" {
		if !filepath.IsAbs(plan.Chdir) {
			return nil, fmt.Errorf("working directory %q is not absolute", plan.Chdir)
		}
		args = append(args, "--chdir", plan.Chdir)
	}
	return append(append(args, "--"), command...), nil
}

// namespaces are the options every sandbox starts with.
func namespaces(plan Plan) []string {
	args := []string{"--die-with-parent", "--unshare-pid", "--unshare-ipc", "--unshare-uts", "--unshare-cgroup-try",
		"--proc", "/proc", "--dev", "/dev"}
	if plan.NoNetwork {
		args = append(args, "--unshare-net")
	}
	return args
}

func bindFlag(flag string, optional bool) string {
	if optional {
		return flag + "-try"
	}
	return flag
}
