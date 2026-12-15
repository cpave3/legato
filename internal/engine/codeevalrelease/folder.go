package codeevalrelease

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

// Folder is CodeEval's shared install folder, ~/.local/share/codeeval:
//
//	<version>/                 a release, whole, never changed once placed
//	  .legato-install.json     the mark that Legato placed it
//	current                    a link to the version in use, switched by rename
//	.legato-state.json         what Legato remembers (State)
//	.legato.lock               held while versions change
//
// Folders without the mark (a hand install, an old hash-named build) are
// never counted as versions, switched to unasked, or removed.
type Folder struct {
	Root string
}

// markFile marks a version folder that Legato placed.
const markFile = ".legato-install.json"

var (
	// ErrNotOurs is a version's folder that Legato did not place.
	ErrNotOurs = errors.New("a folder of that name is there, and Legato did not install it")
	// ErrCurrentIsFolder is a current that is a folder, not a link: it
	// cannot be switched by renaming.
	ErrCurrentIsFolder = errors.New("current is a folder, not a link")
)

// Current is the path hooks, plugins and sandboxes look for.
func (f Folder) Current() string { return filepath.Join(f.Root, "current") }

// VersionDir is a version's folder.
func (f Folder) VersionDir(version string) string { return filepath.Join(f.Root, version) }

// mark is what the mark file holds.
type mark struct {
	Version     string    `json:"version"`
	Asset       string    `json:"asset,omitempty"`
	SHA256      string    `json:"sha256,omitempty"`
	InstalledAt time.Time `json:"installed_at"`
}

// Owned reports whether version's folder is one Legato placed.
func (f Folder) Owned(version string) bool {
	if !ValidVersion(version) {
		return false
	}
	// A link named as a version is not one Legato placed, whatever it leads to.
	if info, err := os.Lstat(f.VersionDir(version)); err != nil || !info.IsDir() {
		return false
	}
	data, err := os.ReadFile(filepath.Join(f.VersionDir(version), markFile))
	if err != nil {
		return false
	}
	var m mark
	return json.Unmarshal(data, &m) == nil && m.Version == version
}

// Place moves a fetched release into version's folder, marked as Legato's.
// A folder already there that Legato placed is kept as it is (the fetched
// one is left for the caller to remove); one it did not place is ErrNotOurs.
func (f Folder) Place(fetched Fetched, version string) (string, error) {
	if !ValidVersion(version) {
		return "", fmt.Errorf("%q is not a version", version)
	}
	dest := f.VersionDir(version)
	if _, err := os.Lstat(dest); err == nil {
		if f.Owned(version) {
			return dest, nil
		}
		return "", fmt.Errorf("%s: %w", dest, ErrNotOurs)
	}
	data, err := json.Marshal(mark{Version: version, Asset: fetched.Asset, SHA256: fetched.SHA256, InstalledAt: time.Now().UTC()})
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(fetched.Dir, markFile), data, 0o444); err != nil {
		return "", err
	}
	if err := os.Rename(fetched.Dir, dest); err != nil {
		return "", err
	}
	return dest, nil
}

// Versions are the versions Legato placed, newest first.
func (f Folder) Versions() []string {
	entries, err := os.ReadDir(f.Root)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() && f.Owned(e.Name()) {
			out = append(out, e.Name())
		}
	}
	slices.SortFunc(out, func(a, b string) int {
		switch {
		case Newer(a, b):
			return -1
		case Newer(b, a):
			return 1
		}
		return 0
	})
	return out
}

// CurrentState is what current is now.
type CurrentState struct {
	// Exists is false when there is no current at all.
	Exists bool
	// Link is true for a link, false for a folder or file.
	Link bool
	// Target is the link as written; Resolved where it leads ("" when it
	// leads nowhere).
	Target, Resolved string
	// Version and Managed: current leads to a version Legato placed.
	Version string
	Managed bool
}

// Inspect reads current.
func (f Folder) Inspect() (CurrentState, error) {
	info, err := os.Lstat(f.Current())
	if errors.Is(err, fs.ErrNotExist) {
		return CurrentState{}, nil
	}
	if err != nil {
		return CurrentState{}, err
	}
	st := CurrentState{Exists: true, Link: info.Mode()&fs.ModeSymlink != 0}
	if !st.Link {
		st.Resolved = f.Current()
		return st, nil
	}
	st.Target, _ = os.Readlink(f.Current())
	if resolved, err := filepath.EvalSymlinks(f.Current()); err == nil {
		st.Resolved = resolved
	}
	root, err := filepath.EvalSymlinks(f.Root)
	if err == nil && st.Resolved != "" && filepath.Dir(st.Resolved) == root {
		if v := filepath.Base(st.Resolved); f.Owned(v) {
			st.Version, st.Managed = v, true
		}
	}
	return st, nil
}

// Switch points current at target by renaming a new link over it, so a
// reader finds either the old target or the new one, never neither. A
// target inside the folder is written relative to it. A current that is a
// folder is ErrCurrentIsFolder.
func (f Folder) Switch(target string) error {
	if info, err := os.Lstat(f.Current()); err == nil && info.IsDir() {
		return fmt.Errorf("%s: %w", f.Current(), ErrCurrentIsFolder)
	}
	target = filepath.Clean(target)
	value := target
	if filepath.Dir(target) == filepath.Clean(f.Root) {
		value = filepath.Base(target)
	}
	return ReplaceLink(f.Current(), value)
}

// ReplaceLink makes link point at target, replacing whatever link is there by
// renaming a new one over it. The folder holding link is made if missing.
// Replacing a folder fails.
func ReplaceLink(link, target string) error {
	dir := filepath.Dir(link)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp := filepath.Join(dir, "."+filepath.Base(link)+".link-"+randomSuffix())
	if err := os.Symlink(target, tmp); err != nil {
		return err
	}
	if err := os.Rename(tmp, link); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// MoveAside renames a path that is in the way (a hand-made folder) to a
// name beside it that no scan lists, and returns that name.
func MoveAside(path string) (string, error) {
	path = filepath.Clean(path)
	aside := filepath.Join(filepath.Dir(path), asidePrefix(path)+time.Now().UTC().Format("20060102T150405Z")+"-"+randomSuffix())
	return aside, os.Rename(path, aside)
}

// IsAside reports whether aside is a name MoveAside gives path.
func IsAside(aside, path string) bool {
	path = filepath.Clean(path)
	return filepath.Dir(filepath.Clean(aside)) == filepath.Dir(path) && strings.HasPrefix(filepath.Base(aside), asidePrefix(path))
}

func asidePrefix(path string) string {
	return "." + filepath.Base(path) + ".replaced-"
}

// Prune removes the versions Legato placed that keep does not name, and
// returns them. Each is renamed out of the way first, so it is never seen
// half removed.
func (f Folder) Prune(keep map[string]bool) ([]string, error) {
	var removed []string
	var errs []error
	for _, v := range f.Versions() {
		if keep[v] {
			continue
		}
		trash := filepath.Join(f.Root, ".trash-"+v+"-"+randomSuffix())
		if err := os.Rename(f.VersionDir(v), trash); err != nil {
			errs = append(errs, err)
			continue
		}
		if err := os.RemoveAll(trash); err != nil {
			errs = append(errs, err)
		}
		removed = append(removed, v)
	}
	return removed, errors.Join(errs...)
}

// Leftovers removes what an interrupted fetch or prune left: .fetch-* and
// .trash-* folders. Call it under the lock.
func (f Folder) Leftovers() {
	entries, err := os.ReadDir(f.Root)
	if err != nil {
		return
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".fetch-") || strings.HasPrefix(e.Name(), ".trash-") {
			_ = os.RemoveAll(filepath.Join(f.Root, e.Name()))
		}
	}
}

// State is what Legato remembers about the folder, beside the files.
type State struct {
	// Previous is the version a rollback returns to.
	Previous string `json:"previous,omitempty"`
	// Held is a version rolled back from, not installed again until a newer
	// one is out.
	Held string `json:"held,omitempty"`
	// Pinned is a build of the operator's that current points at instead
	// of a release; updates leave it alone.
	Pinned string `json:"pinned,omitempty"`
	// PinnedFrom is where current led before the pin, for unpin.
	PinnedFrom string `json:"pinned_from,omitempty"`
	// LastCheck, Latest and LatestURL are the last look at the releases.
	LastCheck time.Time `json:"last_check,omitzero"`
	Latest    string    `json:"latest,omitempty"`
	LatestURL string    `json:"latest_url,omitempty"`
	// CheckError is why the last look failed.
	CheckError string `json:"check_error,omitempty"`
	// Error is why the last install failed, ErrorVersion what it installed,
	// ErrorAt when.
	Error        string    `json:"error,omitempty"`
	ErrorVersion string    `json:"error_version,omitempty"`
	ErrorAt      time.Time `json:"error_at,omitzero"`
	// InstalledAt is when current last changed.
	InstalledAt time.Time `json:"installed_at,omitzero"`
}

func (f Folder) statePath() string { return filepath.Join(f.Root, ".legato-state.json") }

// ReadState reads the state; none is an empty State.
func (f Folder) ReadState() (State, error) {
	data, err := os.ReadFile(f.statePath())
	if errors.Is(err, fs.ErrNotExist) {
		return State{}, nil
	}
	if err != nil {
		return State{}, err
	}
	var st State
	if err := json.Unmarshal(data, &st); err != nil {
		return State{}, fmt.Errorf("reading %s: %w", f.statePath(), err)
	}
	return st, nil
}

// WriteState replaces the state by renaming a new file over it.
func (f Folder) WriteState(st State) error {
	if err := os.MkdirAll(f.Root, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	tmp := f.statePath() + "." + randomSuffix()
	if err := os.WriteFile(tmp, append(data, '\n'), 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, f.statePath()); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// Lock holds the folder's lock until the returned function is called. Every
// process that changes the folder (each Legato, the CLI) takes it.
func (f Folder) Lock() (func(), error) {
	if err := os.MkdirAll(f.Root, 0o755); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(filepath.Join(f.Root, ".legato.lock"), os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return nil, err
	}
	err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX)
	for errors.Is(err, syscall.EINTR) {
		err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX)
	}
	if err != nil {
		file.Close()
		return nil, err
	}
	return func() {
		_ = syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
		file.Close()
	}, nil
}

func randomSuffix() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
