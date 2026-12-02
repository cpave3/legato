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
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Label       string          `json:"label"`
	Actions     []PluginActions `json:"actions"`
	Path        string          `json:"path"`
	Err         string          `json:"error,omitempty"`
	Enabled     bool            `json:"enabled"`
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

// PluginContextVersion is the version of PluginContext and of the page API.
const PluginContextVersion = 1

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
}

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
	states, err := s.store.PluginStates(ctx)
	if err != nil {
		return nil, err
	}
	list := make([]PluginListing, 0, len(found))
	for _, plugin := range found {
		enabled, set := states[plugin.Name]
		listing := PluginListing{Name: plugin.Name, Description: plugin.Description, Label: plugin.Button.Label, Actions: []PluginActions{},
			Path: plugin.Path, Err: plugin.Err, Enabled: enabled || !set, Requirements: pluginRequirements(plugin), plugin: plugin}
		for _, name := range plugin.ActionNames() {
			listing.Actions = append(listing.Actions, PluginActions{Name: name, Timeout: plugin.Actions[name].Timeout})
		}
		list = append(list, listing)
	}
	return list, nil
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

// ForAgents is every plugin an agent's view offers: those on and usable.
func (s *PluginService) ForAgents(ctx context.Context) ([]AgentPlugin, error) {
	list, err := s.List(ctx)
	if err != nil {
		return nil, err
	}
	out := []AgentPlugin{}
	for _, p := range list {
		if p.Err == "" && p.Enabled {
			out = append(out, AgentPlugin{Name: p.Name, Label: p.Label, Description: p.Description, Missing: p.missing()})
		}
	}
	return out, nil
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

// Page is a plugin's page, its own files put in.
func (s *PluginService) Page(ctx context.Context, name string) (string, error) {
	p, err := s.usable(ctx, name)
	if err != nil {
		return "", err
	}
	return plugins.Page(ctx, p.plugin)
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
