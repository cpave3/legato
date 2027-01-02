package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
)

// ApprovalSourceReeveChangeSet is the approval of a change set the Reeve
// proposed.
const ApprovalSourceReeveChangeSet = "reeve_change_set"

// Kinds of call in a change set.
const (
	CallAPI        = "api"
	CallRestart    = "restart"
	CallConfigEdit = "config_edit"
	CallLegato     = "legato"
)

// OptionNoRestart approves a set but leaves out its optional restart.
const OptionNoRestart = "allow_no_restart"

var (
	// ErrNeverCall: a call the Reeve may never make, whatever is approved.
	ErrNeverCall = errors.New("the Reeve may never make this call")
	// ErrEmptyChangeSet: a set with no calls.
	ErrEmptyChangeSet = errors.New("a change set needs at least one call")
)

// ChangeCall is one call of a change set, as the Reeve proposes it.
type ChangeCall struct {
	Kind   string          `json:"kind"`
	Method string          `json:"method,omitempty"`
	Path   string          `json:"path,omitempty"`
	Body   json.RawMessage `json:"body,omitempty"`
	// Edits are a config_edit's edits to config.yaml.
	Edits []ConfigEdit `json:"edits,omitempty"`
	// Args are a legato call's arguments: the subcommand and its flags,
	// run with no shell.
	Args []string `json:"args,omitempty"`
	// A host operation: a shell command, a file to write (its whole new
	// content), or a systemd unit with an action. AsRoot runs it as root.
	Command string `json:"command,omitempty"`
	File    string `json:"file,omitempty"`
	Content string `json:"content,omitempty"`
	Unit    string `json:"unit,omitempty"`
	Action  string `json:"action,omitempty"`
	System  bool   `json:"system,omitempty"`
	AsRoot  bool   `json:"as_root,omitempty"`
	// Optional marks a restart the person may untick: the change waits
	// for the next restart.
	Optional bool `json:"optional,omitempty"`
}

// ProposedCall is a call as the approval shows it and as Legato runs it:
// with its class, a plain description, its level, and for a setting its
// value before and after.
type ProposedCall struct {
	ChangeCall
	Class       string     `json:"class"`
	Description string     `json:"description"`
	Level       ReeveLevel `json:"level"`
	// LevelBy is what set the level: the class's level, a rule, the host
	// auto setting, a floor or "as root". An auto set is decided by it.
	LevelBy string `json:"level_by,omitempty"`
	Setting string `json:"setting,omitempty"`
	Before  any    `json:"before,omitempty"`
	After   any    `json:"after,omitempty"`
	// AppliesAtRestart: a restart-mode setting, which takes effect when
	// Legato restarts.
	AppliesAtRestart bool `json:"applies_at_restart,omitempty"`
	// Unreached are the running agents a new-agents-mode setting does not
	// reach.
	Unreached []string `json:"unreached,omitempty"`
	// Diff is a config_edit's diff of config.yaml; Check what loading the
	// edited copy said ("loads", or the error).
	Diff  string `json:"diff,omitempty"`
	Check string `json:"check,omitempty"`
	// Keeps says, for a config_edit that takes pinned settings out of
	// config.yaml, the file's values it keeps in the database (and those it
	// cannot), one line each.
	Keeps []string `json:"keeps,omitempty"`
}

// ChangeSetDetails is what the approval of a set holds: everything Legato
// will run, so a signature covers exactly that.
type ChangeSetDetails struct {
	ID       string         `json:"id"`
	Reason   string         `json:"reason"`
	Instance string         `json:"instance"`
	Level    ReeveLevel     `json:"level"`
	Calls    []ProposedCall `json:"calls"`
}

// CallResult is what one call of a set did.
type CallResult struct {
	Call   int    `json:"call"`
	State  string `json:"state"` // ran, failed, skipped
	Status int    `json:"status,omitempty"`
	Detail string `json:"detail,omitempty"`
}

// ChangeSetOutcome is what propose_changes answers.
type ChangeSetOutcome struct {
	ID         string `json:"id"`
	ApprovalID string `json:"approval_id"`
	// State is done or failed (a set that ran without asking and finished
	// within the wait: Report and Results say what each call did, and no
	// message follows), running (one that ran without asking and was still
	// running at the end of the wait: results follow as a message),
	// approved (Legato runs it now; results follow as a message), denied,
	// or pending (no decision within the wait).
	State string     `json:"state"`
	Level ReeveLevel `json:"level"`
	Note  string     `json:"note,omitempty"`
	// Report is what the set did, as the message would have said it
	// without its tag; set for done and failed.
	Report  string       `json:"report,omitempty"`
	Results []CallResult `json:"results,omitempty"`
}

// RouteClassifier says a call's class and a plain description of it, from
// the route class table and, where it makes the call riskier, its body.
type RouteClassifier func(method, path string, body []byte) (class, description string)

// CallRunner runs one API call with Legato's own authority, as the person
// would: its status and body.
type CallRunner func(ctx context.Context, method, path string, body []byte) (int, string, error)

// ChangeSetOptions wires a ChangeSetService.
type ChangeSetOptions struct {
	Store     *store.Store
	Approvals *ApprovalService
	Settings  *SettingsService
	Classify  RouteClassifier
	Run       CallRunner
	// ClassifyLegato classes a legato subcommand; RunLegato runs one on
	// the host (its exit code and output).
	ClassifyLegato func(args []string) (class, description string)
	RunLegato      func(ctx context.Context, args []string) (int, string, error)
	// HostExec runs a host operation's command; OutputDir is where the
	// whole output of one past the cap is kept (in the Reeve's folder).
	HostExec  HostExecutor
	OutputDir string
	// ConfigPath is config.yaml (config.ResolveConfigPath when nil).
	ConfigPath func() string
	// Restart restarts Legato, last in a set.
	Restart func()
	// Notify sends a message to a Reeve session ([legato change set] results, a
	// denial's note).
	Notify func(ctx context.Context, taskID, text string)
	// Watch tells the Reeve session what an agent a set started or
	// messaged does from now on (ReeveWatcher.Watch).
	Watch func(ctx context.Context, reeveTaskID, taskID string)
	// RunningAgents lists the task IDs of the agents running now, but the
	// Reeve's.
	RunningAgents func(ctx context.Context) []string
	Wait          time.Duration
	// ResultWait is how long propose_changes waits for a set that runs
	// without asking to finish (30 s when 0); HostResultWait is the same
	// for a set with a host call (90 s when 0, and never past the host
	// command timeout).
	ResultWait     time.Duration
	HostResultWait time.Duration
	Now            func() time.Time
}

// hostOutputGrace is how long past reeve.host_timeout a host call may take
// to end: its output is read for a while after it is stopped.
const hostOutputGrace = 3 * time.Second

// ChangeSetService proposes the Reeve's change sets as approvals and runs
// the approved ones.
type ChangeSetService struct {
	opts ChangeSetOptions

	mu sync.Mutex
	// held are sets Propose is about to run itself, which RunQueued leaves.
	held map[string]bool
	// waiters are the sets whose results Propose waits for, to answer
	// them in the tool call rather than as a message.
	waiters map[string]*changeSetWaiter
}

// changeSetWaiter is Propose waiting for a set it runs. Whichever of the
// run and the wait ends first decides who tells the Reeve: a run that ends
// while Propose still waits gives it the results, and sends no message.
type changeSetWaiter struct {
	done   chan struct{}
	result *changeSetResult
}

type changeSetResult struct {
	state   string
	report  string
	results []CallResult
}

func NewChangeSetService(opts ChangeSetOptions) *ChangeSetService {
	if opts.Wait == 0 {
		opts.Wait = 60 * time.Second
	}
	if opts.ResultWait == 0 {
		opts.ResultWait = 30 * time.Second
	}
	if opts.HostResultWait == 0 {
		opts.HostResultWait = 90 * time.Second
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &ChangeSetService{opts: opts, held: map[string]bool{}, waiters: map[string]*changeSetWaiter{}}
}

// Register makes the approval service queue approved sets.
func (c *ChangeSetService) Register() {
	c.opts.Approvals.RegisterResolver(ApprovalSourceReeveChangeSet, changeSetResolver{c})
}

func (c *ChangeSetService) devicesEnrolled(ctx context.Context) bool {
	devices, err := c.opts.Store.ListApprovalDevices(ctx, store.DeviceActive)
	return err == nil && len(devices) > 0
}

// Describe works out what a set of calls is: each call's class,
// description and level, a setting's before and after, and the set's
// level. A call the Reeve may never make refuses the set.
func (c *ChangeSetService) Describe(ctx context.Context, reason string, calls []ChangeCall) (ChangeSetDetails, error) {
	if len(calls) == 0 {
		return ChangeSetDetails{}, ErrEmptyChangeSet
	}
	cfg := config.Defaults()
	if c.opts.Settings != nil {
		if effective, err := c.opts.Settings.Effective(ctx); err == nil {
			cfg = effective
		}
	}
	enrolled := c.devicesEnrolled(ctx)
	details := ChangeSetDetails{Reason: strings.TrimSpace(reason), Instance: instanceName()}
	var levels []ReeveLevel
	for i, call := range calls {
		p := ProposedCall{ChangeCall: call}
		switch call.Kind {
		case CallRestart:
			p.Class, p.Description = "risky", "Restart Legato"
			if call.Optional {
				p.Description = "Restart Legato (you can leave this out: the change then waits for the next restart)"
			}
			p.resolve(cfg, enrolled, LevelCall{Calls: []string{"restart"}})
		case CallHostShell, CallEditFile, CallManageService:
			if err := c.describeHost(cfg, enrolled, i, &p); err != nil {
				return details, err
			}
		case CallLegato:
			if c.opts.ClassifyLegato == nil {
				return details, fmt.Errorf("call %d: legato commands cannot be run here", i+1)
			}
			p.Class, p.Description = c.opts.ClassifyLegato(call.Args)
			if p.Class == "never" {
				return details, fmt.Errorf("call %d (legato %s): %w: %s", i+1, strings.Join(call.Args, " "), ErrNeverCall, p.Description)
			}
			floor, why := legatoFloor(call.Args)
			p.resolve(cfg, enrolled, LevelCall{Calls: []string{"legato " + strings.Join(call.Args, " ")}, Floor: floor, FloorWhy: why})
		case CallConfigEdit:
			if len(call.Edits) == 0 {
				return details, fmt.Errorf("call %d: a config.yaml edit needs edits", i+1)
			}
			p.Class, p.Description = "risky", "Edit config.yaml"
			diff, loadErr, err := CheckConfigEdit(c.configPath(), call.Edits)
			if err != nil {
				return details, fmt.Errorf("call %d: %w", i+1, err)
			}
			if loadErr != "" {
				return details, fmt.Errorf("call %d: the edited config.yaml does not load: %s", i+1, loadErr)
			}
			p.Diff, p.Check = diff, "loads"
			if c.opts.Store != nil {
				keep, err := ConfigEditKeeps(ctx, c.opts.Store, c.configPath(), call.Edits)
				if err != nil {
					return details, fmt.Errorf("call %d: %w", i+1, err)
				}
				p.Keeps = keep.Lines()
			}
			// config.yaml can change anything, and pins what it names.
			level := LevelCall{Calls: []string{"config_edit"}, Floor: LevelApprove, FloorWhy: "an edit of config.yaml"}
			if key := editsOwnRule(call.Edits); key != "" {
				// One of the Reeve's own rules: a signature, as from Settings.
				if !enrolled {
					return details, fmt.Errorf("call %d (%s): %w", i+1, key, ErrNoDeviceEnrolled)
				}
				level.Floor, level.FloorWhy = LevelSigned, "one of the Reeve's own rules ("+key+")"
			}
			p.resolve(cfg, enrolled, level)
		case CallAPI, "":
			p.Kind = CallAPI
			p.Method = strings.ToUpper(strings.TrimSpace(call.Method))
			if p.Method == "" {
				p.Method = "GET"
			}
			if err := checkAPICall(p.Method, call.Path); err != nil {
				return details, fmt.Errorf("call %d: %w", i+1, err)
			}
			p.Class, p.Description = c.opts.Classify(p.Method, call.Path, call.Body)
			if why := c.decidesApproval(ctx, p.Method, call.Path); why != "" {
				p.Class, p.Description = "never", why
			}
			if p.Class == "never" {
				return details, fmt.Errorf("call %d (%s %s): %w: %s", i+1, p.Method, call.Path, ErrNeverCall, p.Description)
			}
			c.describeSetting(ctx, cfg, &p)
			floor, why := apiFloor(p.Method, call.Path)
			p.resolve(cfg, enrolled, LevelCall{Calls: []string{p.Method + " " + call.Path}, Floor: floor, FloorWhy: why})
		default:
			return details, fmt.Errorf("call %d: unknown kind %q", i+1, call.Kind)
		}
		levels = append(levels, p.Level)
		details.Calls = append(details.Calls, p)
	}
	details.Level = StrictestLevel(levels...)
	return details, nil
}

// resolve sets a call's level and what set it, from its class.
func (p *ProposedCall) resolve(cfg *config.Config, enrolled bool, call LevelCall) {
	call.Class = p.Class
	d := ResolveReeveLevel(cfg.Reeve, call, enrolled)
	p.Level, p.LevelBy = d.Level, d.By
}

// autoBy is what decided an auto set: what set each call's level.
func autoBy(calls []ProposedCall) string {
	var by []string
	for _, call := range calls {
		by = append(by, call.LevelBy)
	}
	return "auto: " + strings.Join(dedupe(by), ", ")
}

// approvalProducers are the Attention producers whose actions decide an
// approval or act on approval devices.
var approvalProducers = map[string]bool{"approvals": true, "devices": true}

// decidesApproval says why an API call is never the Reeve's though its
// route is not: an Attention item's action on a pending approval or an
// approval device decides it as the approval routes do. An item that
// cannot be found is refused too, since its producer is unknown. "" for
// any other call.
func (c *ChangeSetService) decidesApproval(ctx context.Context, method, path string) string {
	rest, ok := strings.CutPrefix(path, "/api/attention/")
	if !ok || method != http.MethodPost {
		return ""
	}
	id, action, ok := strings.Cut(rest, "/actions/")
	if !ok || id == "" || action == "" {
		return ""
	}
	item, err := c.opts.Store.GetAttentionItem(ctx, id)
	if err != nil {
		return "Take the action of an Attention item that cannot be found"
	}
	if approvalProducers[item.Producer] {
		return "Decide an approval through its Attention item"
	}
	return ""
}

// describeSetting adds a setting's before and after to a call that changes
// one, and what its mode means.
func (c *ChangeSetService) describeSetting(ctx context.Context, cfg *config.Config, p *ProposedCall) {
	key, ok := strings.CutPrefix(p.Path, "/api/config/settings/")
	if !ok || c.opts.Settings == nil {
		return
	}
	key, _ = url.PathUnescape(key)
	setting, found := config.LookupSetting(key)
	if !found {
		return
	}
	p.Setting = key
	if current, err := c.opts.Settings.Get(ctx, key); err == nil {
		p.Before = current.Value
	}
	switch p.Method {
	case "PUT":
		var body struct {
			Value json.RawMessage `json:"value"`
		}
		if json.Unmarshal(p.Body, &body) == nil {
			if v, err := config.DecodeSetting(setting, body.Value); err == nil {
				p.After = v
			}
		}
	case "DELETE":
		p.After, _ = config.SettingValue(config.Defaults(), key)
	}
	switch setting.Mode {
	case config.ModeRestart:
		p.AppliesAtRestart = true
	case config.ModeNewAgents:
		if c.opts.RunningAgents != nil {
			p.Unreached = c.opts.RunningAgents(ctx)
		}
	}
}

func (c *ChangeSetService) configPath() string {
	if c.opts.ConfigPath != nil {
		return c.opts.ConfigPath()
	}
	return config.ResolveConfigPath()
}

// writeConfigEdit writes a set's config.yaml edit, keeping in the database
// the values it takes out of the file (ConfigEditKeeps).
func (c *ChangeSetService) writeConfigEdit(ctx context.Context, set store.ReeveChangeSet, edits []ConfigEdit) (string, ConfigEditKeep, error) {
	if c.opts.Store == nil {
		backup, err := WriteConfigEdit(c.configPath(), edits)
		return backup, ConfigEditKeep{}, err
	}
	backup, keep, err := WriteConfigEditKeeping(ctx, c.opts.Store, c.configPath(), edits, "reeve change set "+set.ID)
	if err == nil && len(keep.Keep) > 0 && c.opts.Settings != nil {
		c.opts.Settings.changed()
	}
	return backup, keep, err
}

// optionalRestart reports whether a set's restart may be left out.
func optionalRestart(calls []ProposedCall) bool {
	for _, call := range calls {
		if call.Kind == CallRestart && call.Optional {
			return true
		}
	}
	return false
}

// Propose makes a change set of calls for a Reeve session and puts it to
// the person as one approval at its strictest level, then waits for the
// decision (60 seconds). A signed level with no device enrolled refuses
// the set.
func (c *ChangeSetService) Propose(ctx context.Context, taskID, reason string, calls []ChangeCall) (ChangeSetOutcome, error) {
	return c.propose(ctx, taskID, reason, calls, c.opts.Wait, true)
}

// propose is Propose waiting wait for a decision and, with runNow, running
// a set approved at once itself to answer its results.
func (c *ChangeSetService) propose(ctx context.Context, taskID, reason string, calls []ChangeCall, wait time.Duration, runNow bool) (ChangeSetOutcome, error) {
	details, err := c.Describe(ctx, reason, calls)
	if err != nil {
		return ChangeSetOutcome{}, err
	}
	if (details.Level == LevelSigned || details.Level == LevelVerified) && !c.devicesEnrolled(ctx) {
		return ChangeSetOutcome{}, ErrNoDeviceEnrolled
	}
	b := make([]byte, 5)
	_, _ = rand.Read(b)
	details.ID = "cs-" + hex.EncodeToString(b)
	raw, _ := json.Marshal(details.Calls)
	if err := c.opts.Store.InsertReeveChangeSet(ctx, store.ReeveChangeSet{ID: details.ID, TaskID: taskID, Reason: details.Reason, Level: string(details.Level), Calls: string(raw), Waiting: true}); err != nil {
		return ChangeSetOutcome{}, err
	}
	title := details.Reason
	if title == "" {
		title = fmt.Sprintf("%d changes from %s", len(details.Calls), c.opts.Approvals.ReeveName(ctx).Mid())
	}
	options := []ApprovalOption{{ID: "allow", Label: "Approve", Kind: ApprovalAllow}}
	if optionalRestart(details.Calls) {
		options = append(options, ApprovalOption{ID: OptionNoRestart, Label: "Approve without the restart", Kind: ApprovalAllow,
			Description: "The change is made; it takes effect at the next restart."})
	}
	options = append(options, ApprovalOption{ID: "deny", Label: "Deny", Kind: ApprovalDeny})
	auto := details.Level == LevelAuto
	approval, _, err := c.opts.Approvals.Submit(ctx, ApprovalInput{
		Source: ApprovalSourceReeveChangeSet, SourceKey: details.ID, TaskID: taskID,
		Title: title, Summary: changeSetSummary(details), Details: details,
		Signed: details.Level == LevelSigned || details.Level == LevelVerified, Verified: details.Level == LevelVerified,
		Options: options,
		// An auto set is decided as it is made: nobody is told to decide it,
		// nor is it announced, or Attention could list it as waiting.
		Quiet: auto,
	})
	if err != nil {
		return ChangeSetOutcome{}, err
	}
	_ = c.opts.Store.SetReeveChangeSetApproval(ctx, details.ID, approval.ID)
	out := ChangeSetOutcome{ID: details.ID, ApprovalID: approval.ID, State: "pending", Level: details.Level}
	if auto {
		// The person chose to let these run at once: the approval is
		// recorded as decided by what allowed it, and the set is queued.
		// Propose runs it itself and answers its results, unless it ends
		// in a restart, which would end this process before it answers.
		now := runNow && !hasRestart(details.Calls)
		if now {
			c.hold(details.ID, true)
		}
		_ = c.opts.Store.SetReeveChangeSetWaiting(context.Background(), details.ID, false)
		if _, err := c.opts.Approvals.Decide(ctx, approval.ID, ApprovalDecision{Decision: ApprovalAllow, Option: "allow", By: autoBy(details.Calls)}); err != nil {
			c.opts.Approvals.announceWaiting(ctx, approval.ID)
			c.hold(details.ID, false)
			return out, err
		}
		out.State = "approved"
		if now {
			return c.runNow(ctx, out, details.Calls), nil
		}
		return out, nil
	}
	decided, err := c.opts.Approvals.Wait(ctx, approval.ID, wait)
	_ = c.opts.Store.SetReeveChangeSetWaiting(context.Background(), details.ID, false)
	if err != nil || decided == nil {
		return out, nil
	}
	switch decided.Status {
	case store.ApprovalApproved:
		out.State = "approved"
	case store.ApprovalDenied, store.ApprovalDismissed:
		out.State = "denied"
		if decided.Decision != nil {
			out.Note = decided.Decision.Feedback
		}
	}
	return out, nil
}

func hasRestart(calls []ProposedCall) bool {
	for _, call := range calls {
		if call.Kind == CallRestart {
			return true
		}
	}
	return false
}

func (c *ChangeSetService) hold(id string, on bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if on {
		c.held[id] = true
	} else {
		delete(c.held, id)
	}
}

func (c *ChangeSetService) isHeld(id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.held[id]
}

// resultWait is how long Propose waits for a set's results: longer for a
// set with a host call, which may run a while, though never past the host
// command timeout, and always within the two minutes a tool call has.
func (c *ChangeSetService) resultWait(calls []ProposedCall, hostTimeout time.Duration) time.Duration {
	for _, call := range calls {
		if isHostCall(call.Kind) {
			return min(c.opts.HostResultWait, hostTimeout+hostOutputGrace)
		}
	}
	return c.opts.ResultWait
}

// runNow runs a set that was approved at once and waits for its results,
// up to resultWait. A set still running then is reported by message, as
// one the operator approved is.
func (c *ChangeSetService) runNow(ctx context.Context, out ChangeSetOutcome, calls []ProposedCall) ChangeSetOutcome {
	defer c.hold(out.ID, false)
	set, err := c.opts.Store.GetReeveChangeSet(ctx, out.ID)
	if err != nil || set.State != store.ChangeSetQueued {
		return out
	}
	if claimed, err := c.opts.Store.MoveReeveChangeSet(ctx, set.ID, store.ChangeSetQueued, store.ChangeSetRunning); err != nil || !claimed {
		return out
	}
	w := &changeSetWaiter{done: make(chan struct{})}
	c.mu.Lock()
	c.waiters[set.ID] = w
	c.mu.Unlock()
	hostTimeout := config.Defaults().Reeve.HostCommandTimeout()
	if c.opts.Settings != nil {
		if effective, err := c.opts.Settings.Effective(ctx); err == nil {
			hostTimeout = effective.Reeve.HostCommandTimeout()
		}
	}
	// The run is not the tool call's: it goes on if the call is given up.
	go c.run(context.WithoutCancel(ctx), *set, false)
	timer := time.NewTimer(c.resultWait(calls, hostTimeout))
	defer timer.Stop()
	select {
	case <-w.done:
	case <-timer.C:
	case <-ctx.Done():
	}
	c.mu.Lock()
	result := w.result
	delete(c.waiters, set.ID)
	c.mu.Unlock()
	if result == nil {
		out.State = "running"
		return out
	}
	out.State, out.Report, out.Results = result.state, result.report, result.results
	return out
}

// deliver gives a finished set's results to Propose when it still waits
// for them, and reports whether it did.
func (c *ChangeSetService) deliver(id string, result changeSetResult) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	w := c.waiters[id]
	if w == nil {
		return false
	}
	w.result = &result
	delete(c.waiters, id)
	close(w.done)
	return true
}

func changeSetSummary(d ChangeSetDetails) string {
	var parts []string
	for _, call := range d.Calls {
		parts = append(parts, call.Description)
	}
	return strings.Join(parts, "; ")
}

type changeSetResolver struct{ c *ChangeSetService }

func (r changeSetResolver) Resolve(ctx context.Context, approval Approval, decision ApprovalDecision) error {
	set, err := r.c.opts.Store.GetReeveChangeSet(ctx, approval.SourceKey)
	if err != nil {
		return err
	}
	if decision.Decision == ApprovalAllow {
		to := store.ChangeSetQueued
		if decision.Option == OptionNoRestart {
			to = store.ChangeSetQueuedNoRestart
		}
		_, err := r.c.opts.Store.MoveReeveChangeSet(ctx, set.ID, store.ChangeSetPending, to)
		return err
	}
	if moved, err := r.c.opts.Store.MoveReeveChangeSet(ctx, set.ID, store.ChangeSetPending, store.ChangeSetDenied); err != nil || !moved {
		return err
	}
	// The tool reports a denial it was waiting for; a later one is told.
	if current, err := r.c.opts.Store.GetReeveChangeSet(ctx, set.ID); err == nil && !current.Waiting && r.c.opts.Notify != nil {
		note := strings.TrimSpace(decision.Feedback)
		if note == "" {
			note = "(no note)"
		}
		r.c.opts.Notify(ctx, set.TaskID, fmt.Sprintf(ChangeSetTag+" The operator denied change set %s (%s). Their note: %s\nDo not propose the same change again in this session unless they ask.", set.ID, set.Reason, note))
	}
	return nil
}

// RunQueued runs the approved sets waiting to run, each once (a set is
// claimed by moving it to running), from what its approval holds.
func (c *ChangeSetService) RunQueued(ctx context.Context) int {
	sets, err := c.opts.Store.ListReeveChangeSets(ctx, "")
	if err != nil {
		return 0
	}
	ran := 0
	for _, set := range sets {
		if set.State != store.ChangeSetQueued && set.State != store.ChangeSetQueuedNoRestart {
			continue
		}
		if c.isHeld(set.ID) {
			// Propose runs it, and answers its results itself.
			continue
		}
		if claimed, err := c.opts.Store.MoveReeveChangeSet(ctx, set.ID, set.State, store.ChangeSetRunning); err != nil || !claimed {
			continue
		}
		c.run(ctx, set, set.State == store.ChangeSetQueuedNoRestart)
		ran++
	}
	return ran
}

// run runs a claimed set's calls in order, a restart last, stopping at the
// first failure, and tells the Reeve.
func (c *ChangeSetService) run(ctx context.Context, set store.ReeveChangeSet, noRestart bool) {
	var details ChangeSetDetails
	var decision *ApprovalDecision
	if approval, err := c.opts.Approvals.Get(ctx, set.ApprovalID); err == nil {
		_ = json.Unmarshal(approval.Details, &details)
		decision = approval.Decision
	}
	cfg := config.Defaults()
	if c.opts.Settings != nil {
		if effective, err := c.opts.Settings.Effective(ctx); err == nil {
			cfg = effective
		}
	}
	calls := details.Calls
	order := make([]int, len(calls))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool {
		return calls[order[a]].Kind != CallRestart && calls[order[b]].Kind == CallRestart
	})
	results := make([]CallResult, len(calls))
	failed, restart := false, false
	for _, i := range order {
		call := calls[i]
		results[i] = CallResult{Call: i + 1}
		switch {
		case failed:
			results[i].State = "skipped"
		case call.Kind == CallRestart && noRestart:
			results[i].State, results[i].Detail = "skipped", "left out by the operator: the change waits for the next restart"
		case call.Kind == CallRestart:
			results[i].State = "ran"
			restart = true
			c.auditAuto(ctx, set, decision, call, results[i])
		case isHostCall(call.Kind):
			res, _, output := c.runHost(ctx, cfg, set, i+1, call)
			results[i] = res
			failed = res.State == "failed"
			c.auditHost(ctx, set, decision, call, res, output)
		case call.Kind == CallLegato:
			exit, output, err := c.opts.RunLegato(ctx, call.Args)
			results[i].Status = exit
			switch {
			case err != nil:
				results[i].State, results[i].Detail, failed = "failed", err.Error(), true
			case exit != 0:
				results[i].State, results[i].Detail, failed = "failed", clip(strings.TrimSpace(output), 500), true
			default:
				results[i].State, results[i].Detail = "ran", clip(strings.TrimSpace(output), 300)
				c.watch(ctx, set.TaskID, call, "")
			}
			c.auditAuto(ctx, set, decision, call, results[i])
		case call.Kind == CallConfigEdit:
			if backup, keep, err := c.writeConfigEdit(ctx, set, call.Edits); err != nil {
				results[i].State, results[i].Detail, failed = "failed", err.Error(), true
			} else {
				results[i].State, results[i].Detail = "ran", keptReport(backup, keep)
			}
		case c.decidesApproval(ctx, strings.ToUpper(call.Method), call.Path) != "":
			// Checked again as it runs: never decide an approval.
			results[i].State, results[i].Detail, failed = "failed", c.decidesApproval(ctx, strings.ToUpper(call.Method), call.Path), true
		default:
			status, body, err := c.opts.Run(ctx, call.Method, call.Path, call.Body)
			results[i].Status = status
			if workflowMutation(call.ChangeCall) {
				// File conflicts include the current YAML. Starts include a
				// snapshot and graph. Neither belongs in a change report.
				switch {
				case status == 409 && call.Method == "PUT":
					body = "stale or conflicting file, read again and check triggers"
				case status < 300 && call.Method == "POST":
					body = workflowStartReceipt(body)
				default:
					body = RedactReeveText(body)
				}
			}
			switch {
			case err != nil:
				results[i].State, results[i].Detail, failed = "failed", err.Error(), true
			case status >= 400:
				results[i].State, results[i].Detail, failed = "failed", clip(strings.TrimSpace(body), 500), true
			case status >= 300:
				// A redirect is not followed: the call did not happen.
				results[i].State, results[i].Detail, failed = "failed", "the route answered with a redirect", true
			default:
				results[i].State, results[i].Detail = "ran", clip(strings.TrimSpace(body), 300)
				c.watch(ctx, set.TaskID, call, body)
			}
			c.auditAuto(ctx, set, decision, call, results[i])
		}
	}
	state := store.ChangeSetDone
	if failed {
		state = store.ChangeSetFailed
	} else if restart {
		state = store.ChangeSetRestarting
	}
	raw, _ := json.Marshal(results)
	// codeeval-ignore lost-errors/log-and-continue: the calls are applied and the Reeve is told below; a set not marked only stays running on its page, and running is claimed, so it never runs twice
	if err := c.opts.Store.FinishReeveChangeSet(ctx, set.ID, state, string(raw)); err != nil {
		log.Printf("reeve: change set %s: %v", set.ID, err)
	}
	report := changeSetReportBody(set.ID, set.Reason, calls, results, restart && !failed)
	if !c.deliver(set.ID, changeSetResult{state: state, report: report, results: results}) && c.opts.Notify != nil {
		c.opts.Notify(ctx, set.TaskID, ChangeSetTag+" "+report)
	}
	if restart && !failed && c.opts.Restart != nil {
		c.opts.Restart()
	}
}

// watch watches the agent a call that ran started or messaged, for the
// set's Reeve session.
func (c *ChangeSetService) watch(ctx context.Context, reeveTaskID string, call ProposedCall, body string) {
	taskID := agentStartedBy(call.ChangeCall, body)
	if taskID == "" {
		return
	}
	// The Reeve turned to the agent: its answer, so the agent no longer
	// waits on it (LEG-613).
	endReeveWaitOf(ctx, c.opts.Store, taskID)
	if c.opts.Watch != nil {
		c.opts.Watch(ctx, reeveTaskID, taskID)
	}
}

// agentStartedBy is the task whose agent a call that ran started, resumed
// or messaged: from its path, from the task_id an ephemeral spawn answers
// with, or from legato agent message's task; "" for any other call.
func agentStartedBy(call ChangeCall, body string) string {
	if call.Kind == CallLegato {
		if len(call.Args) >= 3 && call.Args[0] == "agent" && call.Args[1] == "message" && !strings.HasPrefix(call.Args[2], "-") {
			return call.Args[2]
		}
		return ""
	}
	if call.Kind != CallAPI || !strings.EqualFold(call.Method, http.MethodPost) {
		return ""
	}
	path, _, _ := strings.Cut(call.Path, "?")
	parts := strings.Split(strings.Trim(path, "/"), "/")
	switch {
	case len(parts) == 3 && parts[0] == "api" && parts[1] == "agents" && parts[2] == "spawn":
		var out struct {
			TaskID string `json:"task_id"`
		}
		_ = json.Unmarshal([]byte(body), &out)
		return out.TaskID
	case len(parts) == 4 && parts[0] == "api" && parts[1] == "tasks" && parts[3] == "agent":
		return parts[2]
	case len(parts) == 4 && parts[0] == "api" && parts[1] == "agents" && (parts[3] == "restart" || parts[3] == "resume"):
		return parts[2]
	case len(parts) == 4 && parts[0] == "api" && parts[1] == "agents" && parts[3] == "message-exact":
		return parts[2]
	case len(parts) == 5 && parts[0] == "api" && parts[1] == "agents" && parts[3] == "chimera" && parts[4] == "send":
		return parts[2]
	}
	return ""
}

// ChangeSetTag opens every message about a change set: its results, its
// denial. RestartTag opens the one that says Legato is back. The web UI and
// the TUI draw both as an event in the conversation, by their first line,
// not as a message from the operator.
const (
	ChangeSetTag = "[legato change set]"
	RestartTag   = "[legato restart]"
)

// changeSetReportLine and changeSetDeniedLine are the first lines of a
// change set's messages, as LegatoEvent reads them.
var (
	changeSetReportLine = regexp.MustCompile(`^Change set (cs-[0-9a-z]+) \(.*\): (\d+ of \d+ ran(?:, \d+ failed)?(?:, \d+ skipped)?)\.?$`)
	changeSetDeniedLine = regexp.MustCompile(`^The operator denied change set (cs-[0-9a-z]+)\b`)
)

// LegatoEvent reads a message Legato sent the Reeve that tells of
// something that happened (a change set's result or denial, Legato back
// from a restart): its kind and the one line a conversation shows for it,
// as cs-816f… · 1 of 1 ran ✓. ok is false for any other message. The web
// UI's legatoEventSummary reads them the same way.
func LegatoEvent(text string) (label, summary string, ok bool) {
	var body string
	switch {
	case strings.HasPrefix(text, ChangeSetTag):
		label, body = "change set", strings.TrimSpace(strings.TrimPrefix(text, ChangeSetTag))
	case strings.HasPrefix(text, RestartTag):
		label, body = "restart", strings.TrimSpace(strings.TrimPrefix(text, RestartTag))
	default:
		return "", "", false
	}
	first, _, _ := strings.Cut(body, "\n")
	first = strings.TrimSpace(first)
	short := func(id string) string {
		if len(id) > 7 {
			return id[:7] + "…"
		}
		return id
	}
	switch {
	case label == "change set" && changeSetReportLine.MatchString(first):
		m := changeSetReportLine.FindStringSubmatch(first)
		summary = short(m[1]) + " · " + m[2]
		if !strings.Contains(m[2], "failed") && !strings.Contains(m[2], "skipped") {
			summary += " ✓"
		}
		if strings.Contains(body, "Legato restarts now") {
			summary += " · restarting"
		}
	case label == "change set" && changeSetDeniedLine.MatchString(first):
		summary = short(changeSetDeniedLine.FindStringSubmatch(first)[1]) + " · denied"
	case label == "restart" && strings.HasPrefix(first, "Legato is back"):
		summary = "restart: back"
		if strings.Contains(body, "rolled back") {
			summary = "restart: rolled back"
		}
	default:
		summary = first
	}
	return label, summary, true
}

func workflowMutation(c ChangeCall) bool {
	parts := strings.Split(c.Path, "/")
	return len(parts) == 5 && parts[1] == "api" && parts[2] == "workflows" &&
		(c.Method == "POST" && parts[4] == "runs" || c.Method == "PUT" && parts[4] == "file")
}

// WorkflowRunView starts with run.id, before the definition that can
// exceed localAPI's response limit. Stop decoding at the identifier.
func workflowStartReceipt(body string) string {
	const fallback = "workflow started, see the change set and workflow runs"
	dec := json.NewDecoder(strings.NewReader(body))
	for _, want := range []any{json.Delim('{'), "run", json.Delim('{'), "id"} {
		if got, err := dec.Token(); err != nil || got != want {
			return fallback
		}
	}
	var id string
	if dec.Decode(&id) != nil || id == "" {
		return fallback
	}
	return "run_id=" + id
}

// changeSetReportBody is what each call of a set did: its first line the
// set, its reason and how many calls ran, then a line for each call.
func changeSetReportBody(id, reason string, calls []ProposedCall, results []CallResult, restarting bool) string {
	var b strings.Builder
	ran, failed, skipped := 0, 0, 0
	for _, r := range results {
		switch r.State {
		case "ran":
			ran++
		case "failed":
			failed++
		default:
			skipped++
		}
	}
	fmt.Fprintf(&b, "Change set %s (%s): %d of %d ran", id, reason, ran, len(results))
	if failed > 0 {
		fmt.Fprintf(&b, ", %d failed", failed)
	}
	if skipped > 0 {
		fmt.Fprintf(&b, ", %d skipped", skipped)
	}
	b.WriteString(".\n")
	for i, r := range results {
		desc := ""
		if i < len(calls) {
			desc = calls[i].Description
		}
		fmt.Fprintf(&b, "%d. %s: %s", r.Call, desc, r.State)
		if r.Status != 0 {
			fmt.Fprintf(&b, " (%d)", r.Status)
		}
		// Report failures, requested host output and compact receipts.
		// Other calls can return credentials even on success.
		outputShown := i < len(calls) && (isHostCall(calls[i].Kind) || calls[i].Kind == CallConfigEdit || workflowMutation(calls[i].ChangeCall) && calls[i].Method == "POST" || calls[i].Path == "/api/reeve/tickets/write")
		if r.Detail != "" && (r.State == "failed" || outputShown) {
			fmt.Fprintf(&b, ": %s", r.Detail)
		}
		b.WriteString("\n")
	}
	if restarting {
		b.WriteString("Legato restarts now; you will be told when it is back.\n")
	}
	return b.String()
}

// ChangeSetsOf lists a session's sets, for the conversation's compact
// lines.
func (c *ChangeSetService) ChangeSetsOf(ctx context.Context, taskID string) ([]store.ReeveChangeSet, error) {
	return c.opts.Store.ListReeveChangeSets(ctx, taskID)
}

// ReportRestarts tells the Reeve that Legato is back, for each set that
// ended in a restart before this process started (since): the restart's
// time and version, who asked and why, each step's result, the settings
// now in effect, or the rollback and its error. Each set is reported once.
func (c *ChangeSetService) ReportRestarts(ctx context.Context, since time.Time, version string) int {
	sets, err := c.opts.Store.ListReeveChangeSets(ctx, "")
	if err != nil {
		return 0
	}
	reported := 0
	for _, set := range sets {
		if set.State != store.ChangeSetRestarting {
			continue
		}
		updated, err := time.Parse("2006-01-02T15:04:05.000Z", set.UpdatedAt)
		if err != nil || !updated.Before(since) {
			continue
		}
		var record *store.RestartRecord
		if records, err := c.opts.Store.ListRestartRecords(ctx, 1); err == nil && len(records) == 1 {
			record = &records[0]
		}
		final := store.ChangeSetDone
		if record != nil && record.State == store.RestartRolledBack {
			final = store.ChangeSetFailed
		}
		if moved, err := c.opts.Store.MoveReeveChangeSet(ctx, set.ID, store.ChangeSetRestarting, final); err != nil || !moved {
			continue
		}
		reported++
		if c.opts.Notify != nil {
			c.opts.Notify(ctx, set.TaskID, c.backMessage(ctx, set, record, since, version))
		}
	}
	return reported
}

func (c *ChangeSetService) backMessage(ctx context.Context, set store.ReeveChangeSet, record *store.RestartRecord, since time.Time, version string) string {
	var calls []ProposedCall
	_ = json.Unmarshal([]byte(set.Calls), &calls)
	var results []CallResult
	_ = json.Unmarshal([]byte(set.Results), &results)
	var b strings.Builder
	fmt.Fprintf(&b, RestartTag+" Legato is back: running %s since %s.\n", version, since.UTC().Format("15:04:05 UTC"))
	fmt.Fprintf(&b, "The restart was asked for by you (the Reeve), in change set %s: %s.\n", set.ID, set.Reason)
	if record != nil && record.State == store.RestartRolledBack {
		fmt.Fprintf(&b, "The restart failed and was rolled back: %s\nThe configuration from before is in effect again.\n", record.Failure)
	}
	for i, r := range results {
		desc := ""
		if i < len(calls) {
			desc = calls[i].Description
		}
		state := r.State
		if state == "ran" {
			state = "applied"
		}
		if record != nil && record.State == store.RestartRolledBack && r.State == "ran" {
			state = "rolled back"
		}
		fmt.Fprintf(&b, "%d. %s: %s\n", r.Call, desc, state)
	}
	if record == nil || record.State != store.RestartRolledBack {
		var now []string
		for _, call := range calls {
			if call.Setting != "" && call.AppliesAtRestart {
				now = append(now, call.Setting)
			}
		}
		if c.opts.Settings != nil {
			if pending, err := c.opts.Settings.PendingRestart(ctx); err == nil {
				now = append(now, pending...)
			}
		}
		if len(now) > 0 {
			fmt.Fprintf(&b, "Now in effect: %s.\n", strings.Join(dedupe(now), ", "))
		}
	}
	return b.String()
}

func dedupe(values []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, v := range values {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

// ImportOutcome is what an import proposed: the change set's approval, and
// the keys of the file that no API changes (file-only ones), left out.
type ImportOutcome struct {
	ID         string   `json:"id"`
	ApprovalID string   `json:"approval_id"`
	Level      string   `json:"level"`
	Calls      int      `json:"calls"`
	Skipped    []string `json:"skipped,omitempty"`
}

// ProposeImport turns a file shaped like config.yaml (legato config
// export) into one change set for the person to approve: a call setting
// each registered setting it gives, and one saving each list entry. It
// does not wait for the decision.
func (c *ChangeSetService) ProposeImport(ctx context.Context, data []byte, by string) (ImportOutcome, error) {
	imported, err := config.LoadBytes(data)
	if err != nil {
		return ImportOutcome{}, fmt.Errorf("the file does not load: %w", err)
	}
	var calls []ChangeCall
	var skipped []string
	for _, key := range imported.PinnedSettingsAndOthers() {
		setting, ok := config.LookupSetting(key)
		if !ok {
			if config.IsFileOnly(key) {
				skipped = append(skipped, key)
			}
			continue
		}
		value, err := config.SettingValue(imported, setting.Key)
		if err != nil {
			continue
		}
		body, _ := json.Marshal(map[string]any{"value": value})
		calls = append(calls, ChangeCall{Kind: CallAPI, Method: "PUT", Path: "/api/config/settings/" + url.PathEscape(setting.Key), Body: body})
	}
	for _, l := range config.EntryListDefs() {
		for _, name := range imported.FileEntries(l.Key) {
			value, ok, err := config.EntryValue(imported, l.Key, name)
			if err != nil || !ok {
				continue
			}
			body, _ := json.Marshal(map[string]any{"value": value})
			calls = append(calls, ChangeCall{Kind: CallAPI, Method: "PUT", Path: "/api/config/lists/" + url.PathEscape(l.Key) + "/" + url.PathEscape(name), Body: body})
		}
	}
	if len(calls) == 0 {
		return ImportOutcome{Skipped: skipped}, errors.New("the file holds no setting that can be imported")
	}
	out, err := c.propose(ctx, "", "Import settings ("+by+")", calls, time.Millisecond, false)
	if err != nil {
		return ImportOutcome{Skipped: skipped}, err
	}
	return ImportOutcome{ID: out.ID, ApprovalID: out.ApprovalID, Level: string(out.Level), Calls: len(calls), Skipped: skipped}, nil
}

// apiMethods are the methods a change set's API call may use.
var apiMethods = map[string]bool{"GET": true, "POST": true, "PUT": true, "PATCH": true, "DELETE": true}

// checkAPICall refuses a method or path that is not a plain route of
// Legato's API: an unknown method, a path that does not parse, has spaces
// or control characters, or is not in its clean form (no //, . or ..).
func checkAPICall(method, target string) error {
	if !apiMethods[method] {
		return fmt.Errorf("%q is not a method a change may use", method)
	}
	for _, r := range target {
		if r <= ' ' || r == 0x7f {
			return fmt.Errorf("%q has a space or a control character", target)
		}
	}
	u, err := url.ParseRequestURI(target)
	if err != nil || u.Scheme != "" || u.Host != "" || u.Fragment != "" {
		return fmt.Errorf("%q is not a path of Legato's API", target)
	}
	if !strings.HasPrefix(u.Path, "/api/") || path.Clean(u.Path) != u.Path {
		return fmt.Errorf("%q is not a route of Legato's API in its plain form", target)
	}
	return nil
}

// editsOwnRule names the first of the Reeve's own rules that edits touch:
// the rule's key, a parent of it (replacing the whole object) or a part of
// it; "" for none.
func editsOwnRule(edits []ConfigEdit) string {
	var rules []string
	for _, s := range config.Settings() {
		if s.OwnRule {
			rules = append(rules, s.Key)
		}
	}
	for _, l := range config.EntryListDefs() {
		if l.OwnRule {
			rules = append(rules, l.Key)
		}
	}
	for _, e := range edits {
		// A key into a list (reeve.rules[0].level) edits the list.
		key := config.PlainKey(strings.TrimSpace(e.Key))
		for _, rule := range rules {
			if key == rule || strings.HasPrefix(rule, key+".") || strings.HasPrefix(key, rule+".") {
				return rule
			}
		}
	}
	return ""
}
