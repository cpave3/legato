package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/cpave3/legato/internal/engine/gitrepo"
	"github.com/cpave3/legato/internal/engine/plugins"
	"github.com/cpave3/legato/internal/engine/store"
)

// Plugins (LEG-759): folders in the plugins folder that each add a button to
// an agent's view. It opens the plugin's page, which reads the agent's
// context, asks Legato to run the actions its manifest declares, and keeps
// results for the task. Nothing runs on its own. See docs/ai/plugins.md.

var (
	// ErrPluginNotFound is a name with no plugin that can be used: absent,
	// listed with an error, or off.
	ErrPluginNotFound = errors.New("no such plugin, or it is off")
	// ErrPluginAction is an action the plugin does not declare.
	ErrPluginAction = errors.New("the plugin has no such action")
	// ErrPluginArgs are arguments an action does not take.
	ErrPluginArgs = plugins.ErrBadArgs
	// ErrPluginNoWorkTree: the agent has no work tree an action can run in.
	ErrPluginNoWorkTree = errors.New("the agent has no work tree here that a plugin can run in")
	// ErrPluginRequires: something the plugin requires is missing.
	ErrPluginRequires = errors.New("something the plugin requires is missing")
	// ErrPluginPaths: the work tree, or a path the plugin requires, is one
	// an action may not be shown.
	ErrPluginPaths = errors.New("an action may not be shown this")
	// ErrPluginSandbox: the sandbox actions run in is not available; they
	// are never run outside it.
	ErrPluginSandbox = errors.New("plugin actions run only in Legato's sandbox, which is not available here")
	// ErrPluginBusy: the action's turn has not come: the plugin runs one
	// for this task already, or too many run at once.
	ErrPluginBusy = errors.New("an action is already running")
	// ErrPluginValue is a key or value a plugin cannot keep.
	ErrPluginValue = errors.New("the plugin cannot keep this")
)

// What a plugin's page may keep for a task.
const (
	PluginMaxKeys       = 20
	PluginMaxValueBytes = 2 << 20
	PluginMaxBytes      = 8 << 20
)

var pluginKey = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// PluginListing is a plugin as Settings shows it.
type PluginListing struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	// Label is the first menu entry's, "" for a plugin that adds only tools.
	Label   string              `json:"label"`
	Entries []PluginEntry       `json:"entries"`
	Tools   []PluginToolSummary `json:"tools"`
	Actions []PluginActions     `json:"actions"`
	Path    string              `json:"path"`
	Err     string              `json:"error,omitempty"`
	Enabled bool                `json:"enabled"`
	// Builtin is a plugin Legato ships, which starts off.
	Builtin bool `json:"builtin"`
	// OverridesBuiltin is a plugin of the plugins folder that hides a
	// built-in of the same name.
	OverridesBuiltin bool `json:"overrides_builtin"`
	// Requirements are what its actions need from the host, and whether
	// each is there now.
	Requirements []ManagedHookRequirement `json:"requirements"`

	plugin plugins.Plugin
}

// PluginActions is an action as Settings lists it; Timeout is in seconds.
type PluginActions struct {
	Name    string `json:"name"`
	Timeout int    `json:"timeout"`
}

// AgentPlugin is a plugin an agent's view offers.
type AgentPlugin struct {
	Name        string `json:"name"`
	Label       string `json:"label"`
	Description string `json:"description"`
	// Missing is what its actions need and the host lacks: its page opens,
	// and its actions say so.
	Missing []string `json:"missing"`
	// Entries are what it adds to the Plugins menu.
	Entries []PluginEntry `json:"entries"`
}

// PluginEntry is an entry of the Plugins menu.
type PluginEntry struct {
	Label string `json:"label"`
	Page  string `json:"page"`
	View  string `json:"view,omitempty"`
	// Badge is what the entry shows beside its label for the agent's task:
	// a count, or a value the page keeps (a number, or a short string);
	// nil for none.
	Badge any `json:"badge,omitempty"`
}

// PluginToolSummary is a tool as Settings lists it.
type PluginToolSummary struct {
	// Name is what agents see.
	Name    string `json:"name"`
	Handler string `json:"handler"`
}

// PluginContext is what a plugin's page is told of the agent, and what an
// action gets as context on stdin.
type PluginContext struct {
	Version     int                 `json:"version"`
	Plugin      string              `json:"plugin"`
	Task        PluginTask          `json:"task"`
	Agent       PluginAgent         `json:"agent"`
	Repository  string              `json:"repository,omitempty"`
	WorkTree    string              `json:"work_tree,omitempty"`
	Branch      string              `json:"branch,omitempty"`
	Head        string              `json:"head,omitempty"`
	Base        string              `json:"base,omitempty"`
	Start       string              `json:"start,omitempty"`
	PullRequest *ChangesPullRequest `json:"pull_request,omitempty"`
	// Changes is what GET /api/agents/{task_id}/changes answers.
	Changes *AgentChanges `json:"changes"`
}

type PluginTask struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

type PluginAgent struct {
	ID          string `json:"id"`
	ExecutionID string `json:"execution_id,omitempty"`
	Tool        string `json:"tool,omitempty"`
	Role        string `json:"role,omitempty"`
}

// PluginContextVersion is the version of PluginContext and of the page API:
// 2 added views, records and files (LEG-1042).
const PluginContextVersion = 2

// PluginService is Legato's plugins: the folders of the plugins folder
// (plugins.dir, ~/.legato/plugins by default), found again at every ask, and
// whether each is on, kept in the database. A plugin Legato has never been
// told about is on: putting its folder there is how the operator adds one.
// Legato never writes into the folder.
type PluginService struct {
	dir     string
	store   *store.Store
	changes *AgentChangesService
	sandbox PluginSandbox
	running pluginRuns
	// builtin is the folder of the plugins Legato ships, "" for none.
	builtin string
	// files is where records' files are kept, "" when they cannot be.
	files string
	// onRecords is told of each record kept: the calling agent and plugin.
	onRecords func(agentID, plugin string)
}

// SetBuiltin reads the plugins Legato ships from dir (InstallBuiltinPlugins).
// They start off, and one of the plugins folder of the same name hides one.
func (s *PluginService) SetBuiltin(dir string) { s.builtin = dir }

// SetFilesDir keeps the files store tools copy in dir. Without it a tool
// that names a file is refused.
func (s *PluginService) SetFilesDir(dir string) { s.files = dir }

// OnRecords is told of each record a store tool keeps.
func (s *PluginService) OnRecords(fn func(agentID, plugin string)) { s.onRecords = fn }

// NewPluginService reads plugins from dir and runs their actions in sandbox.
func NewPluginService(dir string, db *store.Store, sandbox PluginSandbox) *PluginService {
	return &PluginService{dir: dir, store: db, changes: NewAgentChangesService(db), sandbox: sandbox}
}

// Dir is the plugins folder.
func (s *PluginService) Dir() string { return s.dir }

// List is every plugin in the plugins folder, sorted by name, with its
// state. A folder that is not a usable plugin is listed with its error.
func (s *PluginService) List(ctx context.Context) ([]PluginListing, error) {
	found, err := plugins.Scan(s.dir)
	if err != nil {
		return nil, err
	}
	var shipped []plugins.Plugin
	if s.builtin != "" {
		if shipped, err = plugins.Scan(s.builtin); err != nil {
			return nil, err
		}
	}
	states, err := s.store.PluginStates(ctx)
	if err != nil {
		return nil, err
	}
	own := map[string]bool{}
	for _, p := range found {
		own[p.Name] = true
	}
	list := make([]PluginListing, 0, len(found)+len(shipped))
	for _, plugin := range found {
		listing := pluginListing(plugin, states, false)
		listing.OverridesBuiltin = slices.ContainsFunc(shipped, func(b plugins.Plugin) bool { return b.Name == plugin.Name })
		list = append(list, listing)
	}
	for _, plugin := range shipped {
		if !own[plugin.Name] {
			list = append(list, pluginListing(plugin, states, true))
		}
	}
	slices.SortFunc(list, func(a, b PluginListing) int { return strings.Compare(a.Name, b.Name) })
	return list, nil
}

// pluginListing is a plugin with its state. One the operator never turned
// on or off is on when it is theirs and off when Legato ships it.
func pluginListing(plugin plugins.Plugin, states map[string]bool, builtin bool) PluginListing {
	enabled, set := states[plugin.Name]
	listing := PluginListing{Name: plugin.Name, Description: plugin.Description, Entries: []PluginEntry{}, Tools: []PluginToolSummary{}, Actions: []PluginActions{},
		Path: plugin.Path, Err: plugin.Err, Enabled: enabled || !set && !builtin, Builtin: builtin, Requirements: pluginRequirements(plugin), plugin: plugin}
	for _, e := range plugin.Menu {
		listing.Entries = append(listing.Entries, PluginEntry{Label: e.Label, Page: e.Page, View: e.View})
	}
	if len(plugin.Menu) > 0 {
		listing.Label = plugin.Menu[0].Label
	}
	for _, t := range plugin.Tools {
		handler := "store"
		if t.Action != "" {
			handler = "action " + t.Action
		}
		listing.Tools = append(listing.Tools, PluginToolSummary{Name: plugins.ToolName(plugin.Name, t.Name), Handler: handler})
	}
	for _, name := range plugin.ActionNames() {
		listing.Actions = append(listing.Actions, PluginActions{Name: name, Timeout: plugin.Actions[name].Timeout})
	}
	return listing
}

// SetEnabled turns a plugin on or off. One listed with an error can be
// neither.
func (s *PluginService) SetEnabled(ctx context.Context, name string, enabled bool) error {
	list, err := s.List(ctx)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(list, func(p PluginListing) bool { return p.Name == name && p.Err == "" }) {
		return ErrPluginNotFound
	}
	return s.store.SetPluginEnabled(ctx, name, enabled)
}

// ForAgents is every plugin an agent's view offers: those on and usable
// that add to the Plugins menu, with each entry's badge for the agent's
// task.
func (s *PluginService) ForAgents(ctx context.Context, agentID string) ([]AgentPlugin, error) {
	list, err := s.List(ctx)
	if err != nil {
		return nil, err
	}
	out := []AgentPlugin{}
	for _, p := range list {
		if p.Err != "" || !p.Enabled || len(p.plugin.Menu) == 0 {
			continue
		}
		entries, err := s.entries(ctx, p.plugin, agentID)
		if err != nil {
			return nil, err
		}
		out = append(out, AgentPlugin{Name: p.Name, Label: p.Label, Description: p.Description, Missing: p.missing(), Entries: entries})
	}
	return out, nil
}

// maxBadgeText is the longest string a value badge shows.
const maxBadgeText = 12

// entries are a plugin's menu entries with their badges for the agent's
// task. A badge that cannot be read is left off.
func (s *PluginService) entries(ctx context.Context, p plugins.Plugin, agentID string) ([]PluginEntry, error) {
	task := ""
	if agentID != "" {
		if place, err := agentPlaceOf(ctx, s.store, agentID); err == nil {
			task = place.TaskID
		}
	}
	var counts map[string]int
	out := make([]PluginEntry, 0, len(p.Menu))
	for _, e := range p.Menu {
		entry := PluginEntry{Label: e.Label, Page: e.Page, View: e.View}
		switch tool, isRecords := strings.CutPrefix(e.Badge, "records"); {
		case task == "" || e.Badge == "":
		case isRecords:
			if counts == nil {
				var err error
				if counts, err = s.store.PluginRecordCounts(ctx, p.Name, task); err != nil {
					return nil, err
				}
			}
			n := 0
			for name, c := range counts {
				if tool == "" || "."+name == tool {
					n += c
				}
			}
			entry.Badge = n
		default:
			entry.Badge = s.valueBadge(ctx, p.Name, task, strings.TrimPrefix(e.Badge, "value."))
		}
		out = append(out, entry)
	}
	return out, nil
}

// valueBadge is a value the page keeps, when it is a number or a short
// string; nil for anything else.
func (s *PluginService) valueBadge(ctx context.Context, plugin, task, key string) any {
	v, err := s.store.PluginValue(ctx, plugin, task, key)
	if err != nil {
		return nil
	}
	var value any
	if json.Unmarshal([]byte(v.Value), &value) != nil {
		return nil
	}
	switch x := value.(type) {
	case float64:
		return x
	case string:
		if x != "" && len([]rune(x)) <= maxBadgeText {
			return x
		}
	}
	return nil
}

func (l PluginListing) missing() []string {
	missing := []string{}
	for _, r := range l.Requirements {
		if !r.Met {
			missing = append(missing, r.String())
		}
	}
	return missing
}

// usable is a plugin that is on and has no error.
func (s *PluginService) usable(ctx context.Context, name string) (PluginListing, error) {
	list, err := s.List(ctx)
	if err != nil {
		return PluginListing{}, err
	}
	for _, p := range list {
		if p.Name == name && p.Err == "" && p.Enabled {
			return p, nil
		}
	}
	return PluginListing{}, ErrPluginNotFound
}

// ErrPluginPage is a page no menu entry of the plugin opens.
var ErrPluginPage = plugins.ErrNoPage

// Page is one of a plugin's pages, its own files put in; "" is its first
// menu entry's.
func (s *PluginService) Page(ctx context.Context, name, page string) (string, error) {
	p, err := s.usable(ctx, name)
	if err != nil {
		return "", err
	}
	if page == "" && len(p.plugin.Menu) > 0 {
		page = p.plugin.Menu[0].Page
	}
	return plugins.Page(ctx, p.plugin, page)
}

// Context is what a plugin's page is told of an agent.
func (s *PluginService) Context(ctx context.Context, name, taskID string, from ChangesFrom) (*PluginContext, error) {
	if _, err := s.usable(ctx, name); err != nil {
		return nil, err
	}
	return s.context(ctx, name, taskID, from)
}

func (s *PluginService) context(ctx context.Context, name, taskID string, from ChangesFrom) (*PluginContext, error) {
	changes, err := s.changes.Changes(ctx, taskID, from)
	if err != nil {
		return nil, err
	}
	place, err := agentPlaceOf(ctx, s.store, taskID)
	if err != nil {
		return nil, err
	}
	out := &PluginContext{Version: PluginContextVersion, Plugin: name, Task: PluginTask{ID: place.TaskID}, Agent: PluginAgent{ID: taskID},
		Branch: changes.Branch, Head: changes.Head, Base: changes.Base, Start: changes.Start, PullRequest: changes.PullRequest, Changes: changes}
	if e := place.Execution; e != nil {
		out.Agent.ExecutionID, out.Agent.Tool, out.Agent.Role = e.ID, e.AgentKind, e.Role
	}
	if err := s.describeTask(ctx, out); err != nil {
		return nil, err
	}
	if changes.Unavailable != nil && changes.Unavailable.Reason == ChangesAway {
		return out, nil
	}
	return out, s.describeWorkTree(ctx, out, place.Dir)
}

// describeTask fills in the task's title, and its repository as the card
// records it.
func (s *PluginService) describeTask(ctx context.Context, out *PluginContext) error {
	task, err := s.store.GetTask(ctx, out.Task.ID)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	out.Task.Title = task.Title
	if codeContext, err := store.ParseCodeContext(task.CodeContext); err == nil && codeContext != nil {
		out.Repository = codeContext.Repo
	}
	return nil
}

// describeWorkTree fills in the work tree holding dir, and a job clone's
// repository. A folder in no checkout has none.
func (s *PluginService) describeWorkTree(ctx context.Context, out *PluginContext, dir string) error {
	at, err := gitrepo.PlaceOf(dir)
	if dir == "" || err != nil {
		return nil
	}
	out.WorkTree = at.Checkout
	clone, err := s.jobClone(ctx, at.Checkout)
	if clone != nil {
		out.Repository = clone.Repo
	}
	return err
}

// jobClone is the live job clone at a checkout, nil for any other checkout.
func (s *PluginService) jobClone(ctx context.Context, checkout string) (*store.JobClone, error) {
	clones, err := s.store.ListLiveJobClones(ctx)
	if err != nil {
		return nil, err
	}
	real := HostFS{}.Real(checkout)
	for _, clone := range clones {
		if (HostFS{}).Real(clone.Path) == real {
			return &clone, nil
		}
	}
	return nil, nil
}

// valueTask is the task a plugin keeps values for: the card the agent's work
// concerns.
func (s *PluginService) valueTask(ctx context.Context, name, taskID string) (string, error) {
	if _, err := s.usable(ctx, name); err != nil {
		return "", err
	}
	place, err := agentPlaceOf(ctx, s.store, taskID)
	if err != nil {
		return "", err
	}
	if _, err := s.store.GetTask(ctx, place.TaskID); err != nil {
		return "", err
	}
	return place.TaskID, nil
}

// Values lists what a plugin keeps for an agent's task, without the values.
func (s *PluginService) Values(ctx context.Context, name, taskID string) ([]store.PluginValue, error) {
	task, err := s.valueTask(ctx, name, taskID)
	if err != nil {
		return nil, err
	}
	return s.store.PluginValues(ctx, name, task)
}

// Value reads one value.
func (s *PluginService) Value(ctx context.Context, name, taskID, key string) (*store.PluginValue, error) {
	task, err := s.valueTask(ctx, name, taskID)
	if err != nil {
		return nil, err
	}
	return s.store.PluginValue(ctx, name, task, key)
}

// PutValue keeps a value, JSON, for the agent's task.
func (s *PluginService) PutValue(ctx context.Context, name, taskID, key string, value json.RawMessage) (*store.PluginValue, error) {
	switch {
	case !pluginKey.MatchString(key):
		return nil, fmt.Errorf("%w: a key is letters, digits, dots, dashes and underscores, at most 64", ErrPluginValue)
	case len(value) > PluginMaxValueBytes:
		return nil, fmt.Errorf("%w: a value is at most %d MiB", ErrPluginValue, PluginMaxValueBytes>>20)
	case !json.Valid(value):
		return nil, fmt.Errorf("%w: a value is JSON", ErrPluginValue)
	}
	task, err := s.valueTask(ctx, name, taskID)
	if err != nil {
		return nil, err
	}
	kept, err := s.store.PutPluginValue(ctx, name, task, key, string(value), PluginMaxKeys, PluginMaxBytes)
	if errors.Is(err, store.ErrPluginStoreFull) {
		return nil, fmt.Errorf("%w: at most %d keys and %d MiB for a task", ErrPluginValue, PluginMaxKeys, PluginMaxBytes>>20)
	}
	return kept, err
}

// DeleteValue drops a value.
func (s *PluginService) DeleteValue(ctx context.Context, name, taskID, key string) error {
	task, err := s.valueTask(ctx, name, taskID)
	if err != nil {
		return err
	}
	return s.store.DeletePluginValue(ctx, name, task, key)
}

// pluginPath is the PATH of an action: the system's folders, which its
// sandbox holds. The operator's own (~/.local/bin, a version manager's) are
// not in it.
const pluginPath = "/usr/local/bin:/usr/bin:/bin:/usr/local/sbin:/usr/sbin:/sbin"

// pluginRequirements is what a plugin's actions need, and whether each is
// there: a command counts only where the sandbox has it.
func pluginRequirements(p plugins.Plugin) []ManagedHookRequirement {
	out := []ManagedHookRequirement{}
	for _, path := range p.Requires.Paths {
		_, err := os.Stat(path.Path)
		out = append(out, ManagedHookRequirement{Kind: RequiresPath, Name: path.Name, Path: path.Written, Met: err == nil})
	}
	for _, command := range p.Requires.Commands {
		met := slices.ContainsFunc(strings.Split(pluginPath, ":"), func(dir string) bool {
			_, err := exec.LookPath(filepath.Join(dir, command))
			return err == nil
		})
		out = append(out, ManagedHookRequirement{Kind: RequiresCommand, Name: command, Met: met})
	}
	return out
}
