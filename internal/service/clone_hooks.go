package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/clonehook"
	"github.com/cpave3/legato/internal/engine/store"
)

// Clone hooks (LEG-796): the operator's script for a repository
// (agents.clone_hooks), run on the host, outside the sandbox, after Legato
// makes a job clone of it and before the agent starts. The hook writes files
// to a folder of its own, and clonehook.Place puts them into the clone. Its
// output, which may echo a secret, is kept only in a 0600 log under the data
// folder, which no sandbox sees: notes, records, prompts and Legato's log
// name files and exit codes, never what the hook printed or wrote.

// ErrNoCloneHook: the clone's repository has no hook.
var ErrNoCloneHook = errors.New("this repository has no clone hook; set one in Settings › Repositories › Clone hooks (agents.clone_hooks)")

// CloneHookTimeout is how long a hook may run.
const CloneHookTimeout = 10 * time.Minute

// cloneHookFolder is the folder under the data folder that holds each
// clone's hook folder, by clone ID.
const cloneHookFolder = "clone-hooks"

// How a hook's run ended.
const (
	// CloneHookOK: it exited 0 and every file it wrote is in the clone.
	CloneHookOK = "ok"
	// CloneHookFailed: it exited non-zero; none of its files were placed.
	CloneHookFailed = "failed"
	// CloneHookTimedOut: it ran past CloneHookTimeout and was killed.
	CloneHookTimedOut = "timed_out"
	// CloneHookFilesSkipped: it exited 0, but some files it wrote could
	// not go into the clone.
	CloneHookFilesSkipped = "files_skipped"
	// CloneHookNotRun: Legato could not run it.
	CloneHookNotRun = "not_run"
)

// Why a hook ran.
const (
	CloneHookCreate = "create"
	CloneHookAgain  = "again"
)

// cloneHookNoteTag opens every note and message about a clone hook.
const cloneHookNoteTag = "[legato clone hook] "

// CloneHookRecord is how a hook last ran on a clone, kept on it
// (job_clones.hook): names of files, never what they hold.
type CloneHookRecord struct {
	State      string              `json:"state"`
	Event      string              `json:"event"`
	ExitCode   int                 `json:"exit_code"`
	StartedAt  time.Time           `json:"started_at"`
	DurationMS int64               `json:"duration_ms"`
	Placed     []string            `json:"placed,omitempty"`
	Skipped    []clonehook.Skipped `json:"skipped,omitempty"`
	// Problem is why Legato could not run the hook or place its files.
	Problem string `json:"problem,omitempty"`
	// SetupPending: no agent has started in the clone since it was made,
	// because the hook refused, so the repository's setup commands are
	// still to run on the first start that works.
	SetupPending bool `json:"setup_pending,omitempty"`
}

// OK reports whether the clone got everything the hook gave.
func (r CloneHookRecord) OK() bool { return r.State == CloneHookOK }

// what says how it went, in a few words, for a note or a message.
func (r CloneHookRecord) what() string {
	switch r.State {
	case CloneHookOK:
		return "worked"
	case CloneHookFailed:
		return fmt.Sprintf("failed (exit %d after %s)", r.ExitCode, r.duration())
	case CloneHookTimedOut:
		return fmt.Sprintf("timed out after %s and was stopped", r.duration())
	case CloneHookFilesSkipped:
		var skipped []string
		for _, s := range r.Skipped {
			skipped = append(skipped, s.Name+" ("+s.Why+")")
		}
		return "ran, but these files could not go into the clone: " + strings.Join(skipped, ", ")
	default:
		return "could not run: " + r.Problem
	}
}

func (r CloneHookRecord) duration() time.Duration {
	return (time.Duration(r.DurationMS) * time.Millisecond).Round(100 * time.Millisecond)
}

func readCloneHookRecord(clone store.JobClone) (CloneHookRecord, bool) {
	var r CloneHookRecord
	if clone.Hook == "" || json.Unmarshal([]byte(clone.Hook), &r) != nil {
		return CloneHookRecord{}, false
	}
	return r, true
}

// CloneHookStore is what clone hooks keep and read.
type CloneHookStore interface {
	JobCloneByID(ctx context.Context, id int64) (*store.JobClone, error)
	RecordJobCloneHook(ctx context.Context, id int64, record string) error
	ListLiveJobClones(ctx context.Context) ([]store.JobClone, error)
	ListRunningExecutions(ctx context.Context) ([]store.Execution, error)
	ExecutionReadOnly(ctx context.Context, executionID string) (bool, error)
}

// CloneHooksOptions are what clone hooks need.
type CloneHooksOptions struct {
	Store CloneHookStore
	// DataDir holds each clone's hook folder: its out folder, emptied
	// once its files are placed, and its log.
	DataDir string
	// Hooks is a repository's hook as the settings have it now.
	Hooks func(ctx context.Context, repo string) (config.CloneHook, bool)
	// Env is the environment a hook starts from: Legato's own, by default.
	Env     func() []string
	Timeout time.Duration
	Now     func() time.Time
}

// CloneHooks runs clone hooks.
type CloneHooks struct {
	opts CloneHooksOptions

	mu     sync.Mutex
	locks  map[int64]*sync.Mutex // one run at a time per clone
	notify func(ctx context.Context, taskID, message string) error
}

// NewCloneHooks builds it.
func NewCloneHooks(opts CloneHooksOptions) *CloneHooks {
	if opts.Env == nil {
		opts.Env = os.Environ
	}
	if opts.Timeout == 0 {
		opts.Timeout = CloneHookTimeout
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &CloneHooks{opts: opts, locks: map[int64]*sync.Mutex{}}
}

// SetNotify gives it the way to tell a clone's agents that its hook ran
// again.
func (h *CloneHooks) SetNotify(notify func(ctx context.Context, taskID, message string) error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.notify = notify
}

// lock holds a clone's hook for one run: in this process, and against every
// other Legato process on the data folder (the operator's command, the
// server), since all of them run it in the same folder.
func (h *CloneHooks) lock(id int64) func() {
	h.mu.Lock()
	l, ok := h.locks[id]
	if !ok {
		l = &sync.Mutex{}
		h.locks[id] = l
	}
	h.mu.Unlock()
	l.Lock()
	file, err := h.lockFile(id)
	if err != nil {
		log.Printf("clone hook of clone %d: locking it against other processes: %v", id, err)
		return l.Unlock
	}
	return func() {
		_ = syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
		_ = file.Close()
		l.Unlock()
	}
}

// lockFile opens and locks the clone's hook.lock, waiting for another
// process's run to end.
func (h *CloneHooks) lockFile(id int64) (*os.File, error) {
	if err := os.MkdirAll(h.dir(id), 0o700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(filepath.Join(h.dir(id), "hook.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX); err != nil {
		_ = file.Close()
		return nil, err
	}
	return file, nil
}

func (h *CloneHooks) dir(id int64) string {
	return filepath.Join(h.opts.DataDir, cloneHookFolder, strconv.FormatInt(id, 10))
}

func (h *CloneHooks) logPath(id int64) string { return filepath.Join(h.dir(id), "hook.log") }

// CloneHookRun is who a hook runs for, and why.
type CloneHookRun struct {
	TaskID, ExecutionID string
	// Event is CloneHookCreate or CloneHookAgain; ForSpawn sets it.
	Event string
	// SetupPending is carried into the record (CloneHookRecord.SetupPending).
	SetupPending bool
}

// CloneHookOutcome is what a spawn's hook did, for its note and its prompt.
type CloneHookOutcome struct {
	Repo      string
	OnFailure string
	Record    CloneHookRecord
	// SetupDue: the clone's setup commands have not run yet (a refused
	// start left it), so this spawn runs them as for a fresh clone.
	SetupDue bool
	// HookGone: the repository has no hook now; Record is the last run of
	// one removed since, of which nothing is said.
	HookGone bool
}

// setupDue reports whether a spawn's clone is to be set up although it
// joined it.
func (o *CloneHookOutcome) setupDue() bool { return o != nil && o.SetupDue }

// ForSpawn runs the hook of the clone a spawn opened, when its repository
// has one: on a clone this spawn made (fresh), and on one it joined whose
// hook refuses and has not worked, so a retry never starts the agent in a
// clone that lacks what it must have. Nil when nothing ran. The error is a
// refusal: the hook refuses and did not work.
func (h *CloneHooks) ForSpawn(ctx context.Context, clone store.JobClone, fresh bool, run CloneHookRun) (*CloneHookOutcome, error) {
	if h == nil {
		return nil, nil
	}
	hook, ok := config.CloneHook{}, false
	if h.opts.Hooks != nil {
		hook, ok = h.opts.Hooks(ctx, clone.Repo)
	}
	if !ok {
		return h.pendingWithoutHook(ctx, clone, fresh), nil
	}
	unlock := h.lock(clone.ID)
	defer unlock()
	run.Event, run.SetupPending = CloneHookCreate, fresh
	if !fresh {
		// Read again under the lock: another spawn may have run it.
		if current, err := h.opts.Store.JobCloneByID(ctx, clone.ID); err == nil {
			clone = *current
		}
		prev, had := readCloneHookRecord(clone)
		run.SetupPending = had && prev.SetupPending
		if (had && prev.OK()) || (hook.OnFailure != config.CloneHookRefuse && !run.SetupPending) {
			return h.handOutSetup(ctx, clone, hook, prev, run.SetupPending), nil
		}
		run.Event = CloneHookAgain
	}
	record := h.run(ctx, clone, hook, run)
	outcome := &CloneHookOutcome{Repo: clone.Repo, OnFailure: hook.OnFailure, Record: record}
	if !record.OK() && hook.OnFailure == config.CloneHookRefuse {
		return outcome, fmt.Errorf("the clone hook of %s %s, and it refuses to start an agent then; its output is in Agent info and Remote › Job clones", clone.Repo, record.what())
	}
	// This start sets the clone up: nothing is pending after it.
	outcome.SetupDue = record.SetupPending
	if record.SetupPending {
		outcome.Record.SetupPending = false
		h.save(ctx, clone, outcome.Record)
	}
	return outcome, nil
}

// pendingWithoutHook is what a spawn gets for a clone whose repository has
// no hook now: nothing, unless a refused start left its setup pending (the
// operator removed the failing hook), when this spawn sets it up.
func (h *CloneHooks) pendingWithoutHook(ctx context.Context, clone store.JobClone, fresh bool) *CloneHookOutcome {
	if fresh || clone.Hook == "" {
		return nil
	}
	unlock := h.lock(clone.ID)
	defer unlock()
	if current, err := h.opts.Store.JobCloneByID(ctx, clone.ID); err == nil {
		clone = *current
	}
	prev, had := readCloneHookRecord(clone)
	if !had || !prev.SetupPending {
		return nil
	}
	prev.SetupPending = false
	h.save(ctx, clone, prev)
	return &CloneHookOutcome{Repo: clone.Repo, Record: prev, SetupDue: true, HookGone: true}
}

// handOutSetup is what a spawn that joins a clone whose hook worked gets:
// nothing, unless no agent has started there yet (a refused start), when
// this spawn sets it up and the clone is pending no more.
func (h *CloneHooks) handOutSetup(ctx context.Context, clone store.JobClone, hook config.CloneHook, prev CloneHookRecord, pending bool) *CloneHookOutcome {
	if !pending {
		return nil
	}
	prev.SetupPending = false
	h.save(ctx, clone, prev)
	return &CloneHookOutcome{Repo: clone.Repo, OnFailure: hook.OnFailure, Record: prev, SetupDue: true}
}

// save keeps a clone's record. The caller decides warn or refuse from the
// record it has, not the row; a row not written only makes a refusing hook
// run again on the next start, the safe side.
func (h *CloneHooks) save(ctx context.Context, clone store.JobClone, record CloneHookRecord) {
	data, _ := json.Marshal(record)
	// codeeval-ignore lost-errors/log-and-continue: the outcome is returned to the caller; the row is a record of it
	if err := h.opts.Store.RecordJobCloneHook(ctx, clone.ID, string(data)); err != nil {
		log.Printf("clone hook of %s: recording it: %v", clone.Path, err)
	}
}

// run runs the hook on a clone, places what it wrote, and records it.
func (h *CloneHooks) run(ctx context.Context, clone store.JobClone, hook config.CloneHook, who CloneHookRun) CloneHookRecord {
	event := who.Event
	dir := h.dir(clone.ID)
	out := filepath.Join(dir, "out")
	record := CloneHookRecord{Event: event, StartedAt: h.opts.Now().UTC(), SetupPending: who.SetupPending}
	defer func() {
		// Its files live only in the clone.
		_ = os.RemoveAll(out)
		h.save(ctx, clone, record)
		log.Printf("clone hook of %s (clone %d, %s): %s", clone.Repo, clone.ID, event, record.State)
	}()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		record.State, record.Problem = CloneHookNotRun, "its folder could not be made"
		return record
	}
	env := append(h.opts.Env(),
		"LEGATO_REPO="+clone.Repo, "LEGATO_REF="+clone.Ref, "LEGATO_BRANCH="+clone.Branch,
		"LEGATO_TASK_ID="+firstNonEmpty(who.TaskID, clone.TaskID), "LEGATO_EXECUTION_ID="+who.ExecutionID,
		"LEGATO_CLONE_ID="+strconv.FormatInt(clone.ID, 10), "LEGATO_CLONE_DIR="+clone.Path, "LEGATO_HOOK_EVENT="+event)
	res, err := clonehook.Run(ctx, hook.Run, clonehook.Options{OutDir: out, LogPath: h.logPath(clone.ID), Env: env, Timeout: h.opts.Timeout})
	record.DurationMS, record.ExitCode = res.Duration.Milliseconds(), res.ExitCode
	switch {
	case err != nil:
		record.State, record.Problem = CloneHookNotRun, "Legato could not start it"
		log.Printf("clone hook of %s: %v", clone.Path, err)
		return record
	case res.TimedOut:
		record.State = CloneHookTimedOut
		return record
	case res.ExitCode != 0:
		record.State = CloneHookFailed
		return record
	}
	placed, err := clonehook.Place(ctx, out, clone.Path)
	record.Placed, record.Skipped = placed.Placed, placed.Skipped
	switch {
	case err != nil:
		record.State, record.Problem = CloneHookNotRun, "its files could not be put into the clone"
		log.Printf("clone hook of %s: placing its files: %v", clone.Path, err)
	case len(placed.Skipped) > 0:
		record.State = CloneHookFilesSkipped
	default:
		record.State = CloneHookOK
	}
	return record
}

// note is the task note for a hook that did not work; "" for one that did.
func (o *CloneHookOutcome) note() string {
	if o == nil || o.HookGone || o.Record.OK() {
		return ""
	}
	then := "The agent was started anyway and told."
	if o.OnFailure == config.CloneHookRefuse {
		then = "The hook refuses to start an agent then, so none was started."
	}
	return cloneHookNoteTag + "The clone hook of " + o.Repo + " " + o.Record.what() + ". " + then +
		" Its output is in Agent info and Remote › Job clones."
}

// prompt tells the agent what the hook gave its clone, or that it failed.
func (o *CloneHookOutcome) prompt() string {
	if o == nil || o.HookGone {
		return ""
	}
	given := ""
	if len(o.Record.Placed) > 0 {
		given = "Before you started, the operator's clone hook put these files into your clone: " + strings.Join(o.Record.Placed, ", ") +
			". They may hold credentials: use them to run the app, and never print, commit, upload or send what they hold."
	}
	if o.Record.OK() {
		return given
	}
	failed := "The operator's clone hook, which gives this clone files it needs (such as .env files), " + o.Record.what() +
		". Expect files to be missing: if the work needs them, tell the operator, who can run the hook again, rather than guess why something fails."
	return strings.TrimSpace(given + "\n\n" + failed)
}

// CloneHookView is a clone's hook as the operator sees it.
type CloneHookView struct {
	CloneID int64  `json:"clone_id"`
	Repo    string `json:"repo"`
	// Configured: the repository has a hook now.
	Configured bool   `json:"configured"`
	OnFailure  string `json:"on_failure,omitempty"`
	// Record is how it last ran; nil when it never ran on this clone.
	Record *CloneHookRecord `json:"record,omitempty"`
	// HasLog: its output can be read (GET …/hook/log).
	HasLog bool `json:"has_log"`
	// Told are the tasks whose agents were told it ran again.
	Told []string `json:"told,omitempty"`
}

// View is a live clone's hook.
func (h *CloneHooks) View(ctx context.Context, id int64) (CloneHookView, error) {
	clone, err := h.opts.Store.JobCloneByID(ctx, id)
	if err != nil {
		return CloneHookView{}, err
	}
	return h.view(ctx, *clone), nil
}

func (h *CloneHooks) view(ctx context.Context, clone store.JobClone) CloneHookView {
	v := CloneHookView{CloneID: clone.ID, Repo: clone.Repo}
	if h.opts.Hooks != nil {
		if hook, ok := h.opts.Hooks(ctx, clone.Repo); ok {
			v.Configured, v.OnFailure = true, hook.OnFailure
		}
	}
	if record, ok := readCloneHookRecord(clone); ok {
		v.Record = &record
	}
	if info, err := os.Stat(h.logPath(clone.ID)); err == nil && info.Mode().IsRegular() {
		v.HasLog = true
	}
	return v
}

// Again runs a live clone's hook again, as the operator asks: its files
// replace the ones the clone has, and the clone's agents are told which.
// ErrNoCloneHook when its repository has none now.
func (h *CloneHooks) Again(ctx context.Context, id int64) (CloneHookView, error) {
	clone, err := h.opts.Store.JobCloneByID(ctx, id)
	if err != nil {
		return CloneHookView{}, err
	}
	if h.opts.Hooks == nil {
		return CloneHookView{}, ErrNoCloneHook
	}
	hook, ok := h.opts.Hooks(ctx, clone.Repo)
	if !ok {
		return CloneHookView{}, ErrNoCloneHook
	}
	h.Sweep(ctx)
	unlock := h.lock(clone.ID)
	// Read under the lock, and keep what the clone's next start owes it.
	if current, err := h.opts.Store.JobCloneByID(ctx, id); err == nil {
		clone = current
	}
	prev, _ := readCloneHookRecord(*clone)
	record := h.run(ctx, *clone, hook, CloneHookRun{Event: CloneHookAgain, SetupPending: prev.SetupPending})
	unlock()
	if current, err := h.opts.Store.JobCloneByID(ctx, id); err == nil {
		clone = current
	}
	view := h.view(ctx, *clone)
	view.Told = h.tellAgents(ctx, *clone, record)
	return view, nil
}

// Log is the output of the hook's last run on a live clone. It may hold a
// secret the hook printed: only the operator reads it.
func (h *CloneHooks) Log(ctx context.Context, id int64) ([]byte, error) {
	if _, err := h.opts.Store.JobCloneByID(ctx, id); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(h.logPath(id))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, store.ErrNotFound
	}
	return data, err
}

// Sweep removes the hook folders of clones that are gone.
func (h *CloneHooks) Sweep(ctx context.Context) {
	root := filepath.Join(h.opts.DataDir, cloneHookFolder)
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	live, err := h.opts.Store.ListLiveJobClones(ctx)
	if err != nil {
		return
	}
	for _, e := range entries {
		id, err := strconv.ParseInt(e.Name(), 10, 64)
		if err != nil || slices.ContainsFunc(live, func(c store.JobClone) bool { return c.ID == id }) {
			continue
		}
		_ = os.RemoveAll(filepath.Join(root, e.Name()))
	}
}

// tellAgents tells the agents that work in the clone and may change it
// that its hook ran again.
func (h *CloneHooks) tellAgents(ctx context.Context, clone store.JobClone, record CloneHookRecord) []string {
	h.mu.Lock()
	notify := h.notify
	h.mu.Unlock()
	if notify == nil {
		return nil
	}
	running, err := h.opts.Store.ListRunningExecutions(ctx)
	if err != nil {
		log.Printf("telling the agents of %s: %v", clone.Path, err)
		return nil
	}
	message := cloneHookNoteTag + "The operator ran your clone's hook again: it " + record.what() + "."
	if len(record.Placed) > 0 {
		message += " These files in your clone are new or replaced: " + strings.Join(record.Placed, ", ") +
			". They may hold credentials: use them to run the app, and never print, commit, upload or send what they hold."
	}
	var told []string
	for _, e := range running {
		taskID := firstNonEmpty(e.ExecutionTaskID, e.TaskID)
		if slices.Contains(told, taskID) || !slices.Contains(clone.TaskIDs, taskID) || !inUse(clone, []store.Execution{e}) {
			continue
		}
		if readOnly, err := h.opts.Store.ExecutionReadOnly(ctx, e.ID); err != nil || readOnly {
			continue
		}
		if err := notify(WithAgentSlot(ctx, clone.Slot), taskID, message); err != nil {
			log.Printf("telling %s its clone hook ran again: %v", taskID, err)
			continue
		}
		told = append(told, taskID)
	}
	return told
}
