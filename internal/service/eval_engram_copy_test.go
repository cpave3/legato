package service

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/engram"
	"github.com/cpave3/legato/internal/engine/store"
)

// The engram copy (LEG-922, spec LEG-905 § Shadow): a shadow's engram boots
// in a copy of its identity folder taken before the primary starts, under
// the data folder, removed when the shadow ends. Tests use a store of
// files in a temporary folder and a fake engram that reads and writes it:
// never the operator's own store.

// fileEngramCLI is an engram over a store of files: identities are the
// folders under <root>/identities, and a boot writes the session into the
// identity's folder, as engram does.
type fileEngramCLI struct {
	root string
}

func (f fileEngramCLI) Probe(context.Context) (engram.Where, error) {
	_, err := os.Stat(f.root)
	return engram.Where{Binary: "/opt/engram", Store: engram.Store{Root: f.root, Exists: err == nil}}, nil
}
func (f fileEngramCLI) List(context.Context) ([]engram.Identity, error) {
	entries, err := os.ReadDir(filepath.Join(f.root, "identities"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	var ids []engram.Identity
	for _, e := range entries {
		if e.IsDir() {
			ids = append(ids, engram.Identity{Name: e.Name()})
		}
	}
	return ids, err
}
func (f fileEngramCLI) Place(context.Context, string) (engram.Place, error) {
	return engram.Place{}, nil
}
func (f fileEngramCLI) Boot(_ context.Context, env []string, _ string) (engram.BootResult, error) {
	vars := map[string]string{}
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		vars[k] = v
	}
	session := filepath.Join(vars["ENGRAM_HOME"], "identities", vars["ENGRAM_IDENTITY"], "sessions", vars["ENGRAM_SESSION"])
	if err := os.MkdirAll(session, 0o700); err != nil {
		return engram.BootResult{}, err
	}
	return engram.BootResult{Packet: "# booted\n"}, os.WriteFile(filepath.Join(session, "journal.jsonl"), []byte("{}\n"), 0o600)
}
func (f fileEngramCLI) EndSession(context.Context, []string, string) error { return nil }
func (f fileEngramCLI) NewIdentity(context.Context, string, string) (string, error) {
	return "", errors.New("a test never issues an engram")
}
func (f fileEngramCLI) Memories(context.Context, string) ([]engram.Memory, error) { return nil, nil }
func (f fileEngramCLI) Threads(context.Context, string) ([]engram.Thread, error)  { return nil, nil }
func (f fileEngramCLI) RemoveMemory(context.Context, string, string) error        { return nil }
func (f fileEngramCLI) CloseThread(context.Context, string, string, string) error { return nil }

// fileEngrams is an engram service over a store of files at real (the
// operator's, in the test), and any store of its own a call names.
func fileEngrams(real string) *EngramService {
	return NewEngramService(EngramOptions{
		Config: func(context.Context) (config.EngramConfig, error) {
			return config.EngramConfig{Enabled: config.EngramAuto}, nil
		},
		Runner: func(_, home string) EngramCLI {
			if home == "" {
				return fileEngramCLI{root: real}
			}
			return fileEngramCLI{root: home}
		},
	})
}

// seedEngramStore makes a store of files with the identity name in it:
// its self-description, a memory, a session and its index.
func seedEngramStore(t *testing.T, names ...string) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "engram")
	for _, name := range names {
		dir := filepath.Join(root, "identities", name)
		for path, text := range map[string]string{
			"identity.md":                  "I am " + name,
			"memories/2026-12-01-abc.md":   "the sky is blue",
			"sessions/s1/journal.jsonl":    "{}\n",
			".index/memories.sqlite":       "SQLite format 3\x00 index of " + name,
			".index/.gitignore":            "*\n",
			"threads/2026-12-01-thread.md": "open work",
		} {
			full := filepath.Join(dir, path)
			if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(full, []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	return root
}

// treeDigest is every file under root with its content, for comparing a
// folder before and after.
func treeDigest(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		if d.IsDir() {
			out[rel+"/"] = ""
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		out[rel] = fmt.Sprintf("%x", sha256.Sum256(data))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func sameTree(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

const engramShadowWorkflow = `schema_version: 2
name: morning
title: Morning
inputs:
  at: {type: string, required: false}
  who: {type: string, required: false, default: mneme}
steps:
  - id: post
    type: agent.run
    with: {prompt: Check, engram: "${{ workflow.inputs.who }}"}
`

// copyWritingSpawner is a shadow's agent that writes into the engram store
// it boots in, as an engram session would, then is refused, so its run
// ends. It writes only where the trial's copy is; a primary's agent writes
// nothing.
type copyWritingSpawner struct {
	*fakeWorkflowAgentService
	copies  *EvalEngramCopies
	mu      sync.Mutex
	before  map[string]bool // for each run, whether a copy existed when its agent started
	written []string
}

func (s *copyWritingSpawner) SpawnWorkflowAgent(ctx context.Context, _, _ string, opts AgentSpawnOptions) (*store.AgentSession, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, _ := os.ReadDir(s.copies.Root())
	s.before[opts.WorkflowRunID] = len(entries) > 0
	home, err := s.copies.EngramHomeForRun(ctx, opts.WorkflowRunID)
	if err != nil {
		return nil, os.ErrPermission
	}
	memory := filepath.Join(home, "identities", opts.Engram, "memories", "2026-12-07-shadow.md")
	if err := os.WriteFile(memory, []byte("written by the shadow"), 0o600); err != nil {
		return nil, err
	}
	s.written = append(s.written, memory)
	return nil, os.ErrPermission
}

type engramShadowFixture struct {
	*shadowStartFixture
	real    string
	copies  *EvalEngramCopies
	spawner *copyWritingSpawner
}

func newEngramShadowFixture(t *testing.T, real string, configure func(*shadowStartFixture, *EvalShadowOptions)) *engramShadowFixture {
	t.Helper()
	f := &engramShadowFixture{real: real}
	spawner := &copyWritingSpawner{fakeWorkflowAgentService: &fakeWorkflowAgentService{}, before: map[string]bool{}}
	f.spawner = spawner
	f.shadowStartFixture = newShadowStartFixtureOpts(t, true, func(s *shadowStartFixture, opts *EvalShadowOptions) {
		f.copies = NewEvalEngramCopies(EvalEngramCopyOptions{Root: filepath.Join(t.TempDir(), EvalEngramCopiesFolder), Store: s.db, Engrams: fileEngrams(real)})
		spawner.copies = f.copies
		opts.Engrams = f.copies
		if configure != nil {
			configure(s, opts)
		}
	}, NewAgentRunExecutor(spawner))
	f.definition = parseControlWorkflow(t, engramShadowWorkflow)
	return f
}

func (f *engramShadowFixture) copiesLeft(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir(f.copies.Root())
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	return names
}

// AC 22: the shadow's engram boots in a copy taken before the primary
// started; the real ledger is unchanged by the shadow; the copy is removed
// when the shadow ends.
func TestAShadowsEngramBootsInACopyAndTheLedgerIsUnchanged(t *testing.T) {
	t.Parallel()
	real := seedEngramStore(t, "mneme", "argus")
	before := treeDigest(t, real)
	f := newEngramShadowFixture(t, real, nil)
	ctx := context.Background()

	primary, err := f.workflows.Start(ctx, f.definition, map[string]string{"at": "now"})
	if err != nil {
		t.Fatal(err)
	}
	if !f.spawner.before[primary.Run.ID] {
		t.Fatal("the primary's agent started before the shadow's engram was copied")
	}
	trial := f.only(t)
	if trial.Status != store.EvalTrialPending {
		t.Fatalf("trial = %+v", trial)
	}
	copied := filepath.Join(f.copies.Home(trial.ID), "identities", "mneme")
	if !sameTree(treeDigest(t, copied), treeDigest(t, filepath.Join(real, "identities", "mneme"))) {
		t.Fatal("the copy is not the whole identity folder, index included")
	}
	if _, err := os.Stat(filepath.Join(f.copies.Home(trial.ID), "identities", "argus")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("an engram the workflow does not name was copied: %v", err)
	}

	f.shadows.StartPending(ctx)
	trial = f.only(t)
	if len(f.spawner.written) != 1 || !strings.HasPrefix(f.spawner.written[0], f.copies.Home(trial.ID)+string(filepath.Separator)) {
		t.Fatalf("the shadow wrote %v, want one memory in its copy", f.spawner.written)
	}
	if after := treeDigest(t, real); !sameTree(before, after) {
		t.Fatalf("the real ledger changed:\nbefore %v\nafter  %v", before, after)
	}
	if trial.RunID == nil || f.runOf(t, trial).Run.Status != "failed" {
		t.Fatalf("the shadow's run has not ended: %+v", trial)
	}
	if left := f.copiesLeft(t); len(left) != 0 {
		t.Fatalf("copies left after the shadow ended: %v", left)
	}
}

// AC 23: a failed copy skips the shadow, engram_copy_failed, and leaves
// nothing behind.
func TestAFailedEngramCopySkipsTheShadow(t *testing.T) {
	t.Parallel()
	for name, spoil := range map[string]func(t *testing.T, real string){
		"no such engram": func(t *testing.T, real string) {
			if err := os.RemoveAll(filepath.Join(real, "identities", "mneme")); err != nil {
				t.Fatal(err)
			}
		},
		"a link inside the identity": func(t *testing.T, real string) {
			if err := os.Symlink(t.TempDir(), filepath.Join(real, "identities", "mneme", "memories", "elsewhere")); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			real := seedEngramStore(t, "mneme")
			spoil(t, real)
			f := newEngramShadowFixture(t, real, nil)
			ctx := context.Background()
			if _, err := f.workflows.Start(ctx, f.definition, map[string]string{"at": "now"}); err != nil {
				t.Fatal(err)
			}
			trial := f.only(t)
			if trial.Status != store.EvalTrialSkipped || !strings.HasPrefix(trial.Reason, EvalSkipEngramCopyFailed) {
				t.Fatalf("trial = %+v", trial)
			}
			f.shadows.StartPending(ctx)
			if trial := f.only(t); trial.RunID != nil {
				t.Fatalf("a shadow whose copy failed started: %+v", trial)
			}
			if left := f.copiesLeft(t); len(left) != 0 {
				t.Fatalf("a failed copy left %v", left)
			}
		})
	}
}

// No copy is taken when no shadow would start: a check before it skips
// the shadow, or the workflow boots no engram.
func TestNoEngramCopyWhenNoShadowWouldStart(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for name, setup := range map[string]func(*testing.T, *engramShadowFixture){
		"the sandbox off": func(_ *testing.T, f *engramShadowFixture) { f.sandboxOn = false },
		"max_concurrent": func(t *testing.T, f *engramShadowFixture) {
			// One trial already holds the only place; its copy is put aside.
			f.max = 1
			if _, err := f.workflows.Start(ctx, f.definition, map[string]string{"at": "first"}); err != nil {
				t.Fatal(err)
			}
			for _, name := range f.copiesLeft(t) {
				f.copies.Remove(name)
			}
		},
		"no engram in its steps": func(t *testing.T, f *engramShadowFixture) {
			f.definition = parseControlWorkflow(t, shadowedAgentWorkflow)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newEngramShadowFixture(t, seedEngramStore(t, "mneme"), nil)
			setup(t, f)
			if _, err := f.workflows.Start(ctx, f.definition, map[string]string{"at": "now"}); err != nil {
				t.Fatal(err)
			}
			if left := f.copiesLeft(t); len(left) != 0 {
				t.Fatalf("copies %v, want none", left)
			}
			if trials := f.trials(t); trials[0].Status == store.EvalTrialPending && name != "no engram in its steps" {
				t.Fatalf("the shadow was queued: %+v", trials[0])
			}
		})
	}

	// A budget check that skips the shadow runs before the copy.
	f := newEngramShadowFixture(t, seedEngramStore(t, "mneme"), func(_ *shadowStartFixture, opts *EvalShadowOptions) {
		opts.PreStart = []EvalTrialCheck{func(context.Context, EvalTrialCandidate) (string, error) { return "budget: spent", nil }}
	})
	if _, err := f.workflows.Start(ctx, f.definition, map[string]string{"at": "now"}); err != nil {
		t.Fatal(err)
	}
	if trial := f.only(t); trial.Reason != "budget: spent" || len(f.copiesLeft(t)) != 0 {
		t.Fatalf("trial %+v, copies %v", trial, f.copiesLeft(t))
	}
}

// A second telling of one primary makes no second trial and leaves no
// second copy.
func TestARepeatedPrimaryLeavesOneCopy(t *testing.T) {
	t.Parallel()
	f := newEngramShadowFixture(t, seedEngramStore(t, "mneme"), nil)
	ctx := context.Background()
	primary, err := f.workflows.Start(ctx, f.definition, map[string]string{"at": "now"})
	if err != nil {
		t.Fatal(err)
	}
	f.shadows.RunCreated(ctx, WorkflowRunCreated{Run: primary.Run, RawInputs: map[string]string{"at": "now"}})
	trial := f.only(t)
	if left := f.copiesLeft(t); len(left) != 1 || left[0] != trial.ID {
		t.Fatalf("copies %v, want only trial %s's", left, trial.ID)
	}
}

// An engram whose name is decided while the run runs cannot be copied
// before it starts: the shadow is skipped rather than boot the real one.
func TestAnEngramNamedByAStepsOutputCannotBeCopied(t *testing.T) {
	t.Parallel()
	f := newEngramShadowFixture(t, seedEngramStore(t, "mneme"), nil)
	f.definition = parseControlWorkflow(t, `schema_version: 2
name: morning
title: Morning
inputs:
  at: {type: string, required: false}
steps:
  - id: pick
    type: agent.run
    with: {prompt: Pick}
    outputs:
      who: {type: string}
  - id: post
    type: agent.run
    with: {prompt: Check, engram: "${{ steps.pick.outputs.who }}"}
`)
	if _, err := f.workflows.Start(context.Background(), f.definition, map[string]string{"at": "now"}); err != nil {
		t.Fatal(err)
	}
	if trial := f.only(t); trial.Status != store.EvalTrialSkipped || !strings.HasPrefix(trial.Reason, EvalSkipEngramCopyFailed) {
		t.Fatalf("trial = %+v", trial)
	}
}

// After a restart the sweep removes every copy no live trial holds: one
// with no trial, a half-made one, and that of a trial that ended; it keeps
// a pending trial's.
func TestTheSweepRemovesCopiesNoTrialHolds(t *testing.T) {
	t.Parallel()
	f := newEngramShadowFixture(t, seedEngramStore(t, "mneme"), nil)
	ctx := context.Background()
	if _, err := f.workflows.Start(ctx, f.definition, map[string]string{"at": "now"}); err != nil {
		t.Fatal(err)
	}
	pending := f.only(t)
	root := f.copies.Root()
	old := time.Now().Add(-time.Hour)
	for _, name := range []string{"et-gone", ".partial-et-x", "et-ended"} {
		dir := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Join(dir, "identities"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(dir, old, old); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.db.InsertEvalTrial(ctx, store.EvalTrial{ID: "et-ended", EvalName: "morning", Mode: store.TrialShadow, PrimaryRunID: "wr-other",
		Status: store.EvalTrialSkipped, Reason: EvalSkipSandboxOff, EvalJSON: "{}", VariantJSON: "{}", InputsJSON: "{}"}); err != nil {
		t.Fatal(err)
	}
	// A copy just made, whose trial is not written yet, is kept.
	if err := os.MkdirAll(filepath.Join(root, "et-new"), 0o700); err != nil {
		t.Fatal(err)
	}
	f.copies.Sweep(ctx)
	if left := f.copiesLeft(t); len(left) != 2 || !slices.Contains(left, "et-new") || !slices.Contains(left, pending.ID) {
		t.Fatalf("after the sweep: %v, want et-new and %s", left, pending.ID)
	}
}
