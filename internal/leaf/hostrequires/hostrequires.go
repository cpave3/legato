// Package hostrequires reads what something in a folder (a managed hook, a
// plugin) needs from the host: files and folders, and commands on PATH. It
// checks what was written; whether each is there is not its question.
//
// It is a leaf package: it imports only the standard library, so any
// Legato package, an engine package included, may use it (see
// docs/adr/0001-stdlib-leaf-packages.md).
package hostrequires

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// Requires is what is needed from the host.
type Requires struct {
	// Paths are files and folders that are read.
	Paths []RequiredPath
	// Commands are names of commands on the host's PATH.
	Commands []string
}

// RequiredPath is a file or folder that is read.
type RequiredPath struct {
	// Name is the path's name in the manifest.
	Name string
	// As is the suffix of the variable that gives the path: Name
	// upper-cased, with _ for -.
	As string
	// Written is the path as the manifest writes it, Path the same with ~
	// expanded and cleaned. Links are not resolved.
	Written, Path string
}

// Raw is a manifest's requires as decoded.
type Raw struct {
	Paths []struct {
		Name string `yaml:"name"`
		Path string `yaml:"path"`
	} `yaml:"paths"`
	Commands []string `yaml:"commands"`
}

var (
	requiredName    = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	requiredCommand = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.+-]*$`)
)

// Parse checks a manifest's requires. variable is the prefix of the
// variables that give the paths, such as LEGATO_HOOK_PATH_, and allowed
// refuses a path for a reason of the caller's.
func Parse(raw Raw, variable string, allowed func(RequiredPath) error) (Requires, error) {
	var r Requires
	seen := map[string]bool{}
	for i, entry := range raw.Paths {
		p, err := requiredPath(strings.TrimSpace(entry.Name), strings.TrimSpace(entry.Path))
		if err == nil {
			err = allowed(p)
		}
		if err != nil {
			return Requires{}, fmt.Errorf("requires.paths[%d]: %w", i, err)
		}
		if seen[p.As] {
			return Requires{}, fmt.Errorf("requires.paths[%d]: the variable %s%s is used twice", i, variable, p.As)
		}
		seen[p.As] = true
		r.Paths = append(r.Paths, p)
	}
	for i, command := range raw.Commands {
		command = strings.TrimSpace(command)
		switch {
		case command == "":
			return Requires{}, fmt.Errorf("requires.commands[%d]: no command", i)
		case !requiredCommand.MatchString(command):
			return Requires{}, fmt.Errorf("requires.commands[%d]: %q must be a command's name, found on PATH: no folder, no arguments", i, command)
		case slices.Contains(r.Commands, command):
			return Requires{}, fmt.Errorf("requires.commands[%d]: %s is named twice", i, command)
		}
		r.Commands = append(r.Commands, command)
	}
	return r, nil
}

func requiredPath(name, written string) (RequiredPath, error) {
	p := RequiredPath{Name: name, Written: written, As: strings.ReplaceAll(strings.ToUpper(name), "-", "_")}
	switch {
	case name == "":
		return p, errors.New("no name")
	case !requiredName.MatchString(name):
		return p, fmt.Errorf("the name %q must be letters, digits, _ and -", name)
	case written == "":
		return p, errors.New("no path")
	case strings.ContainsFunc(written, unicode.IsControl):
		return p, errors.New("the path has a control character")
	}
	expanded, err := expandHome(written)
	if err != nil {
		return p, err
	}
	p.Path = expanded
	return p, nil
}

// expandHome is an absolute path, or one in the home folder (~, ~/...),
// made absolute and cleaned.
func expandHome(path string) (string, error) {
	if path == "~" || strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("expanding ~: %w", err)
		}
		return filepath.Join(home, path[1:]), nil
	}
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("the path %q must be absolute or start with ~/", path)
	}
	return filepath.Clean(path), nil
}

// Inside reports whether path is dir or in it, as written or where links
// lead.
func Inside(dir, path string) bool {
	return within(path, filepath.Clean(dir)) || within(resolved(path), resolved(dir))
}

func within(path, dir string) bool {
	return path == dir || strings.HasPrefix(path, strings.TrimSuffix(dir, "/")+"/")
}

// resolved follows a path's links; a path that does not exist stays as it is.
func resolved(path string) string {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	return filepath.Clean(path)
}
