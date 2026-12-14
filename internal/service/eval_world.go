package service

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/engine/gitrepo"
	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// A trial's world (LEG-926): what a pure eval's case starts from, made
// before its run and removed after. A fixture is a repository at a ref
// (cloned through the repository cache, fetched once when the ref is
// missing) or a folder of files committed once in scratch, plus seeds: the
// trial's task in the hidden Evals workspace with the legato.eval mark, its
// own knowledge root with the seeded pages, and the Reeve stand-in's
// answers. See docs/ai/evals.md § Fixtures.

// WorkflowStepCloneFailed is the code a trial fails with when its
// repository fixture cannot be cloned: its trial ends unscored: infra
// (EvalInfraCodes).
const WorkflowStepCloneFailed = "clone_failed"

// The folders of Legato's data folder that hold trials' worlds:
// <data_dir>/eval-scratch/<trial> is a files fixture's repository, the
// folder its agent works in, and <data_dir>/eval-knowledge/<trial> the
// trial's knowledge root, which only the knowledge calls bound to it read.
const (
	EvalScratchFolder   = "eval-scratch"
	EvalKnowledgeFolder = "eval-knowledge"
)

// evalWorkspaceColor is the Evals workspace's, beside Workflows' indigo.
const evalWorkspaceColor = "#a855f7"

// EvalFixtureRepos is the repository cache a repo fixture is cloned
// through: RepositoryService.
type EvalFixtureRepos interface {
	JobClone(ctx context.Context, req JobCloneRequest) (store.JobClone, error)
	Refresh(ctx context.Context, repo string) (string, error)
	// FetchRef fetches one full ref (refs/…) into the cache, which
	// Refresh leaves out unless it is a branch or a tag.
	FetchRef(ctx context.Context, repo, ref string) error
	CachePath(repo string) string
	RemoveJobClone(ctx context.Context, id int64) error
}

// EvalFixtureGit commits a files fixture, and gives a repo fixture's
// clone the refs its pulls and pushes name: gitrepo.Runner.
type EvalFixtureGit interface {
	InitCommit(ctx context.Context, dir, message string) (string, error)
	FetchRefs(ctx context.Context, clone, cache string, refs []string) (map[string]string, error)
}

// EvalWorldOptions are what the worlds are made with.
type EvalWorldOptions struct {
	Store   *store.Store
	DataDir string
	// Knowledge makes and removes each trial's knowledge root.
	Knowledge *KnowledgeService
	// Repos clones repo fixtures; nil refuses them clone_failed.
	Repos EvalFixtureRepos
	// Git commits files fixtures.
	Git EvalFixtureGit
}

// EvalWorlds makes and tears down trials' worlds.
type EvalWorlds struct {
	opts EvalWorldOptions
}

// NewEvalWorlds makes the worlds' maker.
func NewEvalWorlds(opts EvalWorldOptions) *EvalWorlds {
	return &EvalWorlds{opts: opts}
}

// EvalWorldRequest is a trial's world to make: the trial, its eval, the
// folder of the eval's file (a files fixture and a page's file are read
// from it) and the case.
type EvalWorldRequest struct {
	Trial, Eval, EvalDir string
	Case                 workflowengine.EvalCase
}

// EvalWorld is a trial's world as made. Dir is the folder its agent works
// in (the clone or the scratch repository) and Base the commit it starts
// at; Refs the commit of each ref a review fixture's pulls and pushes
// name, which the clone has (Fixture.Refs); TaskID the trial's task;
// KnowledgeRoot the trial's own knowledge root (KnowledgeContext binds
// calls to it); Reeve the stand-in's answers.
type EvalWorld struct {
	Trial, Eval, Case string
	TaskID            string
	Dir, Base         string
	Repo, Ref         string
	Refs              map[string]string
	CloneID           int64
	KnowledgeRoot     string
	Reeve             []workflowengine.ReeveAnswer
}

// KnowledgeContext binds the knowledge calls made with ctx to the trial's
// root.
func (w EvalWorld) KnowledgeContext(ctx context.Context) context.Context {
	return WithKnowledgeRoot(ctx, w.KnowledgeRoot)
}

// Make makes a trial's world: its task, its knowledge root with the seeded
// pages, then its repository. A world that cannot be made is torn down
// and the error returned; a repository that cannot be cloned is a
// *WorkflowStepError coded clone_failed.
func (w *EvalWorlds) Make(ctx context.Context, req EvalWorldRequest) (EvalWorld, error) {
	if !scratchName.MatchString(req.Trial) || req.Eval == "" {
		return EvalWorld{}, fmt.Errorf("a trial's world needs the trial and its eval")
	}
	world, err := w.make(ctx, req)
	if err != nil {
		if downErr := w.TearDown(ctx, req.Trial); downErr != nil {
			err = fmt.Errorf("%w (and tearing the world down: %v)", err, downErr)
		}
		return EvalWorld{}, err
	}
	return world, nil
}

func (w *EvalWorlds) make(ctx context.Context, req EvalWorldRequest) (EvalWorld, error) {
	fixture := req.Case.Fixture
	world := EvalWorld{Trial: req.Trial, Eval: req.Eval, Case: req.Case.Name, Repo: fixture.Repo, Ref: fixture.Ref,
		Reeve: append([]workflowengine.ReeveAnswer(nil), fixture.Reeve...)}
	var err error
	if world.TaskID, err = w.makeTask(ctx, req); err != nil {
		return world, err
	}
	// The Reeve stand-in answers from the broker process, so the script
	// is kept in the store (LEG-928).
	if err = SetEvalReeveScript(ctx, w.opts.Store, req.Trial, world.Reeve); err != nil {
		return world, fmt.Errorf("keep the Reeve script: %w", err)
	}
	if world.KnowledgeRoot, err = w.makeKnowledge(ctx, req); err != nil {
		return world, err
	}
	switch {
	case fixture.Repo != "":
		err = w.cloneRepo(ctx, req, &world)
	case fixture.Files != "":
		err = w.commitFiles(ctx, req, &world)
	default:
		err = fmt.Errorf("case %q: a fixture is a repository or files", req.Case.Name)
	}
	return world, err
}

// makeTask makes the trial's task in the Evals workspace, marked with the
// eval and the trial, with its seeded notes. A case that seeds none gets
// one named after the eval and the case, so every trial has its task.
func (w *EvalWorlds) makeTask(ctx context.Context, req EvalWorldRequest) (string, error) {
	seed := req.Case.Fixture.Task
	if seed == nil {
		seed = &workflowengine.FixtureTask{Title: req.Eval + " · " + req.Case.Name}
	}
	color := evalWorkspaceColor
	workspace, err := w.opts.Store.EnsureWorkspace(ctx, store.Workspace{Name: store.EvalWorkspaceName, Color: &color, SortOrder: 1001})
	if err != nil {
		return "", fmt.Errorf("ensure the Evals workspace: %w", err)
	}
	id := store.GenerateTaskID()
	now := time.Now().UTC().Format(time.RFC3339)
	if err := w.opts.Store.CreateTask(ctx, store.Task{ID: id, Title: seed.Title, Description: seed.Description, DescriptionMD: seed.Description,
		Status: "Backlog", WorkspaceID: &workspace, CreatedAt: now, UpdatedAt: now}); err != nil {
		return "", fmt.Errorf("make the trial's task: %w", err)
	}
	if err := MarkEval(ctx, w.opts.Store, id, EvalMark{Eval: req.Eval, Trial: req.Trial}); err != nil {
		return "", err
	}
	for _, note := range seed.Notes {
		if _, err := AddTaskNote(ctx, w.opts.Store, id, note, "eval"); err != nil {
			return "", fmt.Errorf("seed a note: %w", err)
		}
	}
	return id, nil
}

// makeKnowledge makes the trial's knowledge root, writes the seeded pages
// into it and scans it, so they are found from the first call.
func (w *EvalWorlds) makeKnowledge(ctx context.Context, req EvalWorldRequest) (string, error) {
	if w.opts.Knowledge == nil || w.opts.DataDir == "" {
		return "", fmt.Errorf("a trial's world needs the knowledge service and Legato's data folder")
	}
	dir := filepath.Join(w.opts.DataDir, EvalKnowledgeFolder, req.Trial)
	if _, err := w.opts.Knowledge.AddTrialRoot(ctx, req.Trial, dir); err != nil {
		return "", err
	}
	if len(req.Case.Fixture.Knowledge) == 0 {
		return dir, nil
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	for _, page := range req.Case.Fixture.Knowledge {
		if err := seedPage(root, req.EvalDir, page); err != nil {
			return "", err
		}
	}
	if _, err := w.opts.Knowledge.Scan(WithKnowledgeRoot(ctx, dir)); err != nil {
		return "", fmt.Errorf("index the seeded pages: %w", err)
	}
	return dir, nil
}

// seedPage writes one seeded page under the root, .md added when its path
// lacks it, from its text or its file beside the eval.
func seedPage(root *os.Root, evalDir string, page workflowengine.FixturePage) error {
	rel := path.Clean(filepath.ToSlash(page.Path))
	if !strings.HasSuffix(strings.ToLower(rel), ".md") {
		rel += ".md"
	}
	if !safeFixturePath(rel) {
		return fmt.Errorf("seeded page %q: not a path inside the knowledge root", page.Path)
	}
	text := []byte(page.Text)
	if page.File != "" {
		src, err := readEvalFile(evalDir, page.File)
		if err != nil {
			return fmt.Errorf("seeded page %q: %w", page.Path, err)
		}
		text = src
	}
	if dir := path.Dir(rel); dir != "." {
		if err := root.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	return root.WriteFile(rel, text, 0o600)
}

// readEvalFile reads a file beside the eval, never outside its folder.
func readEvalFile(evalDir, rel string) ([]byte, error) {
	if !safeFixturePath(filepath.ToSlash(rel)) {
		return nil, fmt.Errorf("%q is not a path inside the eval's folder", rel)
	}
	root, err := os.OpenRoot(evalDir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return root.ReadFile(filepath.FromSlash(rel))
}

// safeFixturePath is a relative path that stays inside its folder.
func safeFixturePath(rel string) bool {
	clean := path.Clean(rel)
	return rel != "" && clean != "." && !path.IsAbs(clean) && clean != ".." && !strings.HasPrefix(clean, "../")
}

// cloneRepo clones a repo fixture at its ref through the repository cache,
// on a branch of the trial's own. A clone that fails (most often a ref the
// cache has not fetched) fetches the cache once and tries again; a second
// failure is clone_failed.
func (w *EvalWorlds) cloneRepo(ctx context.Context, req EvalWorldRequest, world *EvalWorld) error {
	if w.opts.Repos == nil {
		return &WorkflowStepError{Code: WorkflowStepCloneFailed, Err: errors.New("this Legato has no repository cache")}
	}
	clone := JobCloneRequest{ExecutionID: req.Trial, TaskID: world.TaskID, Repo: world.Repo, Ref: world.Ref,
		FreshBranch: "legato-eval/" + req.Trial, Own: true}
	made, err := w.opts.Repos.JobClone(ctx, clone)
	if err != nil {
		if _, fetchErr := w.opts.Repos.Refresh(ctx, world.Repo); fetchErr != nil {
			return &WorkflowStepError{Code: WorkflowStepCloneFailed, Err: fmt.Errorf("%w (and fetching %s: %v)", err, world.Repo, fetchErr)}
		}
		if made, err = w.opts.Repos.JobClone(ctx, clone); err != nil {
			return &WorkflowStepError{Code: WorkflowStepCloneFailed, Err: err}
		}
	}
	world.Dir, world.CloneID = made.Path, made.ID
	if err := w.fetchRefs(ctx, req, world); err != nil {
		return err
	}
	// codeeval-ignore lost-errors/error-to-success: a clone whose head cannot be read has no base to diff against; the trial still runs.
	if _, commit, err := gitrepo.Head(made.Path); err == nil {
		world.Base = commit
	}
	return nil
}

// fetchRefs gives the clone every ref a review fixture's pulls and pushes
// name, from the repository cache. A ref the cache lacks fetches the
// cache once (its branches and tags, and each full ref named, such as
// refs/pull/7/head) and tries again; a second failure is clone_failed.
func (w *EvalWorlds) fetchRefs(ctx context.Context, req EvalWorldRequest, world *EvalWorld) error {
	refs := req.Case.Fixture.Refs()
	if len(refs) == 0 {
		return nil
	}
	if w.opts.Git == nil {
		return &WorkflowStepError{Code: WorkflowStepCloneFailed, Err: errors.New("a review fixture's refs need git, which this Legato was not given")}
	}
	cache := w.opts.Repos.CachePath(world.Repo)
	commits, err := w.opts.Git.FetchRefs(ctx, world.Dir, cache, refs)
	var missing *gitrepo.MissingRefError
	if errors.As(err, &missing) {
		if fetchErr := w.fetchCache(ctx, world.Repo, refs); fetchErr != nil {
			return &WorkflowStepError{Code: WorkflowStepCloneFailed, Err: fmt.Errorf("%w (and fetching %s: %v)", err, world.Repo, fetchErr)}
		}
		commits, err = w.opts.Git.FetchRefs(ctx, world.Dir, cache, refs)
	}
	if err != nil {
		return &WorkflowStepError{Code: WorkflowStepCloneFailed, Err: err}
	}
	world.Refs = commits
	return nil
}

// fetchCache fetches the repository's cache for refs it lacked: its
// branches and tags, then each full ref outside them by name, since a
// cache fetch leaves out refs/pull/* and the like.
func (w *EvalWorlds) fetchCache(ctx context.Context, repo string, refs []string) error {
	if _, err := w.opts.Repos.Refresh(ctx, repo); err != nil {
		return err
	}
	for _, ref := range refs {
		if !fetchedByName(ref) {
			continue
		}
		if err := w.opts.Repos.FetchRef(ctx, repo, ref); err != nil {
			return fmt.Errorf("%s: %w", ref, err)
		}
	}
	return nil
}

// fetchedByName is a full ref that a cache fetch, of branches and tags
// only, does not bring.
func fetchedByName(ref string) bool {
	return strings.HasPrefix(ref, "refs/") && !strings.HasPrefix(ref, "refs/heads/") && !strings.HasPrefix(ref, "refs/tags/")
}

// commitFiles copies a files fixture into the trial's scratch folder and
// commits it once.
func (w *EvalWorlds) commitFiles(ctx context.Context, req EvalWorldRequest, world *EvalWorld) error {
	rel := filepath.ToSlash(req.Case.Fixture.Files)
	if !safeFixturePath(rel) {
		return fmt.Errorf("fixture files %q: not a folder inside the eval's folder", rel)
	}
	if w.opts.Git == nil {
		return fmt.Errorf("a files fixture needs git, which this Legato was not given")
	}
	dir := filepath.Join(w.opts.DataDir, EvalScratchFolder, req.Trial)
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		return err
	}
	src, err := os.OpenRoot(req.EvalDir)
	if err != nil {
		return err
	}
	defer src.Close()
	files, err := src.OpenRoot(filepath.FromSlash(rel))
	if err != nil {
		return fmt.Errorf("fixture files %q: %w", rel, err)
	}
	defer files.Close()
	if err := os.CopyFS(dir, files.FS()); err != nil {
		return fmt.Errorf("copy fixture files %q: %w", rel, err)
	}
	world.Dir = dir
	if world.Base, err = w.opts.Git.InitCommit(ctx, dir, "Eval fixture: "+req.Eval+" · "+req.Case.Name); err != nil {
		return fmt.Errorf("commit fixture files: %w", err)
	}
	return nil
}

// TearDown removes what a trial's world left, found from the trial alone,
// so it works after a restart and finds nothing to do a second time: its
// tasks are archived and their plans withdrawn, its clones removed, its scratch folder and its
// knowledge root (rows and folder) removed. Write records are kept, and
// so is what was kept of the trial before (its artifacts). Each part is
// tried; the errors are joined.
func (w *EvalWorlds) TearDown(ctx context.Context, trial string) error {
	if !scratchName.MatchString(trial) {
		return fmt.Errorf("%q is not a trial", trial)
	}
	var errs []error
	tasks, err := w.opts.Store.EvalTrialTasks(ctx, trial)
	errs = append(errs, err)
	for _, id := range tasks {
		errs = append(errs, w.opts.Store.ArchiveTask(ctx, id))
		// Its plans are withdrawn, their rows kept for the trace (LEG-929).
		_, err := w.opts.Store.WithdrawTaskPlans(ctx, id)
		errs = append(errs, err)
	}
	clones, err := w.opts.Store.LiveJobClonesOfExecution(ctx, trial)
	errs = append(errs, err)
	for _, clone := range clones {
		if w.opts.Repos == nil {
			errs = append(errs, fmt.Errorf("job clone %d: no repository cache to remove it", clone.ID))
			continue
		}
		errs = append(errs, w.opts.Repos.RemoveJobClone(ctx, clone.ID))
	}
	if w.opts.DataDir != "" {
		errs = append(errs, os.RemoveAll(filepath.Join(w.opts.DataDir, EvalScratchFolder, trial)))
		errs = append(errs, removeTrialReviewClones(filepath.Join(w.opts.DataDir, EvalScratchFolder), trial))
	}
	roots, err := w.opts.Store.KnowledgeRootsOfTrial(ctx, trial)
	errs = append(errs, err)
	for _, root := range roots {
		if w.opts.Knowledge == nil {
			errs = append(errs, w.opts.Store.RemoveKnowledgeRoot(ctx, root.Root))
			continue
		}
		errs = append(errs, w.opts.Knowledge.RemoveTrialRoot(ctx, root.Root))
	}
	if w.opts.DataDir != "" {
		errs = append(errs, os.RemoveAll(filepath.Join(w.opts.DataDir, EvalKnowledgeFolder, trial)))
	}
	// The script goes; the questions asked are kept.
	errs = append(errs, w.opts.Store.RemoveEvalReeveScript(ctx, trial))
	return errors.Join(errs...)
}

// removeTrialReviewClones removes the clones a trial's reviewers worked in
// (trialReviewDir), which sit beside its scratch folder.
func removeTrialReviewClones(scratch, trial string) error {
	entries, err := os.ReadDir(scratch)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var errs []error
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), trial+trialReviewInfix) {
			errs = append(errs, os.RemoveAll(filepath.Join(scratch, e.Name())))
		}
	}
	return errors.Join(errs...)
}
