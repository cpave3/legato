// Package plugins reads a folder of plugins: one folder per plugin, each
// holding a PLUGIN.yaml manifest that says what the plugin adds and which
// actions its page may ask for, beside the page and the actions' programs.
// It checks every manifest in full and knows nothing of Legato or of how an
// action runs. See docs/ai/plugins.md.
package plugins

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"syscall"

	"github.com/cpave3/legato/internal/leaf/hostrequires"
	"github.com/cpave3/legato/internal/leaf/inlinehtml"
	"github.com/cpave3/legato/internal/leaf/subfolders"
	"gopkg.in/yaml.v3"
)

// FileName is the manifest that makes a folder a plugin.
const FileName = "PLUGIN.yaml"

// PathVariable is the prefix of the variables that give an action the paths
// its plugin requires.
const PathVariable = "LEGATO_PLUGIN_PATH_"

// An action's time limit, in seconds: what one gets that names none, and
// the most it may name.
const (
	DefaultTimeout = 120
	MaxTimeout     = 600
)

const (
	maxNameLength  = 64
	maxLabelLength = 24
	maxFile        = 8 << 20
	maxPage        = 24 << 20
)

// Plugin is one folder of a plugins folder.
type Plugin struct {
	// Name is the folder's name, which the manifest's name must equal.
	Name        string
	Description string
	// Path is the folder as listed: a link to a plugin stays a link.
	Path string
	// Button is the button the plugin adds to an agent's view.
	Button Button
	// Actions are what the plugin's page may ask Legato to run, by name.
	Actions map[string]Action
	// Requires is what the actions need from the host.
	Requires hostrequires.Requires
	// Err says why the plugin cannot be used; empty when it can. A plugin
	// with an error has only its Name and Path, and its Description when
	// read.
	Err string
}

// ActionNames are the plugin's actions, sorted.
func (p Plugin) ActionNames() []string {
	names := make([]string, 0, len(p.Actions))
	for name := range p.Actions {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Button opens a plugin's page in a modal.
type Button struct {
	Label string
	// Page is the HTML file the modal shows, a slash path in the folder.
	Page string
}

// Action is a command a plugin's page may ask for.
type Action struct {
	// Command is a program and its first arguments: a path in the folder
	// starting with ./, or a command's name found on PATH.
	Command []string
	// Timeout is in seconds.
	Timeout int
	Args    map[string]Arg
}

// namePattern is the skills' rule for a folder's name; an action's is the
// same.
var namePattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

var commandName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.+-]*$`)

// Scan lists the plugins in dir, sorted by name. A folder that is not a
// usable plugin is listed with its Err; files, and folders whose names start
// with a dot, are not listed. A dir that does not exist holds no plugins.
func Scan(dir string) ([]Plugin, error) {
	names, err := subfolders.List(dir)
	if err != nil {
		return nil, err
	}
	list := make([]Plugin, 0, len(names))
	for _, name := range names {
		list = append(list, read(dir, name))
	}
	return list, nil
}

func read(dir, name string) Plugin {
	folder := filepath.Join(dir, name)
	plugin := Plugin{Name: name, Path: folder}
	if len(name) > maxNameLength || !namePattern.MatchString(name) {
		plugin.Err = fmt.Sprintf("the folder's name must be lowercase letters, digits and hyphens, at most %d characters", maxNameLength)
		return plugin
	}
	content, err := os.ReadFile(filepath.Join(folder, FileName))
	if errors.Is(err, os.ErrNotExist) {
		plugin.Err = "no " + FileName + " in the folder"
		return plugin
	}
	if err != nil {
		plugin.Err = fmt.Sprintf("reading %s: %v", FileName, err)
		return plugin
	}
	parsed, err := parse(dir, name, content)
	if err != nil {
		plugin.Err = fmt.Sprintf("%s: %v", FileName, err)
		plugin.Description = parsed.Description
		return plugin
	}
	parsed.Name, parsed.Path = name, folder
	if _, err := readIn(folder, parsed.Button.Page); err != nil {
		plugin.Err = fmt.Sprintf("%s: adds.agent_button.page: %v", FileName, err)
		plugin.Description = parsed.Description
		return plugin
	}
	return parsed
}

type manifest struct {
	Name        string               `yaml:"name"`
	Description string               `yaml:"description"`
	Adds        rawAdds              `yaml:"adds"`
	Requires    hostrequires.Raw     `yaml:"requires"`
	Actions     map[string]rawAction `yaml:"actions"`
}

type rawAdds struct {
	AgentButton *struct {
		Label string `yaml:"label"`
		Page  string `yaml:"page"`
	} `yaml:"agent_button"`
}

type rawAction struct {
	Command []string          `yaml:"command"`
	Timeout *int              `yaml:"timeout"`
	Args    map[string]rawArg `yaml:"args"`
}

type rawArg struct {
	Type     string   `yaml:"type"`
	Required bool     `yaml:"required"`
	Choices  []string `yaml:"choices"`
}

// parse checks a manifest in full. On an error the Plugin holds what could
// be read, for the operator. dir is the plugins folder.
func parse(dir, folder string, content []byte) (Plugin, error) {
	var m manifest
	decoder := yaml.NewDecoder(bytes.NewReader(content))
	decoder.KnownFields(true)
	if err := decoder.Decode(&m); err != nil {
		return Plugin{}, fmt.Errorf("not a valid manifest: %v", err)
	}
	plugin := Plugin{Description: strings.TrimSpace(m.Description)}
	switch {
	case m.Name == "":
		return plugin, errors.New("no name")
	case m.Name != folder:
		return plugin, fmt.Errorf("the name %q is not the folder's name", m.Name)
	case plugin.Description == "":
		return plugin, errors.New("no description")
	}
	var err error
	if plugin.Button, err = button(m.Adds); err != nil {
		return plugin, err
	}
	plugin.Requires, err = hostrequires.Parse(m.Requires, PathVariable, func(p hostrequires.RequiredPath) error {
		if hostrequires.Inside(dir, p.Path) {
			return fmt.Errorf("%s is inside the plugins folder: an action gets its own plugin's folder without asking, and no other", p.Written)
		}
		return nil
	})
	if err != nil {
		return plugin, err
	}
	plugin.Actions, err = actions(m.Actions)
	return plugin, err
}

func button(adds rawAdds) (Button, error) {
	raw := adds.AgentButton
	if raw == nil {
		return Button{}, errors.New("adds: no agent_button, the one thing a plugin can add")
	}
	b := Button{Label: strings.TrimSpace(raw.Label), Page: path.Clean(strings.TrimSpace(raw.Page))}
	switch {
	case b.Label == "" || len([]rune(b.Label)) > maxLabelLength:
		return b, fmt.Errorf("adds.agent_button.label: give one of at most %d characters", maxLabelLength)
	case !inlinehtml.IsPage(b.Page) || !filepath.IsLocal(b.Page):
		return b, fmt.Errorf("adds.agent_button.page: %q must be an .html file in the plugin's folder", raw.Page)
	}
	return b, nil
}

func actions(raw map[string]rawAction) (map[string]Action, error) {
	names := make([]string, 0, len(raw))
	for name := range raw {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make(map[string]Action, len(raw))
	for _, name := range names {
		if len(name) > maxNameLength || !namePattern.MatchString(name) {
			return nil, fmt.Errorf("actions: the name %q must be lowercase letters, digits and hyphens", name)
		}
		action, err := action(raw[name])
		if err != nil {
			return nil, fmt.Errorf("actions.%s: %w", name, err)
		}
		out[name] = action
	}
	return out, nil
}

func action(raw rawAction) (Action, error) {
	a := Action{Command: raw.Command, Timeout: DefaultTimeout}
	if len(raw.Command) == 0 {
		return a, errors.New("no command: give a list, the program first")
	}
	program := raw.Command[0]
	if local, ok := strings.CutPrefix(program, "./"); ok {
		if !filepath.IsLocal(local) {
			return a, fmt.Errorf("the program %q is not in the plugin's folder", program)
		}
	} else if !commandName.MatchString(program) {
		return a, fmt.Errorf("the program %q must be a path in the plugin's folder starting with ./, or a command's name", program)
	}
	if slices.ContainsFunc(raw.Command, func(s string) bool { return strings.ContainsRune(s, 0) }) {
		return a, errors.New("the command has a NUL character")
	}
	if raw.Timeout != nil {
		if *raw.Timeout < 1 || *raw.Timeout > MaxTimeout {
			return a, fmt.Errorf("timeout must be 1 to %d seconds", MaxTimeout)
		}
		a.Timeout = *raw.Timeout
	}
	var err error
	a.Args, err = args(raw.Args)
	return a, err
}

// Page reads a plugin's page, with each file of the folder it names by a
// relative src or href put in as a data: URL: the page is drawn in a frame
// that can read nothing else.
func Page(ctx context.Context, p Plugin) (string, error) {
	content, err := readIn(p.Path, p.Button.Page)
	if err != nil {
		return "", err
	}
	return inlinehtml.Inline(ctx, string(content), p.Button.Page, maxPage-len(content), func(name string) ([]byte, bool) {
		file, err := readIn(p.Path, name)
		return file, err == nil
	})
}

// readIn reads a regular file inside folder; a link that leads out of the
// folder is not followed.
func readIn(folder, name string) ([]byte, error) {
	root, err := os.OpenRoot(folder)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	file, err := root.OpenFile(filepath.FromSlash(name), os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	switch {
	case err != nil:
		return nil, err
	case !info.Mode().IsRegular():
		return nil, fmt.Errorf("%s is not a file", name)
	case info.Size() > maxFile:
		return nil, fmt.Errorf("%s is larger than %d MiB", name, maxFile>>20)
	}
	return io.ReadAll(io.LimitReader(file, maxFile))
}
