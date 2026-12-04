package service

import (
	"bytes"
	"context"
	"errors"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
)

// gitCloner makes each new clone a git repository that ignores .env* (and
// records it in the store, as RepositoryService does); a task's next agent
// joins its live clone.
type gitCloner struct {
	store *store.Store
	root  string
	files map[string]string
}

func (c *gitCloner) JobClone(ctx context.Context, req JobCloneRequest) (store.JobClone, error) {
	if own, err := c.store.LiveJobCloneForTask(ctx, req.TaskID, req.Repo); err == nil {
		return *own, nil
	}
	path := filepath.Join(c.root, "jobs", req.ExecutionID, "widget")
	if err := os.MkdirAll(path, 0o755); err != nil {
		return store.JobClone{}, err
	}
	files := map[string]string{".gitignore": ".env*\n"}
	for name, body := range c.files {
		files[name] = body
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(path, name), []byte(body), 0o644); err != nil {
			return store.JobClone{}, err
		}
	}
	for _, args := range [][]string{{"init", "--quiet"}, {"add", "-A"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = path
		if out, err := cmd.CombinedOutput(); err != nil {
			return store.JobClone{}, errors.New(string(out))
		}
	}
	clone := store.JobClone{ExecutionID: req.ExecutionID, TaskID: req.TaskID, Repo: req.Repo, Ref: req.Ref, Branch: "legato/" + req.TaskID,
		Path: path, CreatedAt: time.Now(), TaskIDs: []string{req.TaskID}, Slot: store.SlotMain}
	id, err := c.store.CreateJobClone(ctx, clone)
	clone.ID = id
	return clone, err
}

// hookedService is an agent service whose clones of acme/widget run hook.
type hookedService struct {
	svc    AgentService
	store  *store.Store
	tmux   *mockTmux
	hooks  *CloneHooks
	cloner *gitCloner
	mu     sync.Mutex
	hook   *config.CloneHook
}

func newHookedService(t *testing.T, hook *config.CloneHook) *hookedService {
	t.Helper()
	svc, s, mt := sandboxedService(t, &fakeBackend{})
	h := &hookedService{svc: svc, store: s, tmux: mt, hook: hook}
	h.cloner = &gitCloner{store: s, root: t.TempDir()}
	h.hooks = NewCloneHooks(CloneHooksOptions{Store: s, DataDir: t.TempDir(), Hooks: func(_ context.Context, repo string) (config.CloneHook, bool) {
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.hook == nil || repo != "acme/widget" {
			return config.CloneHook{}, false
		}
		return *h.hook, true
	}})
	agents := svc.(*agentService)
	agents.SetRepositories(h.cloner)
	agents.SetCloneHooks(h.hooks)
	createTask(t, s, "task-1")
	return h
}

func (h *hookedService) setHook(hook *config.CloneHook) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.hook = hook
}

func (h *hookedService) spawn() error {
	return h.svc.SpawnAgent(context.Background(), "task-1", 0, 0, AgentSpawnOptions{Repo: "acme/widget", Ref: "release/2"})
}

func (h *hookedService) clone(t *testing.T) store.JobClone {
	t.Helper()
	c, err := h.store.LiveJobCloneForTask(context.Background(), "task-1", "acme/widget")
	if err != nil {
		t.Fatal(err)
	}
	return *c
}

func (h *hookedService) notes(t *testing.T) []string {
	t.Helper()
	notes, err := h.store.ListTaskNotes(context.Background(), "task-1")
	if err != nil {
		t.Fatal(err)
	}
	var bodies []string
	for _, n := range notes {
		bodies = append(bodies, n.Body)
	}
	return bodies
}

func (h *hookedService) prompt(t *testing.T) string {
	t.Helper()
	path := h.tmux.envVarsFor("legato-task-1")["LEGATO_ROLE_PROMPT_FILE"]
	if path == "" {
		return "" // no launch prompt
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestACloneOfARepositoryWithNoHookRunsNone(t *testing.T) {
	h := newHookedService(t, nil)
	if err := h.spawn(); err != nil {
		t.Fatal(err)
	}
	if c := h.clone(t); c.Hook != "" {
		t.Errorf("hook record = %q", c.Hook)
	}
	if len(h.notes(t)) != 0 || strings.Contains(h.prompt(t), "hook") {
		t.Errorf("notes %v; prompt:\n%s", h.notes(t), h.prompt(t))
	}
}

func TestAFreshCloneGetsTheFilesItsHookWritesBeforeTheAgentStarts(t *testing.T) {
	h := newHookedService(t, &config.CloneHook{Repo: "acme/widget", Run: `
		printf 'KEY=%s\n' "$LEGATO_REPO $LEGATO_REF $LEGATO_TASK_ID $LEGATO_HOOK_EVENT" > "$LEGATO_HOOK_OUT/.env.local"
		mkdir -p "$LEGATO_HOOK_OUT/api" && echo SECRET-FILE > "$LEGATO_HOOK_OUT/api/.env"
		test -z "$YG_PRIMARY" || echo "YG_PRIMARY leaked" > "$LEGATO_HOOK_OUT/.env.yg"`})
	if err := h.spawn(); err != nil {
		t.Fatal(err)
	}
	c := h.clone(t)
	data, err := os.ReadFile(filepath.Join(c.Path, ".env.local"))
	if err != nil || string(data) != "KEY=acme/widget release/2 task-1 create\n" {
		t.Fatalf(".env.local = %q, %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(c.Path, ".env.yg")); err == nil {
		t.Error("the hook saw Yggdrasil's variables")
	}
	record, ok := readCloneHookRecord(c)
	if !ok || record.State != CloneHookOK || strings.Join(record.Placed, ",") != ".env.local,api/.env" {
		t.Fatalf("record = %+v (%q)", record, c.Hook)
	}
	if strings.Contains(c.Hook, "SECRET-FILE") || strings.Contains(c.Hook, "KEY=") {
		t.Errorf("the record holds what the files hold: %s", c.Hook)
	}
	if len(h.notes(t)) != 0 {
		t.Errorf("a hook that worked left notes: %v", h.notes(t))
	}
	if p := h.prompt(t); !strings.Contains(p, ".env.local") || !strings.Contains(p, "api/.env") || strings.Contains(p, "SECRET-FILE") {
		t.Errorf("the prompt does not name the files the hook gave:\n%s", p)
	}
}

func TestAFailedHookWarnsAndTheAgentStartsWithoutItsOutput(t *testing.T) {
	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	h := newHookedService(t, &config.CloneHook{Repo: "acme/widget", Run: `echo SECRET-123; echo SECRET-123 >&2; echo X > "$LEGATO_HOOK_OUT/.env"; exit 4`, OnFailure: config.CloneHookWarn})
	if err := h.spawn(); err != nil {
		t.Fatalf("a warning hook kept the agent from starting: %v", err)
	}
	if !h.tmux.sessions["legato-task-1"] {
		t.Fatal("no agent")
	}
	notes := h.notes(t)
	if len(notes) != 1 || !strings.HasPrefix(notes[0], "[legato clone hook]") || !strings.Contains(notes[0], "exit 4") || !strings.Contains(notes[0], "acme/widget") {
		t.Fatalf("notes = %v", notes)
	}
	c := h.clone(t)
	if _, err := os.Stat(filepath.Join(c.Path, ".env")); err == nil {
		t.Error("a failed hook's files were placed")
	}
	record, _ := readCloneHookRecord(c)
	if record.State != CloneHookFailed || record.ExitCode != 4 {
		t.Errorf("record = %+v", record)
	}
	for where, text := range map[string]string{"the note": notes[0], "the record": c.Hook, "the log": logged.String(), "the prompt": h.prompt(t)} {
		if strings.Contains(text, "SECRET-123") {
			t.Errorf("%s holds what the hook printed: %s", where, text)
		}
	}
	if !strings.Contains(h.prompt(t), "hook") {
		t.Errorf("the agent is not told the hook failed:\n%s", h.prompt(t))
	}
	if out, err := h.hooks.Log(context.Background(), c.ID); err != nil || !strings.Contains(string(out), "SECRET-123") {
		t.Errorf("the hook's log = %q, %v", out, err)
	}
}

func TestARefusingHookThatFailsStartsNoAgentUntilItWorks(t *testing.T) {
	h := newHookedService(t, &config.CloneHook{Repo: "acme/widget", Run: "exit 1", OnFailure: config.CloneHookRefuse})
	err := h.spawn()
	if err == nil || !strings.Contains(err.Error(), "hook") {
		t.Fatalf("spawn = %v", err)
	}
	if h.tmux.sessions["legato-task-1"] {
		t.Fatal("an agent started")
	}
	if notes := h.notes(t); len(notes) != 1 || !strings.HasPrefix(notes[0], "[legato clone hook]") {
		t.Fatalf("notes = %v", notes)
	}

	// Again, still failing: the joined clone's hook runs again.
	if err := h.spawn(); err == nil {
		t.Fatal("started in a clone whose hook failed")
	}
	if notes := h.notes(t); len(notes) != 2 {
		t.Fatalf("the hook did not run again: notes = %v", notes)
	}

	h.setHook(&config.CloneHook{Repo: "acme/widget", Run: `echo OK=1 > "$LEGATO_HOOK_OUT/.env"`, OnFailure: config.CloneHookRefuse})
	if err := h.spawn(); err != nil {
		t.Fatal(err)
	}
	c := h.clone(t)
	if data, err := os.ReadFile(filepath.Join(c.Path, ".env")); err != nil || string(data) != "OK=1\n" {
		t.Errorf(".env = %q, %v", data, err)
	}
	if record, _ := readCloneHookRecord(c); record.State != CloneHookOK || record.Event != CloneHookAgain {
		t.Errorf("record = %+v", record)
	}
}

// A refused start leaves the clone its retry joins: the repository's setup
// commands, which never ran, run once the hook works, and only then.
func TestTheSetupOfACloneWhoseHookRefusedRunsOnTheStartThatWorks(t *testing.T) {
	working := &config.CloneHook{Repo: "acme/widget", Run: `echo OK=1 > "$LEGATO_HOOK_OUT/.env"`, OnFailure: config.CloneHookRefuse}
	for name, fixHook := range map[string]func(h *hookedService, t *testing.T){
		"by the next start": func(h *hookedService, t *testing.T) { h.setHook(working) },
		"by the operator running it again first": func(h *hookedService, t *testing.T) {
			h.setHook(working)
			if _, err := h.hooks.Again(context.Background(), h.clone(t).ID); err != nil {
				t.Fatal(err)
			}
		},
		"by the operator removing the hook": func(h *hookedService, t *testing.T) { h.setHook(nil) },
	} {
		t.Run(name, func(t *testing.T) {
			h := newHookedService(t, &config.CloneHook{Repo: "acme/widget", Run: "exit 1", OnFailure: config.CloneHookRefuse})
			h.cloner.files = map[string]string{".legato.toml": "[setup]\nrun = [\"pnpm install\"]\n"}
			if err := h.spawn(); err == nil {
				t.Fatal("started in a clone whose hook failed")
			}
			fixHook(h, t)
			if err := h.spawn(); err != nil {
				t.Fatal(err)
			}
			if lines := h.tmux.sentLinesFor("legato-task-1"); len(lines) == 0 || !strings.Contains(lines[0], "clone setup") {
				t.Fatalf("the setup did not run on the start that worked: %v", lines)
			}

			// The agent after it joins a clone that is set up.
			h.tmux.Kill("legato-task-1")
			if err := h.spawn(); err != nil {
				t.Fatal(err)
			}
			if lines := h.tmux.sentLinesFor("legato-task-1"); strings.Contains(lines[len(lines)-1], "clone setup") {
				t.Errorf("the setup ran again in a joined clone: %v", lines)
			}
		})
	}
}

// Two Legato processes on one data folder (the operator's command and the
// server) never run one clone's hook at once: they share its folder.
func TestOneClonesHookRunsOnceAtATimeAcrossProcesses(t *testing.T) {
	h := newHookedService(t, nil)
	if err := h.spawn(); err != nil {
		t.Fatal(err)
	}
	id := h.clone(t).ID
	marks := filepath.Join(t.TempDir(), "marks")
	h.setHook(&config.CloneHook{Repo: "acme/widget", Run: `echo start >> ` + marks + `; sleep 0.4; echo end >> ` + marks})
	other := NewCloneHooks(CloneHooksOptions{Store: h.store, DataDir: h.hooks.opts.DataDir, Hooks: h.hooks.opts.Hooks})

	var wg sync.WaitGroup
	for _, hooks := range []*CloneHooks{h.hooks, other} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := hooks.Again(context.Background(), id); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	data, err := os.ReadFile(marks)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Fields(string(data)); strings.Join(got, " ") != "start end start end" {
		t.Errorf("the runs overlapped: %v", got)
	}
}

func TestAJoinedCloneWhoseHookWorkedDoesNotRunItAgain(t *testing.T) {
	h := newHookedService(t, &config.CloneHook{Repo: "acme/widget", Run: `date +%s%N >> "$LEGATO_HOOK_OUT/.env"`, OnFailure: config.CloneHookRefuse})
	if err := h.spawn(); err != nil {
		t.Fatal(err)
	}
	first := h.clone(t).Hook
	h.tmux.Kill("legato-task-1")
	if err := h.spawn(); err != nil {
		t.Fatal(err)
	}
	if again := h.clone(t).Hook; again != first {
		t.Errorf("the hook ran again: %s, then %s", first, again)
	}
}

func TestRunningAHookAgainRefreshesTheFilesAndTellsTheAgent(t *testing.T) {
	h := newHookedService(t, &config.CloneHook{Repo: "acme/widget", Run: `echo V=1 > "$LEGATO_HOOK_OUT/.env"`})
	var told []string
	h.hooks.SetNotify(func(_ context.Context, taskID, message string) error {
		told = append(told, taskID+": "+message)
		return nil
	})
	if err := h.spawn(); err != nil {
		t.Fatal(err)
	}
	c := h.clone(t)
	h.setHook(&config.CloneHook{Repo: "acme/widget", Run: `echo V=2 > "$LEGATO_HOOK_OUT/.env"; echo "$LEGATO_HOOK_EVENT" > "$LEGATO_HOOK_OUT/.env.event"`})

	view, err := h.hooks.Again(context.Background(), c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if view.Record == nil || view.Record.State != CloneHookOK || view.Record.Event != CloneHookAgain {
		t.Errorf("view = %+v", view)
	}
	if data, _ := os.ReadFile(filepath.Join(c.Path, ".env")); string(data) != "V=2\n" {
		t.Errorf(".env = %q", data)
	}
	if len(told) != 1 || !strings.HasPrefix(told[0], "task-1: [legato clone hook]") || !strings.Contains(told[0], ".env") || strings.Contains(told[0], "V=2") {
		t.Errorf("told %v", told)
	}

	h.setHook(nil)
	if _, err := h.hooks.Again(context.Background(), c.ID); !errors.Is(err, ErrNoCloneHook) {
		t.Errorf("again with no hook: %v", err)
	}
}

func TestACloneSetupThatCopiesFromTheMainCheckoutNowCopiesNothing(t *testing.T) {
	h := newHookedService(t, nil)
	h.cloner.files = map[string]string{".legato.toml": "[setup]\ncopy = [\".env.local\"]\n"}
	if err := h.spawn(); err != nil {
		t.Fatal(err)
	}
	c := h.clone(t)
	if _, err := os.Lstat(filepath.Join(c.Path, ".env.local")); err == nil {
		t.Error("a file was copied into the clone")
	}
	notes := h.notes(t)
	if len(notes) != 1 || !strings.HasPrefix(notes[0], "[legato clone setup]") || !strings.Contains(notes[0], "clone hook") {
		t.Errorf("notes = %v", notes)
	}
}
