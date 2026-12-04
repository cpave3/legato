// Package clonesetup reads how a repository wants a fresh clone made ready
// (its dependencies installed) and runs the commands. The steps come from
// the repository's own .legato.toml, else from the post_create hooks of its
// .yggdrasil.toml. It knows nothing of Legato beyond the names of those
// files. The files a file asks to copy or link from a main checkout are read
// only so a caller can say they are no longer given: a branch must not
// choose which of the operator's files reach a clone.
package clonesetup

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

// The files a repository describes its setup in, in the order they are
// looked for.
const (
	LegatoFile    = ".legato.toml"
	YggdrasilFile = ".yggdrasil.toml"
)

// ErrNoSetup is a repository with neither file.
var ErrNoSetup = errors.New("the repository has no " + LegatoFile + " or " + YggdrasilFile)

// Setup is what makes a fresh clone ready.
type Setup struct {
	// File is the file it was read from.
	File string
	// Run are shell commands, run in order in the clone.
	Run []string
	// Copy and Link are paths, relative to the clone, of files the file
	// asks to take from the repository's main checkout. Nothing gives them
	// any more; they are read to say so.
	Copy []string
	Link []string
}

type legatoFile struct {
	Setup struct {
		Run  []string `toml:"run"`
		Copy []string `toml:"copy"`
		Link []string `toml:"link"`
	} `toml:"setup"`
}

type yggdrasilFile struct {
	Provision struct {
		Copy []string `toml:"copy"`
		Link []string `toml:"link"`
	} `toml:"provision"`
	Hooks struct {
		PostCreate []string `toml:"post_create"`
	} `toml:"hooks"`
}

// Load reads the setup of the clone at dir: its .legato.toml, else its
// .yggdrasil.toml (whose post_create hooks are the commands, and whose
// other sections are left alone). ErrNoSetup when it has neither.
func Load(dir string) (Setup, error) {
	data, err := os.ReadFile(filepath.Join(dir, LegatoFile))
	if err == nil {
		var f legatoFile
		dec := toml.NewDecoder(bytes.NewReader(data))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&f); err != nil {
			return Setup{}, fmt.Errorf("%s: %w", LegatoFile, err)
		}
		return checked(Setup{File: LegatoFile, Run: f.Setup.Run, Copy: f.Setup.Copy, Link: f.Setup.Link})
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return Setup{}, err
	}
	data, err = os.ReadFile(filepath.Join(dir, YggdrasilFile))
	if errors.Is(err, fs.ErrNotExist) {
		return Setup{}, ErrNoSetup
	}
	if err != nil {
		return Setup{}, err
	}
	var f yggdrasilFile
	if err := toml.Unmarshal(data, &f); err != nil {
		return Setup{}, fmt.Errorf("%s: %w", YggdrasilFile, err)
	}
	return checked(Setup{File: YggdrasilFile, Run: f.Hooks.PostCreate, Copy: f.Provision.Copy, Link: f.Provision.Link})
}

// checked refuses a file to copy or link that is not inside the clone.
func checked(s Setup) (Setup, error) {
	for _, paths := range [][]string{s.Copy, s.Link} {
		for _, p := range paths {
			if err := relative(p); err != nil {
				return Setup{}, fmt.Errorf("%s: %w", s.File, err)
			}
		}
	}
	return s, nil
}

func relative(p string) error {
	clean := filepath.Clean(p)
	if p == "" || filepath.IsAbs(p) || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return fmt.Errorf("%q is not a path inside the repository", p)
	}
	return nil
}
