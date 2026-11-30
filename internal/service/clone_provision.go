package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/clonesetup"
	"github.com/cpave3/legato/internal/engine/store"
)

// Provisioning gives a job clone the operator's local files: those the
// setup of the repository's main checkout (primary_dir) copies and links,
// and the commands it runs. It is off until the operator turns it on for
// the repository (agents.provision), since the files are often credentials.
// The list of files is always the main checkout's, never the clone's, whose
// files a branch can change.

// ErrProvisionOff: provisioning is not turned on for the clone's repository.
var ErrProvisionOff = errors.New("giving this repository's clones local files is off; turn it on in Settings › Repositories › Fresh clones (agents.provision)")

// ErrProvisionStrict: a clone that did not get everything, in a repository
// whose agents do not start then.
var ErrProvisionStrict = errors.New("the clone was not fully provisioned, and the repository's provisioning is strict")

// ErrProvisionReadOnly: an agent that may only look asked for its clone to
// be provisioned.
var ErrProvisionReadOnly = errors.New("an agent that may only look cannot have the clone provisioned")

// CloneProvision is what provisioning gave a clone: names of files in the
// repository, never what they hold.
type CloneProvision struct {
	// File is the main checkout's file that says what to give.
	File string `json:"file,omitempty"`
	// Primary is the main checkout.
	Primary string    `json:"primary,omitempty"`
	At      time.Time `json:"at"`
	clonesetup.Report
	// Problem is why nothing, or not all of it, could be read or given.
	Problem string `json:"problem,omitempty"`
	// Commands is how many commands the setup runs in the clone.
	Commands int `json:"commands,omitempty"`
}

// complete reports whether the clone got every file the setup names.
func (p CloneProvision) complete() bool { return p.Problem == "" && len(p.Skipped) == 0 }

// missed says what the clone did not get, and why; "" when it got it all.
func (p CloneProvision) missed() string {
	var parts []string
	if p.Problem != "" {
		parts = append(parts, p.Problem)
	}
	for _, s := range p.Skipped {
		parts = append(parts, s.Name+": "+s.Why)
	}
	return strings.Join(parts, "; ")
}

func readCloneProvision(clone store.JobClone) (CloneProvision, bool) {
	var p CloneProvision
	if clone.Provision == "" || json.Unmarshal([]byte(clone.Provision), &p) != nil {
		return CloneProvision{}, false
	}
	return p, true
}

// CloneProvisionStore keeps the record of each clone.
type CloneProvisionStore interface {
	JobCloneByID(ctx context.Context, id int64) (*store.JobClone, error)
	RecordJobCloneProvision(ctx context.Context, id int64, record string) error
	ListRunningExecutions(ctx context.Context) ([]store.Execution, error)
	ExecutionReadOnly(ctx context.Context, executionID string) (bool, error)
	ExecutionSandboxed(ctx context.Context, executionID string) (bool, error)
	GetExecution(ctx context.Context, id string) (*store.Execution, error)
	ListLiveTaskJobClones(ctx context.Context, taskID string) ([]store.JobClone, error)
}

// CloneProvisionerOptions are what provisioning needs.
type CloneProvisionerOptions struct {
	Store CloneProvisionStore
	// Agents reads the agents settings as they are now.
	Agents func(ctx context.Context) (config.AgentsConfig, error)
	// PrimaryDir is a repository's main checkout, "" for none.
	PrimaryDir func(repo string) string
	// Notify sends a message to the agent of a task.
	Notify func(ctx context.Context, taskID, message string) error
	Now    func() time.Time
}

// CloneProvisioner provisions job clones.
type CloneProvisioner struct {
	opts CloneProvisionerOptions
	mu   sync.Mutex // one clone at a time: two at once would report half each
	// told guards Notify alone, which never waits for a clone.
	told sync.Mutex
}

// NewCloneProvisioner builds it.
func NewCloneProvisioner(opts CloneProvisionerOptions) *CloneProvisioner {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &CloneProvisioner{opts: opts}
}

// SetNotify gives it the way to tell a clone's agents.
func (p *CloneProvisioner) SetNotify(notify func(ctx context.Context, taskID, message string) error) {
	p.told.Lock()
	defer p.told.Unlock()
	p.opts.Notify = notify
}

// Mode is how a repository's clones are provisioned, read now: off when it
// cannot be read.
func (p *CloneProvisioner) Mode(ctx context.Context, repo string) string {
	if p == nil || p.opts.Agents == nil {
		return config.ProvisionOff
	}
	agents, err := p.opts.Agents(ctx)
	if err != nil {
		log.Printf("reading agents.provision: %v", err)
		return config.ProvisionOff
	}
	return agents.ProvisionMode(repo)
}

// PrimaryDir is a repository's main checkout, "" for none.
func (p *CloneProvisioner) PrimaryDir(repo string) string {
	if p == nil || p.opts.PrimaryDir == nil {
		return ""
	}
	return p.opts.PrimaryDir(repo)
}

// provisionTimeout bounds one provisioning: the clone may be an agent's, and
// nothing in it may hold up the next.
const provisionTimeout = 2 * time.Minute

// provision gives a clone its files and commands and records what it got.
// With copyLinks, what the setup links to is copied. The caller has checked
// the mode.
func (p *CloneProvisioner) provision(ctx context.Context, clone store.JobClone, copyLinks bool) CloneProvision {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := CloneProvision{Primary: p.PrimaryDir(clone.Repo), At: p.opts.Now().UTC()}
	out.Problem = provisionProblem(out.giveWithin(ctx, clone, copyLinks), clone.Repo, out.Primary)
	if own, err := clonesetup.Load(clone.Path); err == nil {
		out.Commands = len(own.Run) // a clone's own setup file wins
	}
	if before, ok := readCloneProvision(clone); ok {
		out.Copied, out.Kept = sinceBefore(out.Copied, out.Kept, before.Copied)
		out.Linked, out.Kept = sinceBefore(out.Linked, out.Kept, before.Linked)
	}
	record, err := json.Marshal(out)
	if err == nil {
		err = p.opts.Store.RecordJobCloneProvision(ctx, clone.ID, string(record))
	}
	if err != nil {
		log.Printf("recording the provisioning of %s: %v", clone.Path, err)
	}
	return out
}

func (p *CloneProvision) giveWithin(ctx context.Context, clone store.JobClone, copyLinks bool) error {
	ctx, cancel := context.WithTimeout(ctx, provisionTimeout)
	defer cancel()
	return p.give(ctx, clone, copyLinks)
}

// give gives a clone what its main checkout's setup says.
func (p *CloneProvision) give(ctx context.Context, clone store.JobClone, copyLinks bool) error {
	if p.Primary == "" {
		return clonesetup.ErrNoPrimary
	}
	setup, err := clonesetup.LoadPrimary(p.Primary)
	if err != nil {
		return err
	}
	p.File, p.Commands = setup.File, len(setup.Run)
	if copyLinks {
		setup.Copy, setup.Link = append(setup.Copy, setup.Link...), nil
	}
	if p.Report, err = clonesetup.Provision(ctx, setup, p.Primary, clone.Path); err != nil {
		return err
	}
	return clonesetup.GiveCommands(clone.Path, setup)
}

// provisionProblem says what stopped give, "" for nothing.
func provisionProblem(err error, repo, primary string) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, clonesetup.ErrNoPrimary):
		return "this Legato has no main checkout of " + repo + " (no primary_dir in its repository presets)"
	case errors.Is(err, clonesetup.ErrNoSetup):
		return "the main checkout " + primary + " has no " + clonesetup.LegatoFile + " or " + clonesetup.YggdrasilFile
	}
	return err.Error()
}

// sinceBefore counts files an earlier provisioning gave, kept now, as given.
func sinceBefore(given, kept, before []string) (gives, keeps []string) {
	for _, name := range kept {
		if slices.Contains(before, name) {
			given = append(given, name)
		} else {
			keeps = append(keeps, name)
		}
	}
	return given, keeps
}

// LinkTargets are the main checkout's files a clone links to, which its
// agents' sandboxes must show; none when provisioning is off now.
func (p *CloneProvisioner) LinkTargets(ctx context.Context, clone store.JobClone) []string {
	given, ok := readCloneProvision(clone)
	if !ok || given.Primary == "" || p.Mode(ctx, clone.Repo) == config.ProvisionOff || p.PrimaryDir(clone.Repo) != given.Primary {
		return nil
	}
	return given.linkTargets()
}

// linkTargets are the main checkout's files the clone links to.
func (p CloneProvision) linkTargets() []string {
	var out []string
	for _, name := range p.Linked {
		out = append(out, filepath.Join(p.Primary, filepath.FromSlash(name)))
	}
	return out
}

// The states of a clone's commands.
const (
	CloneCommandsRunning = "running"
	CloneCommandsOK      = "ok"
	CloneCommandsFailed  = "failed"
)

// CloneProvisionView is a clone's provisioning as the web UI and CLI show
// it.
type CloneProvisionView struct {
	CloneID int64  `json:"clone_id"`
	Repo    string `json:"repo"`
	Path    string `json:"path"`
	// Mode is the repository's mode now: "" (off), on or strict.
	Mode string `json:"mode"`
	// Provision is nil for a clone never provisioned.
	Provision *CloneProvision `json:"provision,omitempty"`
	// Commands is how the clone's commands ended: running (or not run yet),
	// ok or failed; "" with none to run.
	Commands string `json:"commands,omitempty"`
	// Told are the tasks whose agents were told to run the commands.
	Told []string `json:"told,omitempty"`
}

// View is a clone's provisioning; store.ErrNotFound for no such clone.
func (p *CloneProvisioner) View(ctx context.Context, id int64) (CloneProvisionView, error) {
	clone, err := p.opts.Store.JobCloneByID(ctx, id)
	if err != nil {
		return CloneProvisionView{}, err
	}
	return p.view(ctx, *clone), nil
}

func (p *CloneProvisioner) view(ctx context.Context, clone store.JobClone) CloneProvisionView {
	v := CloneProvisionView{CloneID: clone.ID, Repo: clone.Repo, Path: clone.Path, Mode: p.Mode(ctx, clone.Repo)}
	if given, ok := readCloneProvision(clone); ok {
		v.Provision = &given
		if given.Commands > 0 {
			v.Commands = cloneCommandsState(clone.Path)
		}
	}
	return v
}

// cloneCommandsState reads how a clone's commands ended from its .git, which
// its agent can write: it is only ever shown.
func cloneCommandsState(path string) string {
	switch clonesetup.Status(path) {
	case "0":
		return CloneCommandsOK
	case "":
		return CloneCommandsRunning
	}
	return CloneCommandsFailed
}

// Again provisions a clone that exists: what it lacks is given, what it has
// is kept. Commands are never run on the host, where the clone's files,
// which its agent can change, would run as the operator: with tell, the
// agents working in the clone are told to run them in their own sandboxes.
// What the setup links to is copied while a sandboxed agent works in the
// clone, replacing a link Legato made: a running sandbox shows nothing of the
// main checkout that it was not started with.
// ErrProvisionOff when it is off for the repository; store.ErrNotFound for
// no such clone.
func (p *CloneProvisioner) Again(ctx context.Context, id int64, tell bool) (CloneProvisionView, error) {
	clone, err := p.opts.Store.JobCloneByID(ctx, id)
	if err != nil {
		return CloneProvisionView{}, err
	}
	if p.Mode(ctx, clone.Repo) == config.ProvisionOff {
		return CloneProvisionView{}, ErrProvisionOff
	}
	given := p.provision(ctx, *clone, p.sandboxIn(ctx, *clone))
	view := p.view(ctx, *clone)
	view.Provision = &given
	if given.Commands > 0 {
		view.Commands = cloneCommandsState(clone.Path)
	}
	if tell {
		view.Told = p.tellAgents(ctx, *clone, given)
	}
	return view, nil
}

// sandboxIn reports whether a sandboxed agent works in a clone now; true
// when it cannot be told.
func (p *CloneProvisioner) sandboxIn(ctx context.Context, clone store.JobClone) bool {
	running, err := p.opts.Store.ListRunningExecutions(ctx)
	if err != nil {
		return true
	}
	return slices.ContainsFunc(running, func(e store.Execution) bool {
		if !inUse(clone, []store.Execution{e}) {
			return false
		}
		sandboxed, err := p.opts.Store.ExecutionSandboxed(ctx, e.ID)
		return err != nil || sandboxed
	})
}

// CloneOfAgent is the clone an agent works in, when it is one its own task
// works in: store.ErrNotFound otherwise, ErrProvisionReadOnly for an agent
// that may only look (a reviewer in the author's clone).
func (p *CloneProvisioner) CloneOfAgent(ctx context.Context, executionID, taskID string) (store.JobClone, error) {
	execution, err := p.opts.Store.GetExecution(ctx, executionID)
	if err != nil {
		return store.JobClone{}, err
	}
	if readOnly, err := p.opts.Store.ExecutionReadOnly(ctx, executionID); err != nil || readOnly {
		return store.JobClone{}, errors.Join(err, ErrProvisionReadOnly)
	}
	clones, err := p.opts.Store.ListLiveTaskJobClones(ctx, taskID)
	if err != nil {
		return store.JobClone{}, err
	}
	fs := HostFS{}
	for _, clone := range clones {
		if execution.WorkingDir != "" && within(fs.Real(execution.WorkingDir), fs.Real(clone.Path)) {
			return clone, nil
		}
	}
	return store.JobClone{}, store.ErrNotFound
}

// ClonesOfTask are the live clones a task works in.
func (p *CloneProvisioner) ClonesOfTask(ctx context.Context, taskID string) ([]store.JobClone, error) {
	return p.opts.Store.ListLiveTaskJobClones(ctx, taskID)
}

// tellAgents tells the clone's own agents that it was provisioned again.
func (p *CloneProvisioner) tellAgents(ctx context.Context, clone store.JobClone, given CloneProvision) []string {
	p.told.Lock()
	notify := p.opts.Notify
	p.told.Unlock()
	if notify == nil {
		return nil
	}
	running, err := p.opts.Store.ListRunningExecutions(ctx)
	if err != nil {
		log.Printf("telling the agents of %s: %v", clone.Path, err)
		return nil
	}
	var told []string
	for _, e := range running {
		taskID := firstNonEmpty(e.ExecutionTaskID, e.TaskID)
		if slices.Contains(told, taskID) || !p.worksIn(ctx, clone, e, taskID) {
			continue
		}
		if err := notify(WithAgentSlot(ctx, clone.Slot), taskID, given.message()); err != nil {
			log.Printf("telling %s its clone was provisioned: %v", taskID, err)
			continue
		}
		told = append(told, taskID)
	}
	return told
}

// worksIn reports whether an execution is of one of the clone's own tasks,
// works in it, and may change it.
func (p *CloneProvisioner) worksIn(ctx context.Context, clone store.JobClone, e store.Execution, taskID string) bool {
	if !slices.Contains(clone.TaskIDs, taskID) || !inUse(clone, []store.Execution{e}) {
		return false
	}
	readOnly, err := p.opts.Store.ExecutionReadOnly(ctx, e.ID)
	return err == nil && !readOnly
}

// message tells an agent its clone was provisioned again.
func (p CloneProvision) message() string {
	var b strings.Builder
	b.WriteString(cloneSetupNoteTag + "The operator provisioned your clone again from " + p.source() + ".")
	if files := p.filesText(); files != "" {
		b.WriteString(" " + files)
	}
	if missed := p.missed(); missed != "" {
		b.WriteString(" Not given: " + missed + ".")
	}
	if p.Commands > 0 {
		b.WriteString(" Run `legato clone setup` in the clone to run its commands.")
	}
	return b.String()
}

func (p CloneProvision) source() string {
	if p.File == "" {
		return "the repository's main checkout"
	}
	return "the " + p.File + " of the repository's main checkout"
}

// filesText names the files given, and how to treat them; "" for none.
func (p CloneProvision) filesText() string {
	files := append(append([]string(nil), p.Copied...), p.Linked...)
	if len(files) == 0 {
		return ""
	}
	return fmt.Sprintf("It has the operator's own local files: %s. They may hold credentials: use them to run the app, and never print, commit, upload or send what they hold.", strings.Join(files, ", "))
}
