package obsidianvault

import (
	"errors"
	"io/fs"
	"os"
	"strings"
)

// Replace writes over a page, but only if it is still the version expected.
// A case or NFD variant of the path acts on the real file. The new bytes go
// to a temporary file first; the page is read and hashed again immediately
// before the temporary file is renamed over it, and a hash other than
// expected is *ConflictError with what is on disk now. A write by another
// program in the moment between that hash and the rename is lost (a rename
// cannot compare and swap); that window is accepted, and Obsidian Sync's
// version history keeps such a write. The page keeps its mode. A missing
// page is ErrNotFound.
func (v *Vault) Replace(path string, content []byte, expected string) (Written, error) {
	if err := v.checkSize(int64(len(content))); err != nil {
		return Written{}, err
	}
	segs, err := pagePath(path)
	if err != nil {
		return Written{}, err
	}
	root, err := v.open(true)
	if err != nil {
		return Written{}, err
	}
	defer root.Close()
	real, err := resolve(root, segs)
	if err != nil {
		return Written{}, err
	}
	return v.replace(root, real, content, expected)
}

// replace writes over a resolved page whose version must be expected.
func (v *Vault) replace(root *os.Root, real string, content []byte, expected string) (Written, error) {
	name := osName(real)
	info, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return Written{}, ErrNotFound
	}
	if err != nil {
		return Written{}, err
	}
	if !info.Mode().IsRegular() {
		return Written{}, ErrNotFound
	}
	if err := v.checkSize(info.Size()); err != nil {
		return Written{}, err
	}
	dir := strings.Split(real, "/")
	dir = dir[:len(dir)-1]
	tmp, err := writeTemp(root, dir, content, info.Mode().Perm())
	if err != nil {
		return Written{}, err
	}
	current, err := v.readPage(root, real)
	if err == nil && current.Version != expected {
		err = &ConflictError{Version: current.Version, Bytes: current.Bytes}
	}
	if err == nil {
		err = root.Rename(tmp, name)
	}
	if err != nil {
		_ = root.Remove(tmp)
		return Written{}, err
	}
	syncDir(root, dir)
	after, err := root.Lstat(name)
	if err != nil {
		return Written{}, err
	}
	return Written{Path: real, Version: version(content), Key: keyOf(after)}, nil
}
