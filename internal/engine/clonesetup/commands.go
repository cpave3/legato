package clonesetup

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// commandsFile holds, in a clone's .git, the commands of the main checkout's
// setup, for a clone with no setup file of its own.
const commandsFile = "legato-setup.json"

type givenCommands struct {
	File string   `json:"file"`
	Run  []string `json:"run"`
}

// GiveCommands leaves the commands of the main checkout's setup in the
// clone's .git, where LoadCommands finds them. The clone may be an agent's:
// nothing outside it is written, whatever is in its .git.
func GiveCommands(clone string, s Setup) error {
	root, err := os.OpenRoot(clone)
	if err != nil {
		return err
	}
	defer root.Close()
	data, err := json.Marshal(givenCommands{File: s.File, Run: s.Run})
	if err != nil {
		return err
	}
	// Written beside its place and renamed there, so that nothing already
	// there is opened.
	path := filepath.Join(".git", commandsFile)
	next := path + ".new"
	_ = root.Remove(next)
	f, err := root.OpenFile(next, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = root.Remove(next)
		return err
	}
	return root.Rename(next, path)
}

// LoadCommands is Load for the commands to run in the clone at dir: those of
// its own setup file, else those GiveCommands left there. ErrNoSetup when it
// has neither.
func LoadCommands(dir string) (Setup, error) {
	s, err := Load(dir)
	if !errors.Is(err, ErrNoSetup) {
		return s, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return Setup{}, err
	}
	defer root.Close()
	f, err := root.OpenFile(filepath.Join(".git", commandsFile), os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return Setup{}, ErrNoSetup
	}
	if err != nil {
		return Setup{}, err
	}
	defer f.Close()
	var given givenCommands
	if err := json.NewDecoder(io.LimitReader(f, 1<<20)).Decode(&given); err != nil {
		return Setup{}, fmt.Errorf("%s: %w", commandsFile, err)
	}
	return Setup{File: given.File, Run: given.Run}, nil
}
