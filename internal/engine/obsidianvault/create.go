package obsidianvault

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"strings"
	"syscall"
	"time"
)

// Written is a page as a write left it.
type Written struct {
	Path    string
	Version string
	Key     ChangeKey
}

const (
	tmpPrefix = ".legato-tmp-"
	staleTmp  = time.Hour
)

// Create writes a new page. A page whose name folds equal to the path's
// (a case or NFD variant, in any segment) is *ExistsError, and Legato
// never makes a second spelling: the folders along the path are used as
// they are spelled on disk, and only missing ones are made, with the root
// folder's exact permission bits. New names follow the name rules and are
// written in NFC.
//
// The page is written to a hidden temporary file in its folder, flushed,
// given the root's permission bits without the execute bits, then linked
// into place with os.Root.Link, which fails if the name exists. On a file
// system without hard links (EPERM, ENOTSUP, EXDEV) it checks that the
// name is free and renames the temporary file into place instead (see the
// package doc). No temporary file is left behind. Once the page is in
// place, Create succeeds even if flushing the folder fails.
func (v *Vault) Create(path string, content []byte) (Written, error) {
	if err := v.checkSize(int64(len(content))); err != nil {
		return Written{}, err
	}
	segs, err := pagePath(path)
	if err != nil {
		return Written{}, err
	}
	final := segs[len(segs)-1]
	if err := checkNewName(final, true); err != nil {
		return Written{}, err
	}
	root, err := v.open(true)
	if err != nil {
		return Written{}, err
	}
	defer root.Close()
	rootInfo, err := root.Stat(".")
	if err != nil {
		return Written{}, err
	}
	perm := rootInfo.Mode().Perm()

	dir, missing, err := folderFor(root, segs[:len(segs)-1])
	if err != nil {
		return Written{}, err
	}
	for _, seg := range missing {
		if err := checkNewName(seg, false); err != nil {
			return Written{}, err
		}
	}
	if len(missing) == 0 {
		if err := v.free(root, dir, final); err != nil {
			return Written{}, err
		}
	}
	for _, seg := range missing {
		dir = append(dir, seg)
		if err := mkdir(root, osPath(dir), perm); err != nil {
			return Written{}, err
		}
	}
	// codeeval-ignore lost-errors/error-to-success: clearing stale temporary files is housekeeping; a folder that cannot be listed now fails the write below or is cleared by a later scan.
	if entries, err := readDir(root, dir); err == nil {
		removeStale(root, dir, entries)
	}

	target := joinReal(dir, final)
	tmp, err := writeTemp(root, dir, content, perm&^0o111)
	if err != nil {
		return Written{}, err
	}
	if err := v.place(root, dir, final, tmp, target); err != nil {
		_ = root.Remove(tmp)
		return Written{}, err
	}
	// codeeval-ignore lost-errors/log-and-continue: the page exists now, so a temporary name left behind does not undo it; a later scan or create removes it once stale.
	_ = root.Remove(tmp)
	syncDir(root, dir)
	info, err := root.Lstat(osName(target))
	if err != nil {
		return Written{}, err
	}
	return Written{Path: target, Version: version(content), Key: keyOf(info)}, nil
}

// folderFor walks the folders of a new page: each found by its exact
// spelling, else the one entry that folds equal. It returns the real
// segments found and the (NFC) segments still to make. A link along the
// way is ErrNotFound; a file is *NameError.
func folderFor(root *os.Root, segs []string) (found, missing []string, err error) {
	for i, seg := range segs {
		entries, err := readDir(root, found)
		if err != nil {
			return nil, nil, err
		}
		entry, err := pick(entries, seg, found)
		if err != nil {
			return nil, nil, err
		}
		if entry == nil {
			return found, segs[i:], nil
		}
		real := joinReal(found, entry.Name())
		switch {
		case entry.Type()&fs.ModeSymlink != 0:
			return nil, nil, ErrNotFound
		case entry.Type().IsRegular():
			return nil, nil, &NameError{Rule: RuleInvalidPath, Detail: real + " is a file"}
		case !entry.IsDir():
			return nil, nil, &NameError{Rule: RuleInvalidPath, Detail: real + " is not a folder"}
		}
		found = append(found, entry.Name())
	}
	return found, nil, nil
}

// free refuses a page name that something in the folder already folds
// equal to, as *ExistsError naming it: the exact spelling if there is one,
// else the first in sorted order.
func (v *Vault) free(root *os.Root, dir []string, final string) error {
	entries, err := readDir(root, dir)
	if err != nil {
		return err
	}
	exact, folded := matches(entries, final)
	if exact == nil && len(folded) == 0 {
		return nil
	}
	if exact == nil {
		exact = folded[0]
	}
	real := joinReal(dir, exact.Name())
	if !exact.Type().IsRegular() {
		return &ExistsError{Path: real}
	}
	page, err := v.readPage(root, real)
	if err != nil {
		// Too large, or changing: it exists all the same.
		return &ExistsError{Path: real}
	}
	return &ExistsError{Path: real, Version: page.Version}
}

// place puts the temporary file at target, never over something there.
func (v *Vault) place(root *os.Root, dir []string, final, tmp, target string) error {
	err := v.link(root, tmp, osName(target))
	switch {
	case err == nil:
		return nil
	case errors.Is(err, syscall.EEXIST):
		return v.existing(root, dir, final, target)
	case !noHardLinks(err):
		return err
	}
	if _, err := root.Lstat(osName(target)); !errors.Is(err, fs.ErrNotExist) {
		return v.existing(root, dir, final, target)
	}
	return root.Rename(tmp, osName(target))
}

// existing is the *ExistsError for a name the file system says is taken.
// When no entry folds equal (the file system folds names its own way), it
// names the path that was to be written.
func (v *Vault) existing(root *os.Root, dir []string, final, target string) error {
	if err := v.free(root, dir, final); err != nil {
		return err
	}
	return &ExistsError{Path: target}
}

// noHardLinks says a link failed because the file system has none.
func noHardLinks(err error) bool {
	return errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.ENOTSUP) ||
		errors.Is(err, syscall.EOPNOTSUPP) || errors.Is(err, syscall.EXDEV)
}

// mkdir makes a folder with exactly perm, whatever the umask.
func mkdir(root *os.Root, name string, perm fs.FileMode) error {
	if err := root.Mkdir(name, perm); err != nil {
		return err
	}
	return root.Chmod(name, perm)
}

// writeTemp writes content to a new hidden file in dir, flushed, with
// exactly perm. It returns the file's os.Root name.
func writeTemp(root *os.Root, dir []string, content []byte, perm fs.FileMode) (string, error) {
	var random [8]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", err
	}
	name := osName(joinReal(dir, tmpPrefix+hex.EncodeToString(random[:])))
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return "", err
	}
	_, err = f.Write(content)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = root.Chmod(name, perm)
	}
	if err != nil {
		_ = root.Remove(name)
		return "", fmt.Errorf("writing %s: %w", path.Base(name), err)
	}
	return name, nil
}

// removeStale removes temporary files a crash left in dir over an hour
// ago (by their modification time), so they never sync to other devices.
// Failures are ignored: the next pass tries again.
func removeStale(root *os.Root, dir []string, entries []fs.DirEntry) {
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), tmpPrefix) || !e.Type().IsRegular() {
			continue
		}
		name := osName(joinReal(dir, e.Name()))
		info, err := root.Lstat(name)
		if err != nil || !info.Mode().IsRegular() || time.Since(info.ModTime()) < staleTmp {
			continue
		}
		_ = root.Remove(name)
	}
}

// syncDir flushes a folder, so a rename or link in it survives a crash.
// It is best effort: some file systems refuse it on a folder.
func syncDir(root *os.Root, dir []string) {
	f, err := root.Open(osPath(dir))
	// codeeval-ignore lost-errors/error-to-success: the flush is best effort (some file systems refuse it on a folder) and the write it follows has already succeeded.
	if err != nil {
		return
	}
	_ = f.Sync()
	_ = f.Close()
}
