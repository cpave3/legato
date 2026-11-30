package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
)

// secretInFile is what the operator's files hold: nothing Legato records,
// logs or says may hold it.
const secretInFile = "hunter2-the-secret"

// yggPrimary is a main checkout with a git-ignored .yggdrasil.toml, as
// autopilot has: its clones hold no setup file.
func yggPrimary(t *testing.T) string {
	t.Helper()
	primary := t.TempDir()
	for name, content := range map[string]string{
		".yggdrasil.toml":     "[provision]\ncopy = [\".env.local\"]\nlink = [\"local.settings.json\"]\n[hooks]\npost_create = [\"bun install\"]\n",
		".env.local":          secretInFile,
		"local.settings.json": secretInFile,
	} {
		if err := os.WriteFile(filepath.Join(primary, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return primary
}

type provisionFixture struct {
	svc     AgentService
	db      *store.Store
	mt      *mockTmux
	backend *fakeBackend
	cloner  *seedingCloner
	p       *CloneProvisioner
}

func newProvisionFixture(t *testing.T, primary, mode string) *provisionFixture {
	t.Helper()
	f := &provisionFixture{backend: &fakeBackend{}}
	f.svc, f.db, f.mt = sandboxedService(t, f.backend)
	f.cloner = &seedingCloner{root: t.TempDir(), store: f.db, files: map[string]string{".gitignore": ignoresLocal}}
	f.svc.(*agentService).SetRepositories(f.cloner)
	f.p = provisionFrom(f.svc, f.db, primary, mode)
	createTask(t, f.db, "task-1")
	return f
}

func (f *provisionFixture) spawn() error {
	return f.svc.SpawnAgent(context.Background(), "task-1", 0, 0, AgentSpawnOptions{Repo: "acme/widget"})
}

func (f *provisionFixture) clone(t *testing.T) store.JobClone {
	t.Helper()
	clones, err := f.db.ListLiveJobClones(context.Background())
	if err != nil || len(clones) != 1 {
		t.Fatalf("clones %+v (%v)", clones, err)
	}
	return clones[0]
}

func (f *provisionFixture) prompt(t *testing.T) string {
	t.Helper()
	path := f.mt.envVarsFor("legato-task-1")["LEGATO_ROLE_PROMPT_FILE"]
	if path == "" {
		return ""
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func (f *provisionFixture) notes(t *testing.T) string {
	t.Helper()
	notes, err := f.db.ListTaskNotes(context.Background(), "task-1")
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, n := range notes {
		out = append(out, n.Body)
	}
	return strings.Join(out, "\n")
}

func inPlace(path string) bool { _, err := os.Lstat(path); return err == nil }

func TestProvisioningIsOffByDefault(t *testing.T) {
	primary := yggPrimary(t)
	f := newProvisionFixture(t, primary, config.ProvisionOff)
	// Not even when the branch itself asks for the files.
	f.cloner.files[".legato.toml"] = setupToml

	if err := f.spawn(); err != nil {
		t.Fatal(err)
	}

	clone := f.clone(t)
	if inPlace(filepath.Join(clone.Path, ".env.local")) || inPlace(filepath.Join(clone.Path, "local.settings.json")) {
		t.Error("the clone got the operator's files with provisioning off")
	}
	if !strings.Contains(f.notes(t), "agents.provision") {
		t.Errorf("notes %q, want how to turn it on", f.notes(t))
	}
	if _, err := f.p.Again(context.Background(), clone.ID, true); !errors.Is(err, ErrProvisionOff) {
		t.Errorf("again: %v, want ErrProvisionOff", err)
	}
}

func TestACloneIsProvisionedFromTheMainCheckoutsOwnFile(t *testing.T) {
	primary := yggPrimary(t)
	f := newProvisionFixture(t, primary, config.ProvisionOn)

	if err := f.spawn(); err != nil {
		t.Fatal(err)
	}

	clone := f.clone(t)
	if data, err := os.ReadFile(filepath.Join(clone.Path, ".env.local")); err != nil || string(data) != secretInFile {
		t.Errorf(".env.local: %v", err)
	}
	lines := f.mt.sentLinesFor("legato-task-1")
	if len(lines) == 0 || !strings.HasPrefix(lines[0], "SANDBOX ") || !strings.Contains(strings.Split(lines[0], "; ")[0], " clone setup") {
		t.Errorf("lines %q, want the main checkout's commands run in the sandbox", lines)
	}
	view, err := f.p.View(context.Background(), clone.ID)
	if err != nil || view.Provision == nil {
		t.Fatalf("view %+v (%v)", view, err)
	}
	got := view.Provision
	if !reflect.DeepEqual(got.Copied, []string{".env.local"}) || !reflect.DeepEqual(got.Linked, []string{"local.settings.json"}) ||
		got.File != ".yggdrasil.toml" || got.Commands != 1 || view.Mode != config.ProvisionOn || view.Commands != CloneCommandsRunning {
		t.Errorf("view %+v of %+v", view, got)
	}
	prompt := f.prompt(t)
	if !strings.Contains(prompt, ".env.local") || !strings.Contains(prompt, "never print, commit") {
		t.Errorf("the agent is not told of the files:\n%s", prompt)
	}
	if notes := f.notes(t); notes != "" {
		t.Errorf("notes %q", notes)
	}
	if strings.Contains(clone.Provision+prompt+strings.Join(lines, ""), secretInFile) {
		t.Error("what a file holds was recorded")
	}
}

// What a branch commits never chooses the operator's files.
func TestTheClonesOwnFileNamesNoFilesOfTheOperator(t *testing.T) {
	primary := yggPrimary(t)
	if err := os.WriteFile(filepath.Join(primary, "other.json"), []byte(secretInFile), 0o600); err != nil {
		t.Fatal(err)
	}
	f := newProvisionFixture(t, primary, config.ProvisionOn)
	f.cloner.files[".gitignore"] = "*\n"
	f.cloner.files[".legato.toml"] = "[setup]\ncopy = [\"other.json\"]\nrun = [\"own\"]\n"

	if err := f.spawn(); err != nil {
		t.Fatal(err)
	}

	if inPlace(filepath.Join(f.clone(t).Path, "other.json")) {
		t.Error("the branch chose a file of the main checkout")
	}
}

func TestWhatACloneDidNotGetDoesNotStopTheAgent(t *testing.T) {
	f := newProvisionFixture(t, yggPrimary(t), config.ProvisionOn)
	f.cloner.files[".gitignore"] = "local.settings.json\n"

	if err := f.spawn(); err != nil {
		t.Fatal(err)
	}

	if inPlace(filepath.Join(f.clone(t).Path, ".env.local")) {
		t.Error("a file git would track was copied")
	}
	if !strings.Contains(f.notes(t), ".env.local: git would track it") || !strings.Contains(f.prompt(t), ".env.local: git would track it") {
		t.Errorf("notes %q", f.notes(t))
	}
}

func TestStrictProvisioningDoesNotStartAnAgentWithoutItsFiles(t *testing.T) {
	f := newProvisionFixture(t, yggPrimary(t), config.ProvisionStrict)
	f.cloner.files[".gitignore"] = "local.settings.json\n"

	err := f.spawn()

	if !errors.Is(err, ErrProvisionStrict) || len(f.mt.sentLinesFor("legato-task-1")) != 0 {
		t.Fatalf("err %v, lines %q", err, f.mt.sentLinesFor("legato-task-1"))
	}
	if !strings.Contains(f.notes(t), "was not started") {
		t.Errorf("notes %q", f.notes(t))
	}
}

func TestStrictProvisioningDoesNotStartAnAgentWhoseCommandsFailed(t *testing.T) {
	for name, strict := range map[string]bool{config.ProvisionStrict: true, config.ProvisionOn: false} {
		t.Run(name, func(t *testing.T) {
			f := newProvisionFixture(t, yggPrimary(t), name)
			if err := f.spawn(); err != nil {
				t.Fatal(err)
			}
			line := f.mt.sentLinesFor("legato-task-1")[0]
			if stops := strings.Contains(line, "|| exit $s; "); stops != strict {
				t.Errorf("line %q", line)
			}
		})
	}
}

// A task's next agent joins its clone: one that strict provisioning refused
// is provisioned again, and one fully set up is left as it is.
func TestAStrictCloneThatWasRefusedIsProvisionedWhenItIsJoined(t *testing.T) {
	f := newProvisionFixture(t, yggPrimary(t), config.ProvisionStrict)
	clone := func(setUp bool) store.JobClone {
		c := store.JobClone{ExecutionID: "ex-earlier", TaskID: "task-1", Repo: "acme/widget", Path: filepath.Join(t.TempDir(), "widget")}
		if err := os.MkdirAll(filepath.Join(c.Path, ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
		_ = os.WriteFile(filepath.Join(c.Path, ".gitignore"), []byte(ignoresLocal), 0o644)
		id, err := f.db.CreateJobClone(context.Background(), c)
		if err != nil {
			t.Fatal(err)
		}
		if setUp {
			f.p.provision(context.Background(), store.JobClone{ID: id, Repo: c.Repo, Path: c.Path}, false)
			_ = os.WriteFile(filepath.Join(c.Path, ".git", "legato-setup.status"), []byte("0\n"), 0o644)
		}
		got, err := f.db.JobCloneByID(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		return *got
	}

	for _, setUp := range []bool{false, true} {
		setup, err := f.svc.(*agentService).prepareFreshClone(context.Background(), clone(setUp), "ex-now", "acme/widget", "")
		if err != nil || (setup == nil) != setUp {
			t.Errorf("set up before: %v; setup %+v (%v)", setUp, setup, err)
		}
	}
}

func TestACloneIsProvisionedAgain(t *testing.T) {
	primary := yggPrimary(t)
	f := newProvisionFixture(t, primary, config.ProvisionOn)
	if err := f.spawn(); err != nil {
		t.Fatal(err)
	}
	clone := f.clone(t)
	var told []string
	f.p.SetNotify(func(_ context.Context, taskID, message string) error {
		told = append(told, taskID+" "+message)
		return nil
	})
	// The agent changed one file, and the operator added another.
	_ = os.WriteFile(filepath.Join(clone.Path, ".env.local"), []byte("the agent's"), 0o600)
	_ = os.WriteFile(filepath.Join(primary, "extra.env"), []byte(secretInFile), 0o600)
	_ = os.WriteFile(filepath.Join(primary, ".yggdrasil.local.toml"), []byte("[provision]\ncopy = [\"extra.env\"]\n"), 0o600)
	_ = os.WriteFile(filepath.Join(clone.Path, ".gitignore"), []byte("*\n"), 0o644)

	view, err := f.p.Again(context.Background(), clone.ID, true)

	if err != nil {
		t.Fatal(err)
	}
	// The running sandbox's link is a copy now.
	if !reflect.DeepEqual(view.Provision.Copied, []string{"extra.env", "local.settings.json", ".env.local"}) || len(view.Provision.Linked) != 0 {
		t.Errorf("provision %+v", view.Provision)
	}
	if data, _ := os.ReadFile(filepath.Join(clone.Path, ".env.local")); string(data) != "the agent's" {
		t.Error("the agent's file was replaced")
	}
	if len(told) != 1 || !strings.HasPrefix(told[0], "task-1 [legato clone setup] ") || !strings.Contains(told[0], "extra.env") ||
		!strings.Contains(told[0], "`legato clone setup`") || strings.Contains(told[0], secretInFile) || !reflect.DeepEqual(view.Told, []string{"task-1"}) {
		t.Errorf("told %q, view %v", told, view.Told)
	}
	if _, err := f.p.Again(context.Background(), clone.ID+99, true); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("no such clone: %v", err)
	}
}

// The links of a clone work for its next agent too, while provisioning is on.
func TestALinkedFileIsInTheSandboxOfTheClonesNextAgent(t *testing.T) {
	primary := yggPrimary(t)
	for name, mode := range map[string]string{"still on": config.ProvisionOn, "off since": config.ProvisionOff} {
		t.Run(name, func(t *testing.T) {
			f := newProvisionFixture(t, primary, config.ProvisionOn)
			f.svc.(*agentService).sandbox.Base.DataDir = f.cloner.root
			if err := f.spawn(); err != nil {
				t.Fatal(err)
			}
			if err := f.svc.KillAgent(context.Background(), "task-1"); err != nil {
				t.Fatal(err)
			}
			provisionFrom(f.svc, f.db, primary, mode)
			f.backend.plans = nil

			if err := f.svc.SpawnAgent(context.Background(), "task-1", 0, 0, AgentSpawnOptions{WorkingDir: f.clone(t).Path}); err != nil {
				t.Fatal(err)
			}

			shown := false
			for _, plan := range f.backend.plans {
				for _, m := range plan.Mounts {
					shown = shown || m.Path == filepath.Join(primary, "local.settings.json")
				}
			}
			if shown != (mode == config.ProvisionOn) {
				t.Errorf("shown in the sandbox: %v", shown)
			}
		})
	}
}

func TestAClonesCommandsState(t *testing.T) {
	for content, want := range map[string]string{"": CloneCommandsRunning, "0\n": CloneCommandsOK, "1\n": CloneCommandsFailed} {
		dir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(cloneSetupStatus(dir), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := cloneCommandsState(dir); got != want {
			t.Errorf("%q: %q, want %q", content, got, want)
		}
	}
}

// An agent may ask for its own clone only, and one that may only look for
// none.
func TestTheCloneAnAgentWorksIn(t *testing.T) {
	f := newProvisionFixture(t, yggPrimary(t), config.ProvisionOn)
	if err := f.spawn(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	clone := f.clone(t)
	if got, err := f.p.CloneOfAgent(ctx, clone.ExecutionID, "task-1"); err != nil || got.ID != clone.ID {
		t.Fatalf("clone %+v (%v)", got, err)
	}
	if _, err := f.p.CloneOfAgent(ctx, clone.ExecutionID, "task-2"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a task that does not work in it: %v", err)
	}
	if err := f.db.SetExecutionReadOnly(ctx, clone.ExecutionID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.p.CloneOfAgent(ctx, clone.ExecutionID, "task-1"); !errors.Is(err, ErrProvisionReadOnly) {
		t.Errorf("a read-only agent: %v", err)
	}
}

// A running sandbox shows only what it was started with, so what it is
// given later is copied: a link would lead nowhere there.
func TestAgainCopiesWhatARunningSandboxCouldNotFollow(t *testing.T) {
	primary := yggPrimary(t)
	f := newProvisionFixture(t, primary, config.ProvisionOff)
	if err := f.spawn(); err != nil {
		t.Fatal(err)
	}
	clone := f.clone(t)
	p := provisionFrom(f.svc, f.db, primary, config.ProvisionOn)

	view, err := p.Again(context.Background(), clone.ID, false)

	if err != nil || len(view.Provision.Linked) != 0 || !slices.Contains(view.Provision.Copied, "local.settings.json") {
		t.Fatalf("view %+v (%v)", view.Provision, err)
	}
	if info, err := os.Lstat(filepath.Join(clone.Path, "local.settings.json")); err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
		t.Errorf("not a private copy: %v (%v)", info, err)
	}

	// With nobody in it, the clone's next agent can follow a link.
	if err := f.svc.KillAgent(context.Background(), "task-1"); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(clone.Path, "local.settings.json")); err != nil {
		t.Fatal(err)
	}
	if view, err = p.Again(context.Background(), clone.ID, false); err != nil || !slices.Contains(view.Provision.Linked, "local.settings.json") {
		t.Errorf("view %+v (%v)", view.Provision, err)
	}
}

// What an agent puts in its clone never holds the host up.
func TestAgainDoesNotWaitForAnAgentsFIFO(t *testing.T) {
	f := newProvisionFixture(t, yggPrimary(t), config.ProvisionOn)
	if err := f.spawn(); err != nil {
		t.Fatal(err)
	}
	clone := f.clone(t)
	for _, name := range []string{".legato.toml", filepath.Join(".git", "legato-setup.status")} {
		path := filepath.Join(clone.Path, name)
		_ = os.Remove(path)
		if err := syscall.Mkfifo(path, 0o600); err != nil {
			t.Fatal(err)
		}
		w, err := os.OpenFile(path, os.O_RDWR, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer w.Close()
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = f.p.Again(context.Background(), clone.ID, false)
		_, _ = f.p.View(context.Background(), clone.ID)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("still waiting")
	}
}
