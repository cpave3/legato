package clonehook

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"
	"syscall"
)

// Placement says what Place did with each file a hook wrote, by its path
// relative to the clone (with slashes).
type Placement struct {
	Placed  []string  `json:"placed,omitempty"`
	Skipped []Skipped `json:"skipped,omitempty"`
}

// Skipped is a file a hook wrote that was not put into the clone.
type Skipped struct {
	Name string `json:"name"`
	Why  string `json:"why"`
}

// maxFile is the largest file a hook may give a clone.
const maxFile = 64 << 20

// Place copies the regular files under from (a hook's out folder) into the
// clone at the same paths, mode 0600. Both are opened as roots, so nothing
// outside either is read or written. A file is written to a new name beside
// its place and renamed over it, so a link the branch committed there is
// replaced, never written through; one under a folder that is a link in the
// clone is refused, as is one in .git and one the clone's git would not
// ignore (it tracks it, or its .gitignore does not name it): what a hook
// gives is the operator's, and is never committed. A file the clone has and
// ignores is replaced. The error is one that kept Place from looking at the
// files at all.
func Place(ctx context.Context, from, clone string) (Placement, error) {
	var p Placement
	src, err := os.OpenRoot(from)
	if err != nil {
		return p, fmt.Errorf("opening the hook's folder: %w", err)
	}
	defer src.Close()
	dst, err := os.OpenRoot(clone)
	if err != nil {
		return p, fmt.Errorf("opening the clone: %w", err)
	}
	defer dst.Close()

	var names []string
	skip := func(name, why string) { p.Skipped = append(p.Skipped, Skipped{Name: name, Why: why}) }
	err = fs.WalkDir(src.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			skip(name, "could not be read")
			return nil
		case d.IsDir():
			return nil
		case !d.Type().IsRegular():
			skip(name, "not a regular file")
			return nil
		}
		names = append(names, name)
		return nil
	})
	if err != nil {
		return p, err
	}
	if len(names) == 0 {
		return p, nil
	}
	ignored, err := newIgnoreCheck(ctx, dst, clone)
	if err != nil {
		return p, err
	}
	defer ignored.Close()
	for _, name := range names {
		if why := placeable(ctx, dst, ignored, name); why != "" {
			skip(name, why)
			continue
		}
		if err := place(src, dst, name); err != nil {
			skip(name, err.Error())
			continue
		}
		p.Placed = append(p.Placed, name)
	}
	return p, nil
}

// placeable is "" for a file that may go into the clone, else why not.
func placeable(ctx context.Context, dst *os.Root, ignored *ignoreCheck, name string) string {
	if name == ".git" || strings.HasPrefix(name, ".git/") {
		return "inside .git"
	}
	parts := strings.Split(name, "/")
	for i := 1; i < len(parts); i++ {
		info, err := dst.Lstat(path.Join(parts[:i]...))
		if errors.Is(err, fs.ErrNotExist) {
			break
		}
		if err != nil {
			return "its folder in the clone could not be read"
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return "a folder on its path in the clone is a link"
		}
		if !info.IsDir() {
			return "a folder on its path in the clone is a file"
		}
	}
	if info, err := dst.Lstat(name); err == nil && info.IsDir() {
		return "the clone has a folder there"
	}
	if err := ignored.Check(ctx, name); err != nil {
		return err.Error()
	}
	return ""
}

// place copies one file: to a new name in its folder, then over its place.
func place(src, dst *os.Root, name string) error {
	in, err := src.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return errors.New("could not be read")
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return errors.New("not a regular file")
	}
	if info.Size() > maxFile {
		return fmt.Errorf("larger than %d MiB", maxFile>>20)
	}
	if dir := path.Dir(name); dir != "." {
		if err := dst.MkdirAll(dir, 0o755); err != nil {
			return errors.New("its folder could not be made in the clone")
		}
	}
	var random [6]byte
	_, _ = rand.Read(random[:])
	tmp := path.Join(path.Dir(name), "."+path.Base(name)+".legato-hook-"+hex.EncodeToString(random[:]))
	out, err := dst.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return errors.New("could not be written in the clone")
	}
	_, err = io.Copy(out, io.LimitReader(in, maxFile))
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = dst.Rename(tmp, name)
	}
	if err != nil {
		_ = dst.Remove(tmp)
		return errors.New("could not be written in the clone")
	}
	return nil
}
