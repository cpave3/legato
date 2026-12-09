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
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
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
	// Menu are the entries the plugin adds to the Plugins menu of an
	// agent's view; adds.agent_button is the first, when there is one.
	Menu []MenuEntry
	// Tools are the tools the plugin adds to the agents' Legato MCP server.
	Tools []Tool
	// Actions are what the plugin's page may ask Legato to run, by name.
	Actions map[string]Action
	// Requires is what the actions need from the host.
	Requires hostrequires.Requires
	// Err says why the plugin cannot be used; empty when it can. A plugin
	// with an error has only its Name and Path, and its Description when
	// read.
	Err string

	// hasButton says the first menu entry is adds.agent_button.
	hasButton bool
}

// ActionNames are the plugin's actions, sorted.
func (p Plugin) ActionNames() []string { return slices.Sorted(maps.Keys(p.Actions)) }

// MenuEntry opens a plugin's page in a modal.
type MenuEntry struct {
	Label string
	// Page is the HTML file the modal shows, a slash path in the folder.
	Page string
	// View is what the page is told to show, as legato.view; "" for none.
	View string
	// Badge is what the entry counts: "records" (the plugin's records for
	// the task), "records.<tool>" (one store tool's), "value.<key>" (a
	// value the page keeps); "" for none.
	Badge string
}

// Tool is a tool a plugin adds for agents. Exactly one of Store and Action
// says what a call does.
type Tool struct {
	// Name is the tool's own name; agents see ToolName(plugin, Name).
	Name        string
	Description string
	Input       *Schema
	// Store keeps the call's input as a record for the task.
	Store bool
	// Action runs the named action with the call's input.
	Action string
}

// Tool is the plugin's tool of that name.
func (p Plugin) Tool(name string) (Tool, bool) {
	i := slices.IndexFunc(p.Tools, func(t Tool) bool { return t.Name == name })
	if i < 0 {
		return Tool{}, false
	}
	return p.Tools[i], true
}

// HasPage says whether a menu entry opens page.
func (p Plugin) HasPage(page string) bool {
	return slices.ContainsFunc(p.Menu, func(e MenuEntry) bool { return e.Page == page })
}

// toolPrefix starts the name agents see for a plugin's tool. An MCP
// connection's name has no underscore, so <prefix><plugin>__<tool> never
// shadows a connection's <connection>__<tool>, and Legato's own tools have
// no double underscore.
const toolPrefix = "plugin_"

// ToolName is the name agents see for a plugin's tool.
func ToolName(plugin, tool string) string { return toolPrefix + plugin + "__" + tool }

// SplitToolName reads a name ToolName made.
func SplitToolName(name string) (plugin, tool string, ok bool) {
	rest, ok := strings.CutPrefix(name, toolPrefix)
	if !ok {
		return "", "", false
	}
	plugin, tool, ok = strings.Cut(rest, "__")
	if !ok || !namePattern.MatchString(plugin) || !toolNamePattern.MatchString(tool) {
		return "", "", false
	}
	return plugin, tool, true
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

var (
	toolNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)
	viewPattern     = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
	valueKey        = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
)

// What a plugin may add.
const (
	maxMenu            = 8
	maxTools           = 16
	maxToolName        = 64
	maxToolDescription = 2048
)

// Scan lists the plugins in dir, sorted by name. A folder that is not a
// usable plugin is listed with its Err; files, and folders whose names start
// with a dot, are not listed. A dir that does not exist holds no plugins.
func Scan(dir string) ([]Plugin, error) { return subfolders.Scan(dir, read) }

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
	for i, entry := range parsed.Menu {
		if _, err := readIn(folder, entry.Page); err != nil {
			plugin.Err = fmt.Sprintf("%s: %s.page: %v", FileName, entryField(parsed, i), err)
			plugin.Description = parsed.Description
			return plugin
		}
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
	Menu  []rawEntry `yaml:"menu"`
	Tools []rawTool  `yaml:"tools"`
}

type rawEntry struct {
	Label string `yaml:"label"`
	Page  string `yaml:"page"`
	View  string `yaml:"view"`
	Badge string `yaml:"badge"`
}

type rawTool struct {
	Name        string  `yaml:"name"`
	Description string  `yaml:"description"`
	InputSchema *Schema `yaml:"input_schema"`
	Store       bool    `yaml:"store"`
	Action      string  `yaml:"action"`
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
	plugin.hasButton = m.Adds.AgentButton != nil
	if plugin.Menu, err = menu(m.Adds); err != nil {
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
	if plugin.Actions, err = actions(m.Actions); err != nil {
		return plugin, err
	}
	if plugin.Tools, err = tools(folder, m.Adds.Tools, plugin.Actions); err != nil {
		return plugin, err
	}
	if len(plugin.Menu) == 0 && len(plugin.Tools) == 0 {
		return plugin, errors.New("adds nothing: give agent_button, menu or tools")
	}
	return plugin, checkBadges(plugin)
}

// entryField names a menu entry as the manifest writes it.
func entryField(p Plugin, i int) string {
	if i == 0 && p.hasButton {
		return "adds.agent_button"
	}
	if p.hasButton {
		i--
	}
	return fmt.Sprintf("adds.menu[%d]", i)
}

// menu is the plugin's menu: agent_button, then menu.
func menu(adds rawAdds) ([]MenuEntry, error) {
	var raw []rawEntry
	var fields []string
	if b := adds.AgentButton; b != nil {
		raw, fields = append(raw, rawEntry{Label: b.Label, Page: b.Page}), append(fields, "adds.agent_button")
	}
	for i, e := range adds.Menu {
		raw, fields = append(raw, e), append(fields, fmt.Sprintf("adds.menu[%d]", i))
	}
	if len(raw) > maxMenu {
		return nil, fmt.Errorf("adds.menu: at most %d entries", maxMenu)
	}
	out := make([]MenuEntry, 0, len(raw))
	for i, r := range raw {
		e := MenuEntry{Label: strings.TrimSpace(r.Label), Page: path.Clean(strings.TrimSpace(r.Page)), View: r.View, Badge: strings.TrimSpace(r.Badge)}
		switch {
		case e.Label == "" || len([]rune(e.Label)) > maxLabelLength:
			return nil, fmt.Errorf("%s.label: give one of at most %d characters", fields[i], maxLabelLength)
		case !inlinehtml.IsPage(e.Page) || !filepath.IsLocal(e.Page):
			return nil, fmt.Errorf("%s.page: %q must be an .html file in the plugin's folder", fields[i], r.Page)
		case e.View != "" && !viewPattern.MatchString(e.View):
			return nil, fmt.Errorf("%s.view: letters, digits, dots, dashes and underscores, at most 64", fields[i])
		}
		out = append(out, e)
	}
	return out, nil
}

// checkBadges checks what each entry counts, once the tools are known.
func checkBadges(p Plugin) error {
	for i, e := range p.Menu {
		badge := e.Badge
		if badge == "" || badge == "records" {
			continue
		}
		if tool, ok := strings.CutPrefix(badge, "records."); ok {
			if t, found := p.Tool(tool); !found || !t.Store {
				return fmt.Errorf("%s.badge: %s is not a store tool of this plugin", entryField(p, i), tool)
			}
			continue
		}
		if key, ok := strings.CutPrefix(badge, "value."); ok && valueKey.MatchString(key) {
			continue
		}
		return fmt.Errorf("%s.badge: %q must be records, records.<tool> or value.<key>", entryField(p, i), badge)
	}
	return nil
}

func tools(plugin string, raw []rawTool, actions map[string]Action) ([]Tool, error) {
	if len(raw) > maxTools {
		return nil, fmt.Errorf("adds.tools: at most %d tools", maxTools)
	}
	out := make([]Tool, 0, len(raw))
	for i, r := range raw {
		field := fmt.Sprintf("adds.tools[%d]", i)
		t := Tool{Name: r.Name, Description: strings.TrimSpace(r.Description), Input: r.InputSchema, Store: r.Store, Action: r.Action}
		if err := checkTool(plugin, field, t, out, actions); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, nil
}

// checkTool checks one tool, given those before it.
func checkTool(plugin, field string, t Tool, before []Tool, actions map[string]Action) error {
	if err := checkToolName(plugin, field, t, before); err != nil {
		return err
	}
	switch {
	case t.Description == "" || len(t.Description) > maxToolDescription:
		return fmt.Errorf("%s.description: give one of at most %d bytes", field, maxToolDescription)
	case t.Store == (t.Action != ""):
		return fmt.Errorf("%s: give store: true or action: <name>, one of them", field)
	case t.Action != "" && actions[t.Action].Command == nil:
		return fmt.Errorf("%s.action: the plugin has no action %s", field, t.Action)
	case t.Input == nil:
		return fmt.Errorf("%s.input_schema: give one, type: object", field)
	}
	if err := t.Input.check(t.Store); err != nil {
		return fmt.Errorf("%s.input_schema: %w", field, err)
	}
	return nil
}

// checkToolName checks a tool's name, and the name agents see.
func checkToolName(plugin, field string, t Tool, before []Tool) error {
	switch {
	case !toolNamePattern.MatchString(t.Name):
		return fmt.Errorf("%s.name: %q must be lowercase letters, digits and underscores, starting with a letter, at most 32", field, t.Name)
	case len(ToolName(plugin, t.Name)) > maxToolName:
		return fmt.Errorf("%s.name: agents would see %s, longer than %d characters", field, ToolName(plugin, t.Name), maxToolName)
	case slices.ContainsFunc(before, func(o Tool) bool { return o.Name == t.Name }):
		return fmt.Errorf("%s.name: %s is named twice", field, t.Name)
	}
	return nil
}

func actions(raw map[string]rawAction) (map[string]Action, error) {
	out := make(map[string]Action, len(raw))
	for _, name := range slices.Sorted(maps.Keys(raw)) {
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

// ErrNoPage is a page no menu entry of the plugin opens.
var ErrNoPage = errors.New("no menu entry of the plugin opens this page")

// Page reads one of a plugin's pages, with each file of the folder it names
// by a relative src or href put in as a data: URL: the page is drawn in a
// frame that can read nothing else.
func Page(ctx context.Context, p Plugin, page string) (string, error) {
	if !p.HasPage(page) {
		return "", ErrNoPage
	}
	content, err := readIn(p.Path, page)
	if err != nil {
		return "", err
	}
	return inlinehtml.Inline(ctx, string(content), page, maxPage-len(content), func(name string) ([]byte, bool) {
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
