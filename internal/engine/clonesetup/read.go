package clonesetup

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/cpave3/legato/internal/leaf/regularfile"
)

// maxSetupFile is the largest setup file read.
const maxSetupFile = 1 << 20

// readFile reads one file of a folder; a missing one is fs.ErrNotExist.
type readFile func(dir, name string) ([]byte, error)

// readInside reads a file of a clone, which may be an agent's: never through
// a link out of it, and never waiting for anything but a regular file.
func readInside(dir, name string) ([]byte, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	f, err := root.OpenFile(filepath.FromSlash(name), os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() {
		return nil, errors.Join(err, fmt.Errorf("%s: %w", name, regularfile.ErrNotRegular))
	}
	return readBounded(f, name)
}

// readPrimary reads a file of the main checkout, the operator's own, who may
// keep it elsewhere behind a link.
func readPrimary(dir, name string) ([]byte, error) {
	f, err := regularfile.Open(filepath.Join(dir, name))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return readBounded(f, name)
}

func readBounded(f io.Reader, name string) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(f, maxSetupFile+1))
	if err == nil && len(data) > maxSetupFile {
		return nil, fmt.Errorf("%s is larger than %d bytes", name, maxSetupFile)
	}
	return data, err
}

// Status is how the commands of the setup of the clone at dir ended, as left
// in its .git: "" when they have not.
func Status(dir string) string {
	data, err := readInside(dir, ".git/legato-setup.status")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}
