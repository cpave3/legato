// Package obsidianvault keeps Markdown pages in a folder of an Obsidian
// vault, knowing nothing of Legato. Every operation opens the root (the
// folder inside the vault) with os.OpenRoot for that call alone, so nothing
// reaches outside it, an unmounted disk shows at once, and a root that
// appears later works. It never creates the vault or the root.
package obsidianvault

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Health states, in the order Health checks them.
const (
	StateVaultMissing  = "vault_missing"
	StateInvalidFolder = "invalid_folder"
	StateRootMissing   = "root_missing"
	StateNotReadable   = "not_readable"
	StateNotWritable   = "not_writable"
	StateOK            = "ok"
)

// Options are the caller's limits.
type Options struct {
	// MaxBytes is the largest page read or written; zero or less is no cap.
	MaxBytes int64
}

// Vault is a folder inside an Obsidian vault. It holds no handle.
type Vault struct {
	vault  string
	folder string
	opts   Options

	afterRead func()                                          // tests only: runs between reading and the second stat
	link      func(r *os.Root, oldname, newname string) error // os.Root.Link, unless a test has no hard links
}

// Health is whether the root can be used now, and if not, why.
type Health struct {
	State  string
	Detail string
}

// New names a root, folder inside vaultPath ("" for the vault itself). It
// does no I/O: Health and every operation look at the disk when called.
func New(vaultPath, folder string, opts Options) *Vault {
	return &Vault{vault: vaultPath, folder: folder, opts: opts, link: (*os.Root).Link}
}

// Health checks, in order: the vault is a folder, the vault path is
// absolute and the folder stays inside the vault, the folder exists
// (spelled exactly) and is a folder, it can be read, and this process may
// write in it. It never creates anything, not even a probe file.
func (v *Vault) Health() Health {
	h := v.health()
	if h.State != StateOK {
		return h
	}
	if err := writable(v.rootPath()); err != nil {
		return Health{State: StateNotWritable, Detail: fmt.Sprintf("%s: %v", v.rootPath(), err)}
	}
	return h
}

func (v *Vault) rootPath() string { return filepath.Join(v.vault, filepath.FromSlash(v.folder)) }

// health is Health without the write check.
func (v *Vault) health() Health {
	info, err := os.Stat(v.vault)
	if err != nil {
		return Health{State: StateVaultMissing, Detail: err.Error()}
	}
	if !info.IsDir() {
		return Health{State: StateVaultMissing, Detail: v.vault + " is not a folder"}
	}
	if !filepath.IsAbs(v.vault) {
		return Health{State: StateInvalidFolder, Detail: "the vault path is not absolute"}
	}
	if v.folder != "" {
		if _, err := segments(v.folder); err != nil {
			return Health{State: StateInvalidFolder, Detail: err.Error()}
		}
		if h := v.folderSpelledExactly(); h.State != StateOK {
			return h
		}
	}
	root := v.rootPath()
	info, err = os.Stat(root)
	if err != nil {
		return Health{State: StateRootMissing, Detail: err.Error()}
	}
	if !info.IsDir() {
		return Health{State: StateRootMissing, Detail: root + " is not a folder"}
	}
	if h := v.folderInsideVault(); h.State != StateOK {
		return h
	}
	if err := readable(root); err != nil {
		return Health{State: StateNotReadable, Detail: fmt.Sprintf("%s: %v", root, err)}
	}
	return Health{State: StateOK}
}

// folderSpelledExactly finds each segment of the folder setting in its
// parent byte for byte, so a case difference is root_missing even on a file
// system that ignores case.
func (v *Vault) folderSpelledExactly() Health {
	dir := v.vault
	for _, seg := range strings.Split(v.folder, "/") {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return Health{State: StateRootMissing, Detail: err.Error()}
		}
		found := false
		for _, e := range entries {
			if e.Name() == seg {
				found = true
				break
			}
		}
		if !found {
			return Health{State: StateRootMissing, Detail: fmt.Sprintf("%s has no %q", dir, seg)}
		}
		dir = filepath.Join(dir, seg)
	}
	return Health{State: StateOK}
}

// folderInsideVault resolves links and refuses a root outside the vault.
func (v *Vault) folderInsideVault() Health {
	realVault, err := filepath.EvalSymlinks(v.vault)
	if err != nil {
		return Health{State: StateVaultMissing, Detail: err.Error()}
	}
	realRoot, err := filepath.EvalSymlinks(v.rootPath())
	if err != nil {
		return Health{State: StateRootMissing, Detail: err.Error()}
	}
	rel, err := filepath.Rel(realVault, realRoot)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return Health{State: StateInvalidFolder, Detail: fmt.Sprintf("%s lies outside the vault", v.folder)}
	}
	return Health{State: StateOK}
}

// open opens the root for one operation; write also requires that this
// process may write in it. A root that cannot be used is a *RootError.
func (v *Vault) open(write bool) (*os.Root, error) {
	h := v.health()
	if h.State == StateOK && write {
		if err := writable(v.rootPath()); err != nil {
			h = Health{State: StateNotWritable, Detail: fmt.Sprintf("%s: %v", v.rootPath(), err)}
		}
	}
	if h.State != StateOK {
		return nil, &RootError{State: h.State, Detail: h.Detail}
	}
	vault, err := os.OpenRoot(v.vault)
	if err != nil {
		return nil, &RootError{State: StateVaultMissing, Detail: err.Error()}
	}
	defer vault.Close()
	name := v.folder
	if name == "" {
		name = "."
	}
	root, err := vault.OpenRoot(filepath.FromSlash(name))
	if err != nil {
		state := StateInvalidFolder
		if errors.Is(err, fs.ErrNotExist) {
			state = StateRootMissing
		}
		return nil, &RootError{State: state, Detail: err.Error()}
	}
	return root, nil
}
