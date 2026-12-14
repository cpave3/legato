package service

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/cpave3/legato/internal/engine/codeevalrelease"
	"gopkg.in/yaml.v3"
)

// Where Legato's CodeEval stands (CodeEvalStatus.State).
const (
	// CodeEvalMissing: no CodeEval in the shared folder, and no hook, plugin
	// or skill of it installed by hand.
	CodeEvalMissing = "missing"
	// CodeEvalManaged: current leads to a release Legato installed, and the
	// hook, plugin and skill are Legato's links (or not there yet).
	CodeEvalManaged = "managed"
	// CodeEvalManual: current, the hook, the plugin or the skill was put
	// there by hand. Legato changes none of it until the operator says
	// Let Legato manage it.
	CodeEvalManual = "manual"
	// CodeEvalPinned: current leads to the operator's own build (legato
	// codeeval pin), which updates leave alone.
	CodeEvalPinned = "pinned"
	// CodeEvalUnsupported: CodeEval publishes no build for this platform.
	CodeEvalUnsupported = "unsupported"
)

// codeEvalRetryAfter is how long auto mode waits before trying again a
// release whose install failed.
const codeEvalRetryAfter = 24 * time.Hour

// codeEvalSkillNameRE is the skills folder's rule for a name.
var codeEvalSkillNameRE = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

var (
	// ErrCodeEvalManual is CodeEval installed by hand, which Legato does
	// not replace unless told to manage it.
	ErrCodeEvalManual = errors.New("CodeEval is installed by hand; Legato leaves it alone until you let it manage it")
	// ErrCodeEvalPinned is a pinned build, which installs and updates
	// leave alone until it is unpinned.
	ErrCodeEvalPinned = errors.New("CodeEval is pinned to your own build; unpin it first")
	// ErrCodeEvalNotPinned is unpin with nothing pinned.
	ErrCodeEvalNotPinned = errors.New("CodeEval is not pinned")
	// ErrCodeEvalInstalling: an install is already under way.
	ErrCodeEvalInstalling = errors.New("CodeEval is being installed already")
	// ErrCodeEvalNotManaged is a rollback of a CodeEval Legato does not
	// manage.
	ErrCodeEvalNotManaged = errors.New("Legato does not manage this CodeEval")
)

// CodeEvalReleases reads and fetches CodeEval's releases
// (codeevalrelease.Client).
type CodeEvalReleases interface {
	Latest(ctx context.Context) (codeevalrelease.Release, error)
	Release(ctx context.Context, version string) (codeevalrelease.Release, error)
	Fetch(ctx context.Context, rel codeevalrelease.Release, goos, goarch, dir string) (codeevalrelease.Fetched, error)
}

// CodeEvalOptions are what a CodeEvalService works with.
type CodeEvalOptions struct {
	// Folder is CodeEval's shared folder, ~/.local/share/codeeval.
	Folder   codeevalrelease.Folder
	Releases CodeEvalReleases
	// HooksDir, PluginsDir and SkillsDir are Legato's folders, where the
	// hook, plugin and skill are linked in.
	HooksDir, PluginsDir, SkillsDir string
	// Mode is codeeval.updates, read at each use: auto, ask or off; ""
	// is ask.
	Mode func(ctx context.Context) string
	// GOOS and GOARCH are the platform; "" for this one.
	GOOS, GOARCH string
	// Smoke checks a version's folder before current is switched to it;
	// nil is CodeEvalSmoke.
	Smoke func(ctx context.Context, dir, version string) error
	// InUse names versions agents still run (their hooks were given that
	// version's folder at launch), which a prune keeps; nil names none.
	InUse func() map[string]bool
	// OnChange is told after each change or check; nil tells nobody.
	OnChange func()

	FirstCheckAfter time.Duration // after Run starts
	CheckEvery      time.Duration
}

// CodeEvalPart is the hook, plugin or skill as linked into Legato's folders.
type CodeEvalPart struct {
	// Name is hook, plugin or skill.
	Name string `json:"name"`
	// Path is the link in Legato's folder; Target where it should lead.
	Path   string `json:"path"`
	Target string `json:"target"`
	// State is linked (Legato's link), missing, manual (something else is
	// there) or absent (the version in use has none).
	State string `json:"state"`
	// Leads is where something put there by hand leads.
	Leads string `json:"leads,omitempty"`
}

// Part states.
const (
	codeEvalPartLinked  = "linked"
	codeEvalPartMissing = "missing"
	codeEvalPartManual  = "manual"
	codeEvalPartAbsent  = "absent"
)

// CodeEvalStatus is where Legato's CodeEval stands.
type CodeEvalStatus struct {
	State    string `json:"state"`
	Mode     string `json:"mode"`
	Platform string `json:"platform"`
	// Root is the shared folder; Path where current leads.
	Root string `json:"root"`
	Path string `json:"path,omitempty"`
	// Version is the release current leads to, "" for a hand install or
	// a pin.
	Version   string    `json:"version,omitempty"`
	Latest    string    `json:"latest,omitempty"`
	LatestURL string    `json:"latest_url,omitempty"`
	Available bool      `json:"available"`
	CheckedAt time.Time `json:"checked_at,omitzero"`
	// CheckError is why the last look at the releases failed.
	CheckError string `json:"check_error,omitempty"`
	// Error is why the last install failed (ErrorVersion), until one works.
	Error        string    `json:"error,omitempty"`
	ErrorVersion string    `json:"error_version,omitempty"`
	ErrorAt      time.Time `json:"error_at,omitzero"`
	Previous     string    `json:"previous,omitempty"`
	CanRollback  bool      `json:"can_rollback"`
	Held         string    `json:"held,omitempty"`
	Pinned       string    `json:"pinned,omitempty"`
	Installing   bool      `json:"installing"`
	InstalledAt  time.Time `json:"installed_at,omitzero"`
	// Manual names what was put there by hand, for "installed by hand at".
	Manual []string `json:"manual,omitempty"`
	// Parts are the hook, plugin and skill.
	Parts []CodeEvalPart `json:"parts"`
}

// CodeEvalService keeps CodeEval, its managed hook, its plugin and its skill
// on the newest release, under codeeval.updates. The state is files in the
// shared folder (codeevalrelease.Folder), under its lock, so every Legato
// process and the CLI see the same.
type CodeEvalService struct {
	opts CodeEvalOptions

	mu         sync.Mutex
	installing bool
}

// NewCodeEvalService makes a CodeEvalService; Run starts its checks.
func NewCodeEvalService(opts CodeEvalOptions) *CodeEvalService {
	if opts.GOOS == "" {
		opts.GOOS, opts.GOARCH = runtime.GOOS, runtime.GOARCH
	}
	if opts.Smoke == nil {
		opts.Smoke = CodeEvalSmoke
	}
	if opts.Mode == nil {
		opts.Mode = func(context.Context) string { return UpdateModeAsk }
	}
	return &CodeEvalService{opts: opts}
}

func (s *CodeEvalService) mode(ctx context.Context) string {
	switch m := s.opts.Mode(ctx); m {
	case UpdateModeAuto, UpdateModeOff:
		return m
	}
	return UpdateModeAsk
}

func (s *CodeEvalService) supported() bool {
	return codeevalrelease.Supported(s.opts.GOOS, s.opts.GOARCH)
}

func (s *CodeEvalService) changed() {
	if s.opts.OnChange != nil {
		s.opts.OnChange()
	}
}

// Status reads where CodeEval stands, from the files.
func (s *CodeEvalService) Status(ctx context.Context) CodeEvalStatus {
	// Read before the files: an install writes them before it clears
	// installing, so a status that says it is not installing has them.
	s.mu.Lock()
	installing := s.installing
	s.mu.Unlock()
	st, _ := s.opts.Folder.ReadState()
	cur, err := s.opts.Folder.Inspect()
	status := CodeEvalStatus{
		Mode: s.mode(ctx), Platform: s.opts.GOOS + "/" + s.opts.GOARCH, Root: s.opts.Folder.Root,
		Path: cur.Resolved, Latest: st.Latest, LatestURL: st.LatestURL, CheckedAt: st.LastCheck,
		CheckError: st.CheckError, Error: st.Error, ErrorVersion: st.ErrorVersion, ErrorAt: st.ErrorAt,
		Previous: st.Previous, Held: st.Held, Pinned: st.Pinned, InstalledAt: st.InstalledAt,
	}
	if cur.Managed {
		status.Version = cur.Version
	}
	status.Installing = installing
	if err != nil {
		status.Error = err.Error()
	}
	status.Parts = s.parts(cur)
	status.State, status.Manual = s.classify(cur, st, status.Parts)
	status.CanRollback = status.State == CodeEvalManaged && st.Previous != "" && st.Previous != cur.Version && s.opts.Folder.Owned(st.Previous)
	status.Available = s.available(status)
	return status
}

// available reports whether a release newer than what is installed is out,
// and not one rolled back from.
func (s *CodeEvalService) available(st CodeEvalStatus) bool {
	if st.Latest == "" || (st.State != CodeEvalManaged && st.State != CodeEvalMissing) {
		return false
	}
	if st.Held != "" && !codeevalrelease.Newer(st.Latest, st.Held) {
		return false
	}
	return codeevalrelease.Newer(st.Latest, st.Version)
}

// classify says where CodeEval stands, and what was put there by hand.
func (s *CodeEvalService) classify(cur codeevalrelease.CurrentState, st codeevalrelease.State, parts []CodeEvalPart) (string, []string) {
	if s.pinned(cur, st) {
		return CodeEvalPinned, nil
	}
	manual := manualParts(parts)
	if cur.Exists && !cur.Managed {
		manual = append([]string{describeCurrent(cur, s.opts.Folder.Current())}, manual...)
	}
	switch {
	case len(manual) > 0:
		return CodeEvalManual, manual
	case cur.Managed:
		return CodeEvalManaged, nil
	case !s.supported():
		return CodeEvalUnsupported, nil
	}
	return CodeEvalMissing, nil
}

// pinned reports whether current is the pin the state records. Switch
// writes a target inside the install folder relative to it.
func (s *CodeEvalService) pinned(cur codeevalrelease.CurrentState, st codeevalrelease.State) bool {
	if st.Pinned == "" || !cur.Link {
		return false
	}
	target := cur.Target
	if !filepath.IsAbs(target) {
		target = filepath.Join(s.opts.Folder.Root, target)
	}
	return filepath.Clean(target) == filepath.Clean(st.Pinned)
}

// manualParts describes the parts put there by hand.
func manualParts(parts []CodeEvalPart) []string {
	var manual []string
	for _, p := range parts {
		if p.State == codeEvalPartManual {
			manual = append(manual, fmt.Sprintf("%s %s → %s", p.Name, p.Path, p.Leads))
		}
	}
	return manual
}

func describeCurrent(cur codeevalrelease.CurrentState, path string) string {
	if !cur.Link {
		return path + " (a folder)"
	}
	leads := cur.Resolved
	if leads == "" {
		leads = cur.Target + " (which is not there)"
	}
	return path + " → " + leads
}

// partLinks are the hook, plugin and skill links and where Legato points
// them; the skill's name is the one its SKILL.md gives in dir.
func (s *CodeEvalService) partLinks(dir string) []CodeEvalPart {
	current := s.opts.Folder.Current()
	parts := []CodeEvalPart{
		{Name: "hook", Path: partPath(s.opts.HooksDir, "codeeval"), Target: filepath.Join(current, "legato-hook")},
		{Name: "plugin", Path: partPath(s.opts.PluginsDir, "codeeval"), Target: filepath.Join(current, "legato-plugin")},
	}
	skill := CodeEvalPart{Name: "skill", Target: filepath.Join(current, codeEvalSkillDir)}
	if name := codeEvalSkillName(dir); name != "" {
		skill.Path = partPath(s.opts.SkillsDir, name)
	}
	return append(parts, skill)
}

// partPath is a part's link in its folder, "" (no link kept) when Legato
// has no such folder: never a path relative to the working directory.
func partPath(folder, name string) string {
	if folder == "" {
		return ""
	}
	return filepath.Join(folder, name)
}

// codeEvalSkillDir is the folder Legato makes in each version for its
// SKILL.md, so the skill's folder holds the skill only.
const codeEvalSkillDir = "legato-skill"

// codeEvalSkillName is the name SKILL.md gives in a version's folder, "" for
// none or one that is not a skill's name.
func codeEvalSkillName(dir string) string {
	if dir == "" {
		return ""
	}
	data, err := os.ReadFile(filepath.Join(dir, codeEvalSkillDir, "SKILL.md"))
	if err != nil {
		return ""
	}
	front, ok := strings.CutPrefix(string(data), "---\n")
	if !ok {
		return ""
	}
	front, _, ok = strings.Cut(front, "\n---")
	if !ok {
		return ""
	}
	var meta struct {
		Name string `yaml:"name"`
	}
	if yaml.Unmarshal([]byte(front), &meta) != nil || !codeEvalSkillNameRE.MatchString(meta.Name) {
		return ""
	}
	return meta.Name
}

// parts reads the hook, plugin and skill links.
func (s *CodeEvalService) parts(cur codeevalrelease.CurrentState) []CodeEvalPart {
	parts := s.partLinks(cur.Resolved)
	for i := range parts {
		p := &parts[i]
		inRelease := cur.Resolved != "" && codeEvalExists(filepath.Join(cur.Resolved, filepath.Base(p.Target)))
		if p.Path == "" {
			p.State = codeEvalPartAbsent
			continue
		}
		target, err := os.Readlink(p.Path)
		switch {
		case err == nil && target == p.Target:
			p.State = codeEvalPartLinked
		case errors.Is(err, fs.ErrNotExist):
			p.State = codeEvalPartMissing
		default:
			p.State, p.Leads = codeEvalPartManual, target
			if resolved, err := filepath.EvalSymlinks(p.Path); err == nil {
				p.Leads = resolved
			} else if target == "" {
				p.Leads = "a folder"
			}
		}
		if !inRelease && p.State != codeEvalPartManual {
			p.State = codeEvalPartAbsent
		}
	}
	return parts
}

func codeEvalExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// Check reads the latest release and remembers it.
func (s *CodeEvalService) Check(ctx context.Context) (CodeEvalStatus, error) {
	rel, err := s.opts.Releases.Latest(ctx)
	unlock, lockErr := s.opts.Folder.Lock()
	if lockErr != nil {
		return s.Status(ctx), lockErr
	}
	st, readErr := s.opts.Folder.ReadState()
	if readErr != nil {
		unlock()
		return s.Status(ctx), readErr
	}
	st.LastCheck = time.Now().UTC()
	if err != nil {
		st.CheckError = err.Error()
	} else {
		st.Latest, st.LatestURL, st.CheckError = rel.Version, rel.URL, ""
	}
	writeErr := s.opts.Folder.WriteState(st)
	unlock()
	s.changed()
	return s.Status(ctx), errors.Join(err, writeErr)
}

// Install installs a release ("" for the latest) and switches to it: the
// hook, plugin and skill follow, as they lead through current. A hand
// install is ErrCodeEvalManual and a pin ErrCodeEvalPinned.
func (s *CodeEvalService) Install(ctx context.Context, version string) error {
	return s.install(ctx, version, false)
}

// Manage lets Legato manage a CodeEval installed by hand: it installs the
// latest release and puts its links in place of what was there. A folder in
// the way is moved aside beside it, never removed; a link is replaced.
func (s *CodeEvalService) Manage(ctx context.Context) error {
	return s.install(ctx, "", true)
}

// Update installs the latest release when it is newer: ErrNoUpdate when it
// is not.
func (s *CodeEvalService) Update(ctx context.Context) error {
	st, err := s.Check(ctx)
	if err != nil {
		return err
	}
	if st.State == CodeEvalManual {
		return ErrCodeEvalManual
	}
	if st.State == CodeEvalPinned {
		return ErrCodeEvalPinned
	}
	if !st.Available {
		return ErrNoUpdate
	}
	return s.install(ctx, st.Latest, false)
}

func (s *CodeEvalService) install(ctx context.Context, version string, takeOver bool) error {
	if err := s.claim(ctx, takeOver); err != nil {
		return err
	}
	defer s.release()
	return s.installClaimed(ctx, version, takeOver)
}

// Start begins an install ("" for the latest; over a hand install when
// taking over) and returns at once, with the status saying it is
// installing. What needs no download is refused here: another install
// under way, no build for the platform, a pin, a hand install unless
// taking over. A failure after that is the status's error.
func (s *CodeEvalService) Start(ctx context.Context, version string, takeOver bool) (CodeEvalStatus, error) {
	if err := s.claim(ctx, takeOver); err != nil {
		return s.Status(ctx), err
	}
	// Read before the install starts, which may end before Start returns.
	status := s.Status(ctx)
	go func() {
		defer s.release()
		if err := s.installClaimed(context.Background(), version, takeOver); err != nil {
			log.Printf("codeeval: %v", err)
		}
	}()
	return status, nil
}

// claim marks an install under way, or says why one cannot start.
func (s *CodeEvalService) claim(ctx context.Context, takeOver bool) error {
	if !s.supported() {
		return fmt.Errorf("%w (%s/%s): install CodeEval by hand", codeevalrelease.ErrUnsupportedPlatform, s.opts.GOOS, s.opts.GOARCH)
	}
	s.mu.Lock()
	if s.installing {
		s.mu.Unlock()
		return ErrCodeEvalInstalling
	}
	s.installing = true
	s.mu.Unlock()
	switch status := s.Status(ctx); {
	case status.State == CodeEvalManual && !takeOver:
		s.release()
		return fmt.Errorf("%w: %s", ErrCodeEvalManual, strings.Join(status.Manual, "; "))
	case status.State == CodeEvalPinned:
		s.release()
		return ErrCodeEvalPinned
	}
	s.changed()
	return nil
}

func (s *CodeEvalService) release() {
	s.mu.Lock()
	s.installing = false
	s.mu.Unlock()
	s.changed()
}

// installClaimed looks the release up and installs it under the folder's
// lock, and records how it went: an install its caller gave up on, or one
// refused for a hand install or a pin, is no failure of the release.
func (s *CodeEvalService) installClaimed(ctx context.Context, version string, takeOver bool) error {
	unlock, err := s.opts.Folder.Lock()
	if err != nil {
		return err
	}
	defer unlock()
	s.opts.Folder.Leftovers()
	rel := codeevalrelease.Release{Version: version}
	if version == "" {
		rel, err = s.opts.Releases.Latest(ctx)
	} else {
		rel, err = s.opts.Releases.Release(ctx, version)
	}
	if err == nil {
		err = s.installLocked(ctx, rel, takeOver)
	} else {
		// The version asked for, which a failed lookup does not return.
		rel.Version = version
	}
	if ctx.Err() != nil || errors.Is(err, ErrCodeEvalManual) || errors.Is(err, ErrCodeEvalPinned) {
		return err
	}
	st, readErr := s.opts.Folder.ReadState()
	if readErr != nil {
		return errors.Join(err, readErr)
	}
	if err != nil {
		st.Error, st.ErrorVersion, st.ErrorAt = err.Error(), rel.Version, time.Now().UTC()
	} else {
		st.Error, st.ErrorVersion, st.ErrorAt = "", "", time.Time{}
	}
	return errors.Join(err, s.opts.Folder.WriteState(st))
}

// installLocked does the install under the folder's lock.
func (s *CodeEvalService) installLocked(ctx context.Context, rel codeevalrelease.Release, takeOver bool) error {
	f := s.opts.Folder
	cur, err := f.Inspect()
	if err != nil {
		return err
	}
	st, err := f.ReadState()
	if err != nil {
		return err
	}
	if s.pinned(cur, st) {
		return ErrCodeEvalPinned
	}
	if !takeOver && cur.Exists && !cur.Managed {
		return fmt.Errorf("%w: %s", ErrCodeEvalManual, describeCurrent(cur, f.Current()))
	}
	dir, err := s.checkedVersion(ctx, rel)
	if err != nil {
		return err
	}
	previous, err := s.switchTo(cur, dir, rel.Version)
	if err != nil {
		return err
	}
	if err := s.linkParts(dir, takeOver); err != nil {
		return err
	}
	s.prune(rel.Version, previous)
	return nil
}

// checkedVersion is the release's folder, fetched and placed unless Legato
// has it, and smoke-checked. One fetched now that fails is removed, so the
// next try fetches it again.
func (s *CodeEvalService) checkedVersion(ctx context.Context, rel codeevalrelease.Release) (string, error) {
	f := s.opts.Folder
	placed := !f.Owned(rel.Version)
	dir := f.VersionDir(rel.Version)
	if placed {
		var err error
		if dir, err = s.fetchVersion(ctx, rel); err != nil {
			return "", err
		}
	}
	if err := s.opts.Smoke(ctx, dir, rel.Version); err != nil {
		if placed {
			_, _ = f.Prune(keepAllBut(f, rel.Version))
		}
		return "", fmt.Errorf("CodeEval %s failed its check, so Legato stays on what it has: %w", rel.Version, err)
	}
	return dir, nil
}

// fetchVersion downloads, checks and places a release, with its skill's
// folder.
func (s *CodeEvalService) fetchVersion(ctx context.Context, rel codeevalrelease.Release) (string, error) {
	f := s.opts.Folder
	fetched, err := s.opts.Releases.Fetch(ctx, rel, s.opts.GOOS, s.opts.GOARCH, f.Root)
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(filepath.Dir(fetched.Dir))
	if err := addCodeEvalSkill(fetched.Dir); err != nil {
		return "", err
	}
	return f.Place(fetched, rel.Version)
}

// switchTo points current at a checked version, a folder in the way moved
// aside, and records it: the version left becomes previous, a held version
// no newer is released, a pin ends. It returns previous.
func (s *CodeEvalService) switchTo(cur codeevalrelease.CurrentState, dir, version string) (string, error) {
	f := s.opts.Folder
	if cur.Exists && !cur.Link {
		if _, err := codeevalrelease.MoveAside(f.Current()); err != nil {
			return "", err
		}
	}
	st, err := f.ReadState()
	if err != nil {
		return "", err
	}
	if cur.Version != version {
		if err := f.Switch(dir); err != nil {
			return "", err
		}
		if cur.Managed {
			st.Previous = cur.Version
		}
		st.InstalledAt = time.Now().UTC()
	}
	if st.Held != "" && !codeevalrelease.Newer(st.Held, version) {
		st.Held = ""
	}
	st.Pinned, st.PinnedFrom = "", ""
	return st.Previous, f.WriteState(st)
}

// keepAllBut names every version Legato placed but one.
func keepAllBut(f codeevalrelease.Folder, drop string) map[string]bool {
	keep := map[string]bool{}
	for _, v := range f.Versions() {
		if v != drop {
			keep[v] = true
		}
	}
	return keep
}

// prune keeps the current version, the previous one and any an agent still
// runs.
func (s *CodeEvalService) prune(current, previous string) {
	keep := map[string]bool{current: true}
	if previous != "" {
		keep[previous] = true
	}
	if s.opts.InUse != nil {
		for v := range s.opts.InUse() {
			keep[v] = true
		}
	}
	if removed, err := s.opts.Folder.Prune(keep); err != nil {
		log.Printf("codeeval: pruning old versions: %v", err)
	} else if len(removed) > 0 {
		log.Printf("codeeval: removed versions %s", strings.Join(removed, ", "))
	}
}

// addCodeEvalSkill copies a release's SKILL.md into its own folder, which
// the skills folder links to: a link to the release's top would copy the
// binary into every agent's skills.
func addCodeEvalSkill(dir string) error {
	data, err := os.ReadFile(filepath.Join(dir, "SKILL.md"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	// A release that ships its own skill folder keeps it.
	if err := os.Mkdir(filepath.Join(dir, codeEvalSkillDir), 0o755); errors.Is(err, fs.ErrExist) {
		return nil
	} else if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, codeEvalSkillDir, "SKILL.md"), data, 0o644)
}

// linkParts points the hook, plugin and skill links at current. A link of
// Legato's, or none, is made; something else there is left alone, unless
// taking over, when a link is replaced and a folder moved aside. A skill
// link of an earlier version's name is removed.
func (s *CodeEvalService) linkParts(dir string, takeOver bool) error {
	var errs []error
	for _, p := range s.partLinks(dir) {
		if p.Path == "" || !codeEvalExists(filepath.Join(dir, filepath.Base(p.Target))) {
			continue
		}
		if err := linkPart(p, takeOver); err != nil {
			errs = append(errs, fmt.Errorf("linking the %s: %w", p.Name, err))
		}
	}
	s.removeStaleSkillLinks(codeEvalSkillName(dir))
	return errors.Join(errs...)
}

// linkPart points one part's link at its target: made where nothing is,
// Legato's own left as it is, anything else left alone unless taking over,
// when a link is replaced and a folder moved aside.
func linkPart(p CodeEvalPart, takeOver bool) error {
	info, err := os.Lstat(p.Path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return codeevalrelease.ReplaceLink(p.Path, p.Target)
	case err != nil:
		return err
	case info.Mode()&fs.ModeSymlink != 0:
		if target, _ := os.Readlink(p.Path); target == p.Target || !takeOver {
			return nil
		}
	case !takeOver:
		return nil
	default:
		if _, err := codeevalrelease.MoveAside(p.Path); err != nil {
			return err
		}
	}
	return codeevalrelease.ReplaceLink(p.Path, p.Target)
}

// removeStaleSkillLinks removes Legato's skill links other than keep's (an
// earlier release's skill name).
func (s *CodeEvalService) removeStaleSkillLinks(keep string) {
	if s.opts.SkillsDir == "" {
		return
	}
	entries, err := os.ReadDir(s.opts.SkillsDir)
	if err != nil {
		return
	}
	want := filepath.Join(s.opts.Folder.Current(), codeEvalSkillDir)
	for _, e := range entries {
		path := filepath.Join(s.opts.SkillsDir, e.Name())
		if target, err := os.Readlink(path); err == nil && target == want && e.Name() != keep {
			_ = os.Remove(path)
		}
	}
}

// Rollback switches back to the previous version and holds the one it
// leaves, which is not installed again until a newer release is out.
func (s *CodeEvalService) Rollback(ctx context.Context) error {
	unlock, err := s.opts.Folder.Lock()
	if err != nil {
		return err
	}
	defer unlock()
	defer s.changed()
	f := s.opts.Folder
	status := s.Status(ctx)
	if status.State != CodeEvalManaged {
		return fmt.Errorf("%w (%s)", ErrCodeEvalNotManaged, status.State)
	}
	if !status.CanRollback {
		return ErrNoLastGood
	}
	st, err := f.ReadState()
	if err != nil {
		return err
	}
	if err := f.Switch(f.VersionDir(st.Previous)); err != nil {
		return err
	}
	st.Held, st.InstalledAt = status.Version, time.Now().UTC()
	if err := f.WriteState(st); err != nil {
		return err
	}
	return s.linkParts(f.VersionDir(st.Previous), false)
}

// Pin points current at the operator's own build (a folder with a codeeval
// binary, and legato-hook/ and legato-plugin/ if the hook and plugin should
// follow). Updates leave it alone until Unpin.
func (s *CodeEvalService) Pin(ctx context.Context, path string) error {
	if !filepath.IsAbs(path) {
		return fmt.Errorf("%s is not an absolute path", path)
	}
	path = filepath.Clean(path)
	info, err := os.Stat(filepath.Join(path, "codeeval"))
	if err != nil || !info.Mode().IsRegular() || info.Mode()&0o111 == 0 {
		return fmt.Errorf("%s has no codeeval binary", path)
	}
	unlock, err := s.opts.Folder.Lock()
	if err != nil {
		return err
	}
	defer unlock()
	defer s.changed()
	f := s.opts.Folder
	cur, err := f.Inspect()
	if err != nil {
		return err
	}
	st, err := f.ReadState()
	if err != nil {
		return err
	}
	if st.Pinned == "" {
		st.PinnedFrom = cur.Target
	}
	// A hand-made folder is kept beside, as Manage keeps it, and Unpin
	// brings it back.
	if cur.Exists && !cur.Link {
		aside, err := codeevalrelease.MoveAside(f.Current())
		if err != nil {
			return err
		}
		st.PinnedFrom = aside
	}
	if err := f.Switch(path); err != nil {
		return err
	}
	st.Pinned, st.InstalledAt = path, time.Now().UTC()
	if err := f.WriteState(st); err != nil {
		return err
	}
	return s.linkParts(path, false)
}

// Unpin points current back where it led before the pin, else at the
// newest release Legato installed, else removes it.
func (s *CodeEvalService) Unpin(ctx context.Context) error {
	unlock, err := s.opts.Folder.Lock()
	if err != nil {
		return err
	}
	defer unlock()
	defer s.changed()
	f := s.opts.Folder
	st, err := f.ReadState()
	if err != nil {
		return err
	}
	if st.Pinned == "" {
		return ErrCodeEvalNotPinned
	}
	cur, err := f.Inspect()
	if err != nil {
		return err
	}
	// A current the operator has removed or pointed elsewhere since is
	// theirs: the pin ends and current stays as they left it.
	back := ""
	if s.pinned(cur, st) {
		if back, err = s.unpinCurrent(st.PinnedFrom); err != nil {
			return err
		}
	}
	st.Pinned, st.PinnedFrom, st.InstalledAt = "", "", time.Now().UTC()
	if err := f.WriteState(st); err != nil || back == "" {
		return err
	}
	return s.linkParts(back, false)
}

// unpinCurrent points current back where it led before the pin (a folder
// the pin moved aside is renamed back), else at the newest version Legato
// installed, else removes it. It returns where current now leads.
func (s *CodeEvalService) unpinCurrent(pinnedFrom string) (string, error) {
	f := s.opts.Folder
	back := s.unpinTarget(pinnedFrom)
	if back == "" {
		if err := os.Remove(f.Current()); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		return "", nil
	}
	if info, err := os.Lstat(back); err == nil && info.IsDir() && codeevalrelease.IsAside(back, f.Current()) {
		if err := os.Remove(f.Current()); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		return f.Current(), os.Rename(back, f.Current())
	}
	return back, f.Switch(back)
}

// unpinTarget is where current goes back to: where it led before the pin
// while that is there, else the newest version Legato installed, else ""
// (none).
func (s *CodeEvalService) unpinTarget(pinnedFrom string) string {
	f := s.opts.Folder
	if pinnedFrom != "" && !filepath.IsAbs(pinnedFrom) {
		pinnedFrom = filepath.Join(f.Root, pinnedFrom)
	}
	if pinnedFrom != "" && codeEvalExists(pinnedFrom) {
		return pinnedFrom
	}
	if versions := f.Versions(); len(versions) > 0 {
		return f.VersionDir(versions[0])
	}
	return ""
}

// Run checks for releases until ctx ends: after FirstCheckAfter, then every
// CheckEvery. In auto mode it installs a newer release (or
// the first one); a hand install and a pin are never touched.
func (s *CodeEvalService) Run(ctx context.Context) {
	timer := time.NewTimer(s.opts.FirstCheckAfter)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		timer.Reset(s.opts.CheckEvery)
		s.tick(ctx)
	}
}

// tick is one look: nothing in off mode; a check, and in auto mode an
// install of what is newer.
func (s *CodeEvalService) tick(ctx context.Context) {
	if s.mode(ctx) == UpdateModeOff || !s.supported() {
		return
	}
	st, err := s.Check(ctx)
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("codeeval: checking for a release: %v", err)
		}
		return
	}
	if s.mode(ctx) != UpdateModeAuto || !st.Available {
		return
	}
	// One that just failed is not tried again for a day (Attention offers
	// Try again), so a broken release is not fetched every hour.
	if st.ErrorVersion == st.Latest && time.Since(st.ErrorAt) < codeEvalRetryAfter {
		return
	}
	if err := s.install(ctx, st.Latest, false); err != nil && ctx.Err() == nil {
		log.Printf("codeeval: installing %s: %v", st.Latest, err)
	}
}
