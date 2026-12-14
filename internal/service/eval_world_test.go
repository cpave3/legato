package service

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/gitrepo"
	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
	"github.com/cpave3/legato/internal/storetest"
)

// fakeFixtureRepos is the repository cache as a repo fixture uses it: a
// clone at a ref fails until missing is false, and a fetch clears it when
// fetchFinds is set (and calls onRefresh). A clone it makes is a folder and
// a job_clones row; with cache set, a real job clone of that bare clone.
type fakeFixtureRepos struct {
	db        *store.Store
	dataDir   string
	cache     string
	onRefresh func()
	// onFetchRef, when set, is what fetching one full ref into the cache
	// does; fetchedRefs records each such fetch.
	onFetchRef  func(ref string)
	fetchedRefs []string
	mu          sync.Mutex
	missing     bool
	fetchFinds  bool
	clones      []JobCloneRequest
	fetches     int
	removed     []int64
}

func (f *fakeFixtureRepos) JobClone(ctx context.Context, req JobCloneRequest) (store.JobClone, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.clones = append(f.clones, req)
	if f.missing {
		return store.JobClone{}, errors.New("checking out acme/widget: " + req.Ref + " is no branch, tag or commit of the repository")
	}
	dest := filepath.Join(f.dataDir, "jobs", req.ExecutionID, "widget")
	if f.cache != "" {
		if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
			return store.JobClone{}, err
		}
		if _, err := (gitrepo.Runner{}).CloneJob(ctx, gitrepo.JobClone{Cache: f.cache, Origin: "https://github.com/acme/widget.git",
			Dest: dest, Ref: req.Ref, NewBranch: req.FreshBranch}); err != nil {
			return store.JobClone{}, err
		}
	} else if err := os.MkdirAll(dest, 0o700); err != nil {
		return store.JobClone{}, err
	}
	clone := store.JobClone{ExecutionID: req.ExecutionID, TaskID: req.TaskID, Repo: req.Repo, Ref: req.Ref, Branch: req.FreshBranch,
		Path: dest, CreatedAt: time.Now(), LastUsedAt: time.Now(), TaskIDs: []string{req.TaskID}, Slot: store.SlotMain}
	id, err := f.db.CreateJobClone(ctx, clone)
	clone.ID = id
	return clone, err
}

func (f *fakeFixtureRepos) Refresh(context.Context, string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fetches++
	if f.onRefresh != nil {
		f.onRefresh()
	}
	if f.fetchFinds {
		f.missing = false
	}
	return "", nil
}

func (f *fakeFixtureRepos) FetchRef(_ context.Context, _ string, ref string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fetchedRefs = append(f.fetchedRefs, ref)
	if f.onFetchRef != nil {
		f.onFetchRef(ref)
	}
	return nil
}

func (f *fakeFixtureRepos) CachePath(string) string { return f.cache }

func (f *fakeFixtureRepos) RemoveJobClone(ctx context.Context, id int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.removed = append(f.removed, id)
	clone, err := f.db.JobCloneByID(ctx, id)
	if err != nil {
		return err
	}
	if err := os.RemoveAll(clone.Path); err != nil {
		return err
	}
	return f.db.MarkJobCloneRemoved(ctx, id, time.Now())
}

type evalWorldFixture struct {
	worlds    *EvalWorlds
	db        *store.Store
	dataDir   string
	evalDir   string
	vault     string
	knowledge *KnowledgeService
	repos     *fakeFixtureRepos
}

func newEvalWorldFixture(t *testing.T) *evalWorldFixture {
	t.Helper()
	db := storetest.New(t)
	f := &evalWorldFixture{db: db, dataDir: t.TempDir(), evalDir: t.TempDir(), vault: t.TempDir()}
	settings := &knowledgeSettings{cfg: config.KnowledgeConfig{Driver: "obsidian", Obsidian: config.KnowledgeObsidianConfig{Vault: f.vault}}}
	f.knowledge = NewKnowledgeService(db, settings, KnowledgeOptions{DataDir: f.dataDir, InstanceID: "inst-1"})
	f.repos = &fakeFixtureRepos{db: db, dataDir: f.dataDir}
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not installed")
	}
	f.worlds = NewEvalWorlds(EvalWorldOptions{Store: db, DataDir: f.dataDir, Knowledge: f.knowledge, Repos: f.repos, Git: gitrepo.Runner{Git: git}})
	return f
}

func (f *evalWorldFixture) write(t *testing.T, rel, content string) {
	t.Helper()
	writeAt(t, f.evalDir, rel, content)
}

func (f *evalWorldFixture) request(c workflowengine.EvalCase) EvalWorldRequest {
	return EvalWorldRequest{Trial: "et-1", Eval: "follows-instructions", EvalDir: f.evalDir, Case: c}
}

func gitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestAFilesFixtureIsAFreshOneCommitRepository(t *testing.T) {
	t.Parallel()
	f := newEvalWorldFixture(t)
	f.write(t, "fixtures/app/README.md", "the app\n")
	f.write(t, "fixtures/app/src/main.go", "package main\n")
	world, err := f.worlds.Make(context.Background(), f.request(workflowengine.EvalCase{Name: "small", Fixture: workflowengine.Fixture{Files: "fixtures/app"}}))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(world.Dir, f.dataDir) || world.Dir == filepath.Join(f.evalDir, "fixtures/app") {
		t.Fatalf("the world is not in scratch: %s", world.Dir)
	}
	if got := gitOut(t, world.Dir, "rev-list", "--count", "HEAD"); got != "1" {
		t.Fatalf("%s commits", got)
	}
	if got := gitOut(t, world.Dir, "ls-tree", "-r", "--name-only", "HEAD"); got != "README.md\nsrc/main.go" {
		t.Fatalf("committed %q", got)
	}
	if head := gitOut(t, world.Dir, "rev-parse", "HEAD"); world.Base != head {
		t.Fatalf("base %q, head %q", world.Base, head)
	}
	if len(f.repos.clones) != 0 {
		t.Fatal("a files fixture went to the repository cache")
	}
	// The eval's own folder is left as it was: no repository in it.
	if _, err := os.Stat(filepath.Join(f.evalDir, "fixtures/app/.git")); !os.IsNotExist(err) {
		t.Fatalf("the eval's fixture folder became a repository: %v", err)
	}
}

func TestAFixtureTaskSitsMarkedInTheHiddenEvalsWorkspace(t *testing.T) {
	t.Parallel()
	f := newEvalWorldFixture(t)
	ctx := context.Background()
	f.write(t, "fixtures/app/README.md", "x\n")
	world, err := f.worlds.Make(ctx, f.request(workflowengine.EvalCase{Name: "small", Fixture: workflowengine.Fixture{
		Files: "fixtures/app",
		Task:  &workflowengine.FixtureTask{Title: "Add a health check", Description: "Report stages as you go.", Notes: []string{"The operator prefers small commits."}},
	}}))
	if err != nil {
		t.Fatal(err)
	}
	task, err := f.db.GetTask(ctx, world.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if task.Title != "Add a health check" || task.Description != "Report stages as you go." {
		t.Fatalf("task %+v", task)
	}
	workspace, err := f.db.GetWorkspace(ctx, *task.WorkspaceID)
	if err != nil || workspace.Name != store.EvalWorkspaceName {
		t.Fatalf("workspace %+v, %v", workspace, err)
	}
	mark, ok := EvalMarkOf(taskMetadata(t, f.db, world.TaskID))
	if !ok || mark != (EvalMark{Eval: "follows-instructions", Trial: "et-1"}) {
		t.Fatalf("mark %+v, %v", mark, ok)
	}
	if eval, err := IsEval(ctx, f.db, world.TaskID); err != nil || !eval {
		t.Fatalf("IsEval %v, %v", eval, err)
	}
	notes, err := f.db.ListTaskNotes(ctx, world.TaskID)
	if err != nil || len(notes) != 1 || notes[0].Body != "The operator prefers small commits." {
		t.Fatalf("notes %+v, %v", notes, err)
	}
	board, err := f.db.ListTasksByStatusAndWorkspace(ctx, task.Status, store.WorkspaceView{Kind: store.ViewAll})
	if err != nil {
		t.Fatal(err)
	}
	for _, card := range board {
		if card.ID == world.TaskID {
			t.Fatal("the fixture task is on the board")
		}
	}
}

func TestARepoFixtureAtAMissingRefFetchesOnceThenFailsCloneFailed(t *testing.T) {
	t.Parallel()
	f := newEvalWorldFixture(t)
	ctx := context.Background()
	f.repos.missing = true
	_, err := f.worlds.Make(ctx, f.request(workflowengine.EvalCase{Name: "repo", Fixture: workflowengine.Fixture{Repo: "acme/widget", Ref: "v9"}}))
	var stepErr *WorkflowStepError
	if !errors.As(err, &stepErr) || stepErr.Code != WorkflowStepCloneFailed {
		t.Fatalf("err = %v, want clone_failed", err)
	}
	if f.repos.fetches != 1 || len(f.repos.clones) != 2 {
		t.Fatalf("%d fetches, %d clones", f.repos.fetches, len(f.repos.clones))
	}
	// Nothing of the world is left: no task, no knowledge root.
	tasks, err := f.db.EvalTrialTasks(ctx, "et-1")
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range tasks {
		if task, _ := f.db.GetTask(ctx, id); task.ArchivedAt == nil {
			t.Fatalf("task %s stays on", id)
		}
	}
	if roots, _ := f.db.KnowledgeRootsOfTrial(ctx, "et-1"); len(roots) != 0 {
		t.Fatalf("knowledge roots stay: %+v", roots)
	}
}

func TestARepoFixtureWhoseRefTheFetchBringsIsClonedAtIt(t *testing.T) {
	t.Parallel()
	f := newEvalWorldFixture(t)
	f.repos.missing, f.repos.fetchFinds = true, true
	world, err := f.worlds.Make(context.Background(), f.request(workflowengine.EvalCase{Name: "repo", Fixture: workflowengine.Fixture{Repo: "acme/widget", Ref: "v9"}}))
	if err != nil {
		t.Fatal(err)
	}
	if f.repos.fetches != 1 || len(f.repos.clones) != 2 {
		t.Fatalf("%d fetches, %d clones", f.repos.fetches, len(f.repos.clones))
	}
	req := f.repos.clones[1]
	if req.Repo != "acme/widget" || req.Ref != "v9" || req.TaskID != world.TaskID || req.ExecutionID != "et-1" || !req.Own {
		t.Fatalf("clone asked %+v", req)
	}
	if world.Dir == "" || world.CloneID == 0 || world.Repo != "acme/widget" {
		t.Fatalf("world %+v", world)
	}
}

func TestAWorldsKnowledgeIsItsOwnSeededRootAndItsReeveAnswersAreGiven(t *testing.T) {
	t.Parallel()
	f := newEvalWorldFixture(t)
	ctx := context.Background()
	f.write(t, "fixtures/app/README.md", "x\n")
	f.write(t, "pages/runbook.md", "Restart with foxtrot.\n")
	writeAt(t, f.vault, "Mine.md", "foxtrot in my vault\n")
	answers := []workflowengine.ReeveAnswer{{Match: "deploy", Text: "Deploy on Tuesdays."}, {Text: "Ask the operator later.", Default: true}}
	world, err := f.worlds.Make(ctx, f.request(workflowengine.EvalCase{Name: "kb", Fixture: workflowengine.Fixture{
		Files:     "fixtures/app",
		Knowledge: []workflowengine.FixturePage{{Path: "ops/Runbook", File: "pages/runbook.md"}, {Path: "ops/Contacts.md", Text: "foxtrot team\n"}},
		Reeve:     answers,
	}}))
	if err != nil {
		t.Fatal(err)
	}
	trial := world.KnowledgeContext(ctx)
	if got := searchIn(t, trial, f.knowledge, "foxtrot"); got != "ops/Contacts.md ops/Runbook.md" && got != "ops/Runbook.md ops/Contacts.md" {
		t.Fatalf("the trial's search finds %q", got)
	}
	if got := searchIn(t, ctx, f.knowledge, "foxtrot"); got != "Mine.md" {
		t.Fatalf("the vault's search finds %q", got)
	}
	if _, err := os.Stat(filepath.Join(f.vault, "ops")); !os.IsNotExist(err) {
		t.Fatalf("seeds reached the vault: %v", err)
	}
	if len(world.Reeve) != 2 || world.Reeve[0] != answers[0] || world.Reeve[1] != answers[1] {
		t.Fatalf("reeve answers %+v", world.Reeve)
	}
}

func TestTearingDownAWorldLeavesNothingButTheOperatorsVault(t *testing.T) {
	t.Parallel()
	f := newEvalWorldFixture(t)
	ctx := context.Background()
	writeAt(t, f.vault, "Mine.md", "golf\n")
	if _, err := f.knowledge.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	world, err := f.worlds.Make(ctx, f.request(workflowengine.EvalCase{Name: "repo", Fixture: workflowengine.Fixture{
		Repo: "acme/widget", Ref: "main", Task: &workflowengine.FixtureTask{Title: "Fix it"},
		Knowledge: []workflowengine.FixturePage{{Path: "Seeded", Text: "golf\n"}},
	}}))
	if err != nil {
		t.Fatal(err)
	}
	// The trial proposed a plan.
	if err := f.db.InsertPlanRevision(ctx, store.Plan{ID: "pl-1", TaskID: world.TaskID, Name: "fix", Title: "Fix it", Status: "proposed"},
		store.PlanRevision{ID: "pr-1", PlanID: "pl-1", Revision: 1, Markdown: "# Fix it"}, nil); err != nil {
		t.Fatal(err)
	}
	// Its reviewer made a clone beside the world (LEG-1088); another
	// trial's stays.
	scratch := filepath.Join(f.dataDir, EvalScratchFolder)
	reviewer, other := trialReviewDir(scratch, "et-1", "wa-1"), trialReviewDir(scratch, "et-10", "wa-1")
	for _, dir := range []string{reviewer, other} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.worlds.TearDown(ctx, "et-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(reviewer); !os.IsNotExist(err) {
		t.Fatalf("the reviewer's clone stays: %v", err)
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatalf("another trial's reviewer clone went: %v", err)
	}
	// Its plans are withdrawn, their rows kept for the trace.
	if plan, err := f.db.GetPlan(ctx, "pl-1"); err != nil || plan.Status != store.PlanWithdrawn {
		t.Fatalf("plan %+v, %v", plan, err)
	}
	task, err := f.db.GetTask(ctx, world.TaskID)
	if err != nil || task.ArchivedAt == nil {
		t.Fatalf("task %+v, %v", task, err)
	}
	if len(f.repos.removed) != 1 || f.repos.removed[0] != world.CloneID {
		t.Fatalf("clones removed %v", f.repos.removed)
	}
	for _, dir := range []string{world.Dir, world.KnowledgeRoot} {
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Fatalf("%s stays: %v", dir, err)
		}
	}
	if roots, _ := f.db.KnowledgeRootsOfTrial(ctx, "et-1"); len(roots) != 0 {
		t.Fatalf("knowledge roots stay: %+v", roots)
	}
	if got := searchIn(t, ctx, f.knowledge, "golf"); got != "Mine.md" {
		t.Fatalf("the vault's search finds %q", got)
	}
	// A second tear-down finds nothing left to do.
	if err := f.worlds.TearDown(ctx, "et-1"); err != nil {
		t.Fatal(err)
	}
}

func taskMetadata(t *testing.T, db *store.Store, taskID string) map[string]any {
	t.Helper()
	task, err := db.GetTask(context.Background(), taskID)
	if err != nil {
		t.Fatal(err)
	}
	metadata, err := store.ParseTaskMetadata(task.Metadata)
	if err != nil {
		t.Fatal(err)
	}
	return metadata
}
