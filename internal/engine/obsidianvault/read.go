package obsidianvault

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"strings"
	"syscall"
)

// Page is a page as read: its real path, exact bytes (frontmatter
// included), version and change key.
type Page struct {
	Path    string
	Bytes   []byte
	Version string
	Key     ChangeKey
}

// Read resolves a path and reads the page. It stats, reads, then stats
// again; a file that moved in between is ErrUnstable, with no retry here.
// A file over MaxBytes is *TooLargeError.
func (v *Vault) Read(path string) (Page, error) {
	segs, err := pagePath(path)
	if err != nil {
		return Page{}, err
	}
	root, err := v.open(false)
	if err != nil {
		return Page{}, err
	}
	defer root.Close()
	real, err := resolve(root, segs)
	if err != nil {
		return Page{}, err
	}
	return v.readPage(root, real)
}

// readPage reads a resolved page.
func (v *Vault) readPage(root *os.Root, real string) (Page, error) {
	name := osName(real)
	before, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return Page{}, ErrNotFound
	}
	if err != nil {
		return Page{}, err
	}
	if !before.Mode().IsRegular() {
		return Page{}, ErrNotFound
	}
	if err := v.checkSize(before.Size()); err != nil {
		return Page{}, err
	}
	key := keyOf(before)
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return Page{}, ErrUnstable
	}
	if err != nil {
		return Page{}, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return Page{}, err
	}
	if !opened.Mode().IsRegular() || keyOf(opened) != key {
		return Page{}, ErrUnstable
	}
	var r io.Reader = f
	if v.opts.MaxBytes > 0 {
		r = io.LimitReader(f, v.opts.MaxBytes+1)
	}
	b, err := io.ReadAll(r)
	if err != nil {
		return Page{}, err
	}
	if v.afterRead != nil {
		v.afterRead()
	}
	after, err := root.Lstat(name)
	if err != nil || keyOf(after) != key || int64(len(b)) != key.Size {
		return Page{}, ErrUnstable
	}
	return Page{Path: real, Bytes: b, Version: version(b), Key: key}, nil
}

// checkSize refuses a size over MaxBytes.
func (v *Vault) checkSize(size int64) error {
	if v.opts.MaxBytes > 0 && size > v.opts.MaxBytes {
		return &TooLargeError{Size: size, Limit: v.opts.MaxBytes}
	}
	return nil
}

// osName is the name os.Root takes for a real /-separated path.
func osName(real string) string {
	return strings.ReplaceAll(real, "/", string(os.PathSeparator))
}
