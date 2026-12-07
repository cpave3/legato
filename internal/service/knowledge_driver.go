package service

import (
	"errors"

	"github.com/cpave3/legato/internal/engine/obsidianmd"
	"github.com/cpave3/legato/internal/engine/obsidianvault"
)

// KnowledgeDriver is what stores the knowledge base's pages: the seam
// between the knowledge service and a driver (Obsidian in v1). Paths are
// /-separated and relative to the knowledge root, with or without ".md";
// the paths it returns are the real ones. Its errors are *KnowledgeError,
// except ErrKnowledgeUnstable, which the service retries.
type KnowledgeDriver interface {
	// Scan says how the root differs from the change keys known by path.
	Scan(known map[string]string) (KnowledgeScan, error)
	Read(path string) (KnowledgeFile, error)
	// Create writes a new page and never over one that exists.
	Create(path string, content []byte) (KnowledgeFile, error)
	// Replace writes over a page that is still the version expected.
	Replace(path string, content []byte, expected string) (KnowledgeFile, error)
	// Update changes a page in place (an append); before is the version
	// fn's change was made on.
	Update(path string, fn func(current []byte) ([]byte, error)) (before string, written KnowledgeFile, err error)
	Health() KnowledgeDriverHealth
	// Resolve is the real path of the page a path names (a case or NFD
	// variant included), page_not_found when there is none.
	Resolve(path string) (string, error)
}

// KnowledgeFile is a page as read or written. Bytes is empty for a write.
type KnowledgeFile struct {
	Path    string
	Bytes   []byte
	Version string
	Key     KnowledgeChangeKey
}

// KnowledgeChangeKey is what a stat says of a page; String is the stable
// form the index keeps.
type KnowledgeChangeKey struct {
	Size, ModTimeNs, ChangeTimeNs int64
	Inode                         uint64
	String                        string
}

// KnowledgeScan is how the root differs from what the caller knew.
type KnowledgeScan struct {
	New, Changed []KnowledgeScanned
	Gone         []string
	Skipped      []KnowledgeSkip
}

// KnowledgeScanned is a page a scan found.
type KnowledgeScanned struct {
	Path string
	Key  KnowledgeChangeKey
}

// KnowledgeSkip is something a scan passed over, and why.
type KnowledgeSkip struct {
	Path, Reason string
}

// KnowledgeDriverHealth is whether the root can be used now: State is the
// driver's (ok when it can), Detail why not.
type KnowledgeDriverHealth struct {
	State, Detail string
}

// ErrKnowledgeUnstable: the page changed while it was read.
var ErrKnowledgeUnstable = errors.New("the page is being written; try again")

// knowledgeMaxBytes is the largest page the knowledge base reads or writes.
const knowledgeMaxBytes = 1 << 20

// obsidianDriver is the Obsidian driver: thin adapters of the vault
// engine's operations of the same names.
type obsidianDriver struct {
	vault *obsidianvault.Vault
}

func newObsidianDriver(vault, folder string) KnowledgeDriver {
	return obsidianDriver{vault: obsidianvault.New(vault, folder, obsidianvault.Options{MaxBytes: knowledgeMaxBytes})}
}

func (d obsidianDriver) Scan(known map[string]string) (KnowledgeScan, error) {
	keys := make(map[string]obsidianvault.ChangeKey, len(known))
	for path, s := range known {
		// A key that does not parse (a row whose key was never known) is
		// left out, so its page comes back as new.
		if key, err := obsidianvault.ParseChangeKey(s); err == nil {
			keys[path] = key
		}
	}
	result, err := d.vault.Scan(keys)
	if err != nil {
		return KnowledgeScan{}, obsidianError(err)
	}
	scan := KnowledgeScan{New: scannedFiles(result.New), Changed: scannedFiles(result.Changed), Gone: result.Gone}
	for _, skip := range result.Skipped {
		scan.Skipped = append(scan.Skipped, KnowledgeSkip{Path: skip.Path, Reason: skip.Reason})
	}
	return scan, nil
}

func scannedFiles(files []obsidianvault.File) []KnowledgeScanned {
	out := make([]KnowledgeScanned, 0, len(files))
	for _, f := range files {
		out = append(out, KnowledgeScanned{Path: f.Path, Key: changeKey(f.Key)})
	}
	return out
}

func (d obsidianDriver) Read(path string) (KnowledgeFile, error) {
	page, err := d.vault.Read(path)
	if err != nil {
		return KnowledgeFile{}, obsidianError(err)
	}
	return KnowledgeFile{Path: page.Path, Bytes: page.Bytes, Version: page.Version, Key: changeKey(page.Key)}, nil
}

func (d obsidianDriver) Create(path string, content []byte) (KnowledgeFile, error) {
	w, err := d.vault.Create(path, content)
	if err != nil {
		return KnowledgeFile{}, obsidianError(err)
	}
	return writtenFile(w), nil
}

func (d obsidianDriver) Replace(path string, content []byte, expected string) (KnowledgeFile, error) {
	w, err := d.vault.Replace(path, content, expected)
	if err != nil {
		return KnowledgeFile{}, obsidianError(err)
	}
	return writtenFile(w), nil
}

func (d obsidianDriver) Update(path string, fn func([]byte) ([]byte, error)) (string, KnowledgeFile, error) {
	before, w, err := d.vault.Update(path, fn)
	if err != nil {
		return "", KnowledgeFile{}, obsidianError(err)
	}
	return before, writtenFile(w), nil
}

func (d obsidianDriver) Health() KnowledgeDriverHealth {
	h := d.vault.Health()
	return KnowledgeDriverHealth{State: h.State, Detail: h.Detail}
}

func (d obsidianDriver) Resolve(path string) (string, error) {
	real, err := d.vault.Resolve(path)
	if err != nil {
		return "", obsidianError(err)
	}
	return real, nil
}

func writtenFile(w obsidianvault.Written) KnowledgeFile {
	return KnowledgeFile{Path: w.Path, Version: w.Version, Key: changeKey(w.Key)}
}

func changeKey(k obsidianvault.ChangeKey) KnowledgeChangeKey {
	return KnowledgeChangeKey{Size: k.Size, ModTimeNs: k.ModTimeNs, ChangeTimeNs: k.ChangeTimeNs, Inode: k.Inode, String: k.String()}
}

// obsidianError maps the vault engine's errors to the knowledge codes. An
// error it does not know is returned as it is.
func obsidianError(err error) error {
	var (
		root      *obsidianvault.RootError
		exists    *obsidianvault.ExistsError
		conflict  *obsidianvault.ConflictError
		name      *obsidianvault.NameError
		ambiguous *obsidianvault.AmbiguousError
		tooLarge  *obsidianvault.TooLargeError
	)
	switch {
	case errors.As(err, &root):
		return &KnowledgeError{Code: KnowledgeUnavailable, Message: root.Detail, state: root.State}
	case errors.Is(err, obsidianvault.ErrNotFound):
		return knowledgeErr(KnowledgePageNotFound, "no page at that path")
	case errors.Is(err, obsidianvault.ErrUnstable):
		return ErrKnowledgeUnstable
	case errors.As(err, &exists):
		return &KnowledgeError{Code: KnowledgePageExists, Message: "edit or append, or choose another name", Path: exists.Path, Version: exists.Version}
	case errors.As(err, &conflict):
		return &KnowledgeError{Code: KnowledgeVersionConflict, Message: "the page changed since that version", Version: conflict.Version, Body: pageBody(obsidianmd.Parse(conflict.Bytes), conflict.Bytes)}
	case errors.As(err, &name):
		return knowledgeErr(name.Rule, name.Detail)
	case errors.As(err, &ambiguous):
		return knowledgeErr(KnowledgeAmbiguousPath, ambiguous.Error())
	case errors.As(err, &tooLarge):
		return knowledgeErr(KnowledgePageTooLarge, tooLarge.Error())
	}
	return err
}
