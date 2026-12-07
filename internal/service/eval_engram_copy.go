package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// The engram copy (LEG-922, spec LEG-905 § Shadow): a trial's agent that
// boots an engram boots it in a copy of the engram's identity folder, taken
// before the primary starts, so the trial never changes the real ledger.
// The copy is <data_dir>/eval-engrams/<trial>, a store of its own
// (ENGRAM_HOME) holding identities/<name> for each engram the workflow's
// agents boot, whole, index included. It is removed when the trial ends,
// and swept after a restart. A copy that cannot be taken skips the shadow
// (EvalSkipEngramCopyFailed). It is taken last of a shadow's pre-start
// checks, so no copy is taken for a shadow that would not start.

// EvalEngramCopiesFolder is the folder under the data folder that holds
// the trials' engram copies, one folder per trial.
const EvalEngramCopiesFolder = "eval-engrams"

// EvalSkipEngramCopyFailed is the reason of a trial skipped because its
// engram could not be copied ("engram_copy_failed: <why>").
const EvalSkipEngramCopyFailed = "engram_copy_failed"

// EvalEngramCopyGrace is how long a copy with no trial row is kept by the
// sweep: a copy is made just before its trial is written.
const EvalEngramCopyGrace = 10 * time.Minute

// evalEngramPartial starts the name of a copy still being made.
const evalEngramPartial = ".partial-"

// EvalEngramStores are the engram stores (EngramService): the operator's
// ("") and a store of its own.
type EvalEngramStores interface {
	In(ctx context.Context, home string) (EngramCLI, error)
}

// EvalEngramHomes find the engram copy a trial's run boots in: the agent
// service asks it for a trial's agent that names an engram.
type EvalEngramHomes interface {
	EngramHomeForRun(ctx context.Context, runID string) (string, error)
}

// EvalEngramCopyOptions are what EvalEngramCopies works with.
type EvalEngramCopyOptions struct {
	// Root is <data_dir>/eval-engrams.
	Root  string
	Store *store.Store
	// Engrams are the engram stores; nil copies nothing (a workflow that
	// boots an engram then skips its shadow).
	Engrams EvalEngramStores
	// Now is the clock of the sweep's grace; nil is time.Now.
	Now func() time.Time
}

// EvalEngramCopies takes, finds and removes the trials' engram copies.
type EvalEngramCopies struct {
	opts EvalEngramCopyOptions
}

// NewEvalEngramCopies makes the engram copies under opts.Root.
func NewEvalEngramCopies(opts EvalEngramCopyOptions) *EvalEngramCopies {
	return &EvalEngramCopies{opts: opts}
}

// Root is the folder of all copies.
func (c *EvalEngramCopies) Root() string { return c.opts.Root }

// Home is a trial's copy: the store (ENGRAM_HOME) its engrams boot in.
func (c *EvalEngramCopies) Home(trialID string) string {
	return filepath.Join(c.opts.Root, trialID)
}

func (c *EvalEngramCopies) now() time.Time {
	if c.opts.Now != nil {
		return c.opts.Now()
	}
	return time.Now()
}

// Take copies the engrams a shadow's workflow boots into its trial's copy:
// "" when it is taken (or none is needed), else the reason to skip the
// shadow. It is a trial's last pre-start check (EvalTrialEngrams).
func (c *EvalEngramCopies) Take(ctx context.Context, candidate EvalTrialCandidate) string {
	var definition workflowengine.Definition
	if err := json.Unmarshal([]byte(candidate.Primary.DefinitionJSON), &definition); err != nil {
		return copyFailed(fmt.Errorf("the workflow's definition: %w", err))
	}
	var inputs map[string]any
	if candidate.Primary.InputsJSON != "" {
		if err := json.Unmarshal([]byte(candidate.Primary.InputsJSON), &inputs); err != nil {
			return copyFailed(fmt.Errorf("the run's inputs: %w", err))
		}
	}
	names, err := EvalTrialEngramNames(&definition, inputs)
	if err != nil {
		return copyFailed(err)
	}
	if len(names) == 0 {
		return ""
	}
	if err := c.take(ctx, candidate.Trial.ID, names); err != nil {
		log.Printf("evals: copying the engrams of trial %s: %v", candidate.Trial.ID, err)
		return copyFailed(err)
	}
	return ""
}

func copyFailed(err error) string { return EvalSkipEngramCopyFailed + ": " + err.Error() }

// take copies each identity folder of names into the trial's copy, made
// beside it and moved into place, and checks engram lists each there.
func (c *EvalEngramCopies) take(ctx context.Context, trialID string, names []string) (err error) {
	if c.opts.Engrams == nil {
		return ErrEngramsOff
	}
	if c.opts.Root == "" || !validCopyName(trialID) {
		return fmt.Errorf("no place for the copy of trial %q", trialID)
	}
	real, err := c.opts.Engrams.In(ctx, "")
	if err != nil {
		return err
	}
	where, err := real.Probe(ctx)
	if err != nil {
		return err
	}
	if !where.Store.Exists || where.Store.Root == "" {
		return fmt.Errorf("engram's store %s is missing", where.Store.Root)
	}
	source, err := filepath.EvalSymlinks(where.Store.Root)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(c.opts.Root, 0o700); err != nil {
		return err
	}
	partial, err := os.MkdirTemp(c.opts.Root, evalEngramPartial+trialID+"-")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = os.RemoveAll(partial)
		}
	}()
	for _, name := range names {
		if !validCopyName(name) {
			return fmt.Errorf("%q is not an engram's name", name)
		}
		from := filepath.Join(source, "identities", name)
		if info, err := os.Lstat(from); err != nil || !info.IsDir() {
			return fmt.Errorf("engram %s has no identity folder in %s", name, where.Store.Root)
		}
		if err := copyIdentity(from, filepath.Join(partial, "identities", name)); err != nil {
			return fmt.Errorf("engram %s: %w", name, err)
		}
	}
	// engram must find each one in the copy, or the copy is not a store.
	copied, err := c.opts.Engrams.In(ctx, partial)
	if err != nil {
		return err
	}
	ids, err := copied.List(ctx)
	if err != nil {
		return fmt.Errorf("engram cannot read the copy: %w", err)
	}
	for _, name := range names {
		if !hasIdentity(ids, name) {
			return fmt.Errorf("engram does not list %s in the copy", name)
		}
	}
	if err := os.Rename(partial, c.Home(trialID)); err != nil {
		return err
	}
	return nil
}

// validCopyName is a single path element: a trial's ID or an engram's
// name.
func validCopyName(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, `/\`) && !strings.HasPrefix(name, ".")
}

// copyIdentity copies an identity folder, whole: folders and regular files
// with their modes. A link, or anything else, fails the copy: a link could
// lead the trial's engram back into the real store.
func copyIdentity(from, to string) error {
	return filepath.WalkDir(from, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(from, path)
		if err != nil {
			return err
		}
		dest := filepath.Join(to, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case info.IsDir():
			return os.MkdirAll(dest, info.Mode().Perm()|0o700)
		case info.Mode().IsRegular():
			return copyRegularFile(path, dest, info.Mode().Perm())
		default:
			return fmt.Errorf("%s is not a file or a folder (%s): it is not copied", rel, info.Mode().Type())
		}
	})
}

func copyRegularFile(from, to string, mode fs.FileMode) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode|0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// Remove removes a trial's copy, if it has one.
func (c *EvalEngramCopies) Remove(trialID string) {
	if c == nil || c.opts.Root == "" || !validCopyName(trialID) {
		return
	}
	// codeeval-ignore lost-errors/log-and-continue: a copy left behind is removed by the next sweep
	if err := os.RemoveAll(c.Home(trialID)); err != nil {
		log.Printf("evals: removing the engram copy of trial %s: %v", trialID, err)
	}
}

// EngramHomeForRun is the copy a trial's run boots its engrams in: the
// trial of the run, or of the run it was called from (workflow.run). An
// error for a run that is no trial's or whose trial has no copy.
func (c *EvalEngramCopies) EngramHomeForRun(ctx context.Context, runID string) (string, error) {
	if c.opts.Store == nil {
		return "", errors.New("no store to find the trial in")
	}
	seen := map[string]bool{}
	for runID != "" && !seen[runID] {
		seen[runID] = true
		trial, err := c.opts.Store.EvalTrialOfRun(ctx, runID)
		if err == nil {
			home := c.Home(trial.ID)
			if info, err := os.Lstat(home); err != nil || !info.IsDir() {
				return "", fmt.Errorf("trial %s has no engram copy", trial.ID)
			}
			return home, nil
		}
		if !errors.Is(err, store.ErrNotFound) {
			return "", err
		}
		view, err := c.opts.Store.GetWorkflowRun(ctx, runID)
		if err != nil {
			return "", err
		}
		runID = view.Run.ParentRunID
	}
	return "", errors.New("the run is no trial's")
}

// Sweep removes every copy no live trial holds: one whose trial is gone,
// skipped or unscored, or whose run has ended; a half-made one; and one
// with no trial row past EvalEngramCopyGrace. A pending trial's copy, and
// that of a trial whose run runs, are kept. Run at start and on the
// shadow starter's tick.
func (c *EvalEngramCopies) Sweep(ctx context.Context) {
	if c == nil || c.opts.Root == "" || c.opts.Store == nil {
		return
	}
	entries, err := os.ReadDir(c.opts.Root)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			log.Printf("evals: reading the engram copies: %v", err)
		}
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		if c.keep(ctx, name, entry) {
			continue
		}
		// codeeval-ignore lost-errors/log-and-continue: the next sweep tries again
		if err := os.RemoveAll(filepath.Join(c.opts.Root, name)); err != nil {
			log.Printf("evals: removing the engram copy %s: %v", name, err)
		}
	}
}

func (c *EvalEngramCopies) keep(ctx context.Context, name string, entry fs.DirEntry) bool {
	young := false
	if info, err := entry.Info(); err == nil {
		young = c.now().Sub(info.ModTime()) < EvalEngramCopyGrace
	}
	if strings.HasPrefix(name, evalEngramPartial) || !validCopyName(name) {
		return young && strings.HasPrefix(name, evalEngramPartial)
	}
	trial, err := c.opts.Store.GetEvalTrial(ctx, name)
	if errors.Is(err, store.ErrNotFound) {
		return young
	}
	if err != nil {
		// Unknown: keep it until the store can tell.
		return true
	}
	if trial.RunID == nil {
		return trial.Status == store.EvalTrialPending
	}
	view, err := c.opts.Store.GetWorkflowRun(ctx, *trial.RunID)
	if errors.Is(err, store.ErrNotFound) {
		return false
	}
	if err != nil {
		return true
	}
	return !WorkflowRunTerminal(view.Run.Status)
}

// EvalTrialEngramNames are the engrams a workflow's agents boot, sorted:
// each agent.run step's with.engram, an expression resolved from the run's
// inputs. An engram decided while the run runs (from a step's outputs, or
// in a loop's steps) cannot be known before it starts: an error.
func EvalTrialEngramNames(definition *workflowengine.Definition, inputs map[string]any) ([]string, error) {
	var names []string
	var walk func(steps []workflowengine.Step, nested bool) error
	walk = func(steps []workflowengine.Step, nested bool) error {
		for _, step := range steps {
			if err := walk(step.Steps, true); err != nil {
				return err
			}
			if step.Type != "agent.run" {
				continue
			}
			raw, ok := step.With["engram"].(string)
			if !ok || strings.TrimSpace(raw) == "" {
				continue
			}
			name := raw
			if strings.Contains(raw, "${{") {
				if nested {
					return fmt.Errorf("step %s names its engram as the run runs", step.ID)
				}
				resolved, err := definition.ResolveStep(step.ID, inputs, nil, nil)
				if err != nil {
					return fmt.Errorf("step %s names its engram as the run runs: %w", step.ID, err)
				}
				name, _ = resolved.With["engram"].(string)
				if strings.TrimSpace(name) == "" {
					// Its value comes from what the run has not done yet.
					return fmt.Errorf("step %s names its engram as the run runs", step.ID)
				}
			}
			if name = strings.TrimSpace(name); name != "" {
				names = append(names, name)
			}
		}
		return nil
	}
	if err := walk(definition.Steps, false); err != nil {
		return nil, err
	}
	slices.Sort(names)
	return slices.Compact(names), nil
}
