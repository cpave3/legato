package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// ObsidianHeadlessTested is the version of obsidian-headless (Obsidian's
// headless Sync client, the command ob) this Legato was tested with. A
// Legato release moves it forward.
const ObsidianHeadlessTested = "0.0.14"

// obsidianHeadlessPackage is ob's npm package.
const obsidianHeadlessPackage = "obsidian-headless"

// obNodeMajor is the oldest Node major version obsidian-headless runs on.
const obNodeMajor = 22

// ObInstallCommand is the command that installs the tested ob.
const ObInstallCommand = "npm install -g " + obsidianHeadlessPackage + "@" + ObsidianHeadlessTested

// Timeouts of ob's commands.
const (
	// obQueryTimeout bounds npm ls, npm prefix and node --version.
	obQueryTimeout = 30 * time.Second
	// obInstallTimeout bounds npm install.
	obInstallTimeout = 5 * time.Minute
)

// ObOptions are how an ObsidianHeadless finds and runs ob, npm and node.
type ObOptions struct {
	// Path is the search path for ob, npm and node; "" is Legato's own
	// PATH. Commands run with it as their PATH.
	Path string
	// RunSync reads knowledge.obsidian.run_sync from the live settings: while
	// it is off, ob raises no Attention item (ToolStatus.Quiet). nil is off.
	RunSync func() bool
	// InstallTimeout bounds npm install; 0 is five minutes.
	InstallTimeout time.Duration
}

// ObsidianHeadless is ob, installed with npm, as a tool Legato keeps on the
// version it was tested with (ObsidianHeadlessTested). ob has no version
// command or update check of its own, so npm says what is installed. Legato
// never bundles ob and never installs or moves it unless the operator asks
// (ConsentTool): Apply is that request.
type ObsidianHeadless struct {
	opts ObOptions

	toolState
}

// NewObsidianHeadless looks after ob as opts finds it.
func NewObsidianHeadless(opts ObOptions) *ObsidianHeadless {
	if opts.InstallTimeout <= 0 {
		opts.InstallTimeout = obInstallTimeout
	}
	if opts.RunSync == nil {
		opts.RunSync = func() bool { return false }
	}
	return &ObsidianHeadless{opts: opts, toolState: toolState{status: ToolStatus{Name: "ob", State: UpdateUnchecked, Latest: ObsidianHeadlessTested}}}
}

// Name is ob's command.
func (o *ObsidianHeadless) Name() string { return "ob" }

// RequiresConsent says ob is installed or moved only on the operator's word,
// even in auto mode.
func (o *ObsidianHeadless) RequiresConsent() bool { return true }

// Status is where ob stands, as last checked. Quiet follows the live
// setting.
func (o *ObsidianHeadless) Status() ToolStatus {
	st := o.current()
	st.Quiet = !o.opts.RunSync()
	return st
}

// Check finds ob and asks npm which version it installed.
func (o *ObsidianHeadless) Check(ctx context.Context) ToolStatus {
	st := ToolStatus{Name: "ob", Latest: ObsidianHeadlessTested, CheckedAt: time.Now(), Quiet: !o.opts.RunSync()}
	f := o.facts(ctx)
	switch {
	case f.ob == "":
		st.State = ToolMissing
	case f.npm == "":
		st.Path, st.State, st.Detail = f.ob, ToolUnmanaged, "npm not found"
	case f.npmErr != nil:
		st.Path, st.State, st.Error = f.ob, UpdateFailed, f.npmErr.Error()
	case !f.listed:
		st.Path, st.State, st.Detail = f.ob, ToolUnmanaged, "not installed with npm, so Legato leaves it alone"
	case f.npmOb != f.ob:
		st.Path, st.State = f.ob, ToolUnmanaged
		st.Detail = fmt.Sprintf("Legato runs %s, but npm installs ob at %s, so Legato leaves it alone", f.ob, f.npmOb)
	default:
		st.Path, st.Managed, st.Version = f.ob, true, f.version
		if f.version == ObsidianHeadlessTested {
			st.State = UpdateUpToDate
			break
		}
		st.State, st.Available = UpdateAvailable, true
		st.ActionLabel = "Move ob to " + ObsidianHeadlessTested
		st.Detail = obVersionDetail(f.version)
	}
	return o.set(st)
}

// obVersionDetail says how an installed version differs from the tested.
func obVersionDetail(installed string) string {
	switch c, ok := compareVersions(installed, ObsidianHeadlessTested); {
	case ok && c < 0:
		return fmt.Sprintf("installed %s is older than the tested %s", installed, ObsidianHeadlessTested)
	case ok && c > 0:
		return fmt.Sprintf("installed %s is newer than the tested %s", installed, ObsidianHeadlessTested)
	}
	return fmt.Sprintf("installed %s differs from the tested %s", installed, ObsidianHeadlessTested)
}

// compareVersions compares two major.minor.patch versions as numbers; ok is
// false when either does not parse.
func compareVersions(a, b string) (int, bool) {
	pa, okA := parseVersion(a)
	pb, okB := parseVersion(b)
	if !okA || !okB {
		return 0, false
	}
	for i := range pa {
		if pa[i] != pb[i] {
			if pa[i] < pb[i] {
				return -1, true
			}
			return 1, true
		}
	}
	return 0, true
}

func parseVersion(v string) ([3]int, bool) {
	var out [3]int
	parts := strings.Split(strings.TrimPrefix(v, "v"), ".")
	if len(parts) != 3 {
		return out, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return out, false
		}
		out[i] = n
	}
	return out, true
}

// Apply moves ob, installed with npm, to the tested version, up or down:
// ErrToolNotManaged for an ob npm did not install (or none), ErrNoUpdate
// when it is on the tested version.
func (o *ObsidianHeadless) Apply(ctx context.Context) error {
	st := o.Check(ctx)
	if !st.Managed {
		return ErrToolNotManaged
	}
	if !st.Available {
		return ErrNoUpdate
	}
	st.State, st.Error = UpdateInstalling, ""
	o.set(st)
	if err := o.installTested(ctx); err != nil {
		st.State, st.Error = UpdateFailed, err.Error()
		o.set(st)
		return err
	}
	if after := o.Check(ctx); after.State == UpdateFailed {
		return errors.New(after.Error)
	}
	return nil
}

// ObPrereqError is an install refused before npm runs: no npm, or a Node
// too old for obsidian-headless.
type ObPrereqError struct{ Reason string }

func (e *ObPrereqError) Error() string { return e.Reason }

// ObNpmError is an npm install that failed, with npm's last error line.
type ObNpmError struct{ Line string }

func (e *ObNpmError) Error() string { return "npm install failed: " + e.Line }

// installTested runs npm install of the tested version, after checking that
// npm is there and its Node is new enough.
func (o *ObsidianHeadless) installTested(ctx context.Context) error {
	npm, err := o.lookPath("npm")
	if err != nil {
		return &ObPrereqError{Reason: "npm not found on Legato's PATH: obsidian-headless needs Node 22 or newer"}
	}
	if version, ok := o.nodeVersion(ctx, npm); !ok {
		found := version
		if found == "" {
			found = "none"
		}
		return &ObPrereqError{Reason: fmt.Sprintf("obsidian-headless needs Node 22 or newer (found %s)", found)}
	}
	if _, stderr, err := o.run(ctx, o.opts.InstallTimeout, npm, "install", "-g", obsidianHeadlessPackage+"@"+ObsidianHeadlessTested); err != nil {
		line := lastLine(string(stderr))
		if line == "" {
			line = err.Error()
		}
		return &ObNpmError{Line: line}
	}
	return nil
}

// nodeVersion is the version of the node beside npm, else the one on the
// search path, and whether it is new enough; "" when there is none.
func (o *ObsidianHeadless) nodeVersion(ctx context.Context, npm string) (string, bool) {
	node := ""
	if npm != "" {
		if beside := filepath.Join(filepath.Dir(npm), "node"); isExecutable(beside) {
			node = beside
		}
	}
	if node == "" {
		found, err := o.lookPath("node")
		if err != nil {
			return "", false
		}
		node = found
	}
	out, _, err := o.run(ctx, obQueryTimeout, node, "--version")
	if err != nil {
		return "", false
	}
	version := strings.TrimSpace(string(out))
	parsed, ok := parseVersion(version)
	return version, ok && parsed[0] >= obNodeMajor
}

// obFacts are what the machine says of ob: where it is (links resolved),
// whether npm is there and lists it, at what version, and where npm puts
// its ob.
type obFacts struct {
	ob, npm, npmOb string
	listed         bool
	version        string
	npmErr         error
}

func (o *ObsidianHeadless) facts(ctx context.Context) obFacts {
	var f obFacts
	if ob, err := o.lookPath("ob"); err == nil {
		f.ob = resolved(ob)
	}
	if npm, err := o.lookPath("npm"); err == nil {
		f.npm = npm
	}
	if f.ob == "" || f.npm == "" {
		return f
	}
	// npm ls exits 1 when the package is missing, still printing JSON.
	out, stderr, runErr := o.run(ctx, obQueryTimeout, f.npm, "ls", "-g", obsidianHeadlessPackage, "--json", "--depth=0")
	var ls struct {
		Dependencies map[string]struct {
			Version string `json:"version"`
		} `json:"dependencies"`
	}
	if err := json.Unmarshal(out, &ls); err != nil {
		f.npmErr = npmFailure("npm ls", runErr, stderr, err)
		return f
	}
	dep, ok := ls.Dependencies[obsidianHeadlessPackage]
	f.listed, f.version = ok && dep.Version != "", dep.Version
	if !f.listed {
		return f
	}
	prefix, stderr, err := o.run(ctx, obQueryTimeout, f.npm, "prefix", "-g")
	if err != nil {
		f.npmErr = npmFailure("npm prefix -g", err, stderr, nil)
		return f
	}
	f.npmOb = resolved(filepath.Join(strings.TrimSpace(string(prefix)), "bin", "ob"))
	return f
}

// npmFailure is why npm's answer could not be used: its error line, else
// how it ended, else why its output did not parse.
func npmFailure(call string, runErr error, stderr []byte, parseErr error) error {
	if line := lastLine(string(stderr)); line != "" {
		return fmt.Errorf("%s: %s", call, line)
	}
	if runErr != nil {
		return fmt.Errorf("%s: %w", call, runErr)
	}
	return fmt.Errorf("%s printed no JSON it understood: %w", call, parseErr)
}

// npmBinDir is the folder npm installs commands into, "" when npm cannot
// say.
func (o *ObsidianHeadless) npmBinDir(ctx context.Context) string {
	npm, err := o.lookPath("npm")
	if err != nil {
		return ""
	}
	prefix, _, err := o.run(ctx, obQueryTimeout, npm, "prefix", "-g")
	if err != nil {
		return ""
	}
	return filepath.Join(strings.TrimSpace(string(prefix)), "bin")
}

func resolved(path string) string {
	if r, err := filepath.EvalSymlinks(path); err == nil {
		return r
	}
	return path
}

// searchPath is the PATH ob, npm and node are found on and run with.
func (o *ObsidianHeadless) searchPath() string {
	if o.opts.Path != "" {
		return o.opts.Path
	}
	return os.Getenv("PATH")
}

// lookPath finds an executable file named name on the search path.
func (o *ObsidianHeadless) lookPath(name string) (string, error) {
	for _, dir := range filepath.SplitList(o.searchPath()) {
		if dir == "" || !filepath.IsAbs(dir) {
			continue
		}
		if path := filepath.Join(dir, name); isExecutable(path) {
			return path, nil
		}
	}
	return "", exec.ErrNotFound
}

func isExecutable(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0
}

// run runs a command with the search path as its PATH, returning its
// output and error output.
func (o *ObsidianHeadless) run(ctx context.Context, timeout time.Duration, path string, args ...string) ([]byte, []byte, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Env = append(os.Environ(), "PATH="+o.searchPath())
	cmd.WaitDelay = time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if err != nil && ctx.Err() != nil {
		err = fmt.Errorf("%s %s %w (%s)", filepath.Base(path), strings.Join(args, " "), errToolTimedOut, timeout)
	}
	return stdout.Bytes(), stderr.Bytes(), err
}
