package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/cpave3/legato/internal/engine/gitrepo"
	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// A trial's kept artifacts (LEG-929, spec LEG-905 § Pure evals, After the
// run). When an eval-started trial's run ends, before its world is torn
// down, what it left is kept: the diff against the commit its world
// started at, its changed files (EvalArtifactCap in all; a deleted file is
// listed without content), and the knowledge pages it wrote. Its Reeve
// questions stay in their owner, eval_reeve_questions, and are read from
// there. Changed files come from the checkout-changes reader
// (gitrepo.Runner.Changes and Patch), which runs no git configuration of
// the clone. A skill_check scorer reads the kept files, never the world,
// so a re-score gives what the first score gave. See docs/ai/evals.md §
// Cleanup.

// EvalArtifactCap is how much of a trial's changed files is kept, in all,
// and of its diff and its knowledge pages each: 2 MiB.
const EvalArtifactCap = 2 << 20

// The reasons a trial's changes were not kept (EvalTrialArtifactSet.Reason).
const (
	// EvalArtifactsNoCheckout: the trial has no world of its own to read
	// (a shadow, whose checkout is thrown away).
	EvalArtifactsNoCheckout = "no_checkout"
	// EvalArtifactsUnreadable: the checkout-changes reader failed.
	EvalArtifactsUnreadable = "changes_unreadable"
)

// EvalArtifactGit reads a checkout's changes without running its git
// configuration: gitrepo.Runner.
type EvalArtifactGit interface {
	Changes(ctx context.Context, dir, from string) (gitrepo.Changes, error)
	Patch(ctx context.Context, dir, from string, limit int) (string, bool, error)
}

// EvalArtifacts keeps and reads trials' artifacts.
type EvalArtifacts struct {
	db  *store.Store
	git EvalArtifactGit
	now func() time.Time
}

// NewEvalArtifacts makes the keeper of trials' artifacts.
func NewEvalArtifacts(db *store.Store, git EvalArtifactGit) *EvalArtifacts {
	return &EvalArtifacts{db: db, git: git, now: time.Now}
}

// EvalTrialArtifactView is what was kept of a trial.
type EvalTrialArtifactView struct {
	Set            store.EvalTrialArtifactSet    `json:"set"`
	Diff           *store.EvalTrialArtifactFile  `json:"diff,omitempty"`
	Files          []store.EvalTrialArtifactFile `json:"files"`
	KnowledgePages []store.EvalTrialArtifactFile `json:"knowledge_pages"`
	ReeveQuestions []store.EvalReeveQuestion     `json:"reeve_questions"`
}

// Kept says the trial's artifacts were kept.
func (v EvalTrialArtifactView) Kept() bool { return v.Set.KeptMs > 0 }

// Of is what was kept of a trial; its set is empty (Kept false) while
// nothing is.
func (a *EvalArtifacts) Of(ctx context.Context, trialID string) (EvalTrialArtifactView, error) {
	set, _, err := a.db.EvalTrialArtifacts(ctx, trialID)
	if err != nil {
		return EvalTrialArtifactView{}, err
	}
	view := EvalTrialArtifactView{Set: set, Files: []store.EvalTrialArtifactFile{}, KnowledgePages: []store.EvalTrialArtifactFile{}}
	files, err := a.db.EvalTrialArtifactFiles(ctx, trialID, "")
	if err != nil {
		return view, err
	}
	for i := range files {
		switch files[i].Kind {
		case store.EvalArtifactDiff:
			view.Diff = &files[i]
		case store.EvalArtifactFile:
			view.Files = append(view.Files, files[i])
		case store.EvalArtifactKnowledgePage:
			view.KnowledgePages = append(view.KnowledgePages, files[i])
		}
	}
	if view.ReeveQuestions, err = a.db.EvalReeveQuestions(ctx, trialID); err != nil {
		return view, err
	}
	if view.ReeveQuestions == nil {
		view.ReeveQuestions = []store.EvalReeveQuestion{}
	}
	return view, nil
}

// Keep keeps what a trial whose run ended left (an EvalTrialEnded hook):
// once, so a second end of the same trial keeps nothing again.
func (a *EvalArtifacts) Keep(ctx context.Context, trial store.EvalTrial) {
	set, _, err := a.db.EvalTrialArtifacts(ctx, trial.ID)
	if err != nil {
		log.Printf("evals: the artifacts of trial %s: %v", trial.ID, err)
		return
	}
	if set.KeptMs > 0 {
		return
	}
	set.TrialID, set.KeptMs = trial.ID, a.now().UnixMilli()
	var files []store.EvalTrialArtifactFile
	if trial.WorldDir == "" {
		set.Reason = EvalArtifactsNoCheckout
	} else {
		files = a.changedFiles(ctx, trial.WorldDir, &set)
	}
	files = append(files, a.knowledgePages(ctx, trial.ID)...)
	if err := a.db.KeepEvalTrialArtifacts(ctx, set, files); err != nil {
		log.Printf("evals: keeping the artifacts of trial %s: %v", trial.ID, err)
	}
}

// changedFiles reads the diff and the changed files of a trial's checkout
// since its base, set.Base (its base branch when unknown).
func (a *EvalArtifacts) changedFiles(ctx context.Context, dir string, set *store.EvalTrialArtifactSet) []store.EvalTrialArtifactFile {
	if a.git == nil {
		set.Reason = EvalArtifactsUnreadable + ": this Legato cannot read a checkout's changes"
		return nil
	}
	changes, err := a.git.Changes(ctx, dir, set.Base)
	if err != nil {
		set.Reason = EvalArtifactsUnreadable + ": " + err.Error()
		return nil
	}
	if set.Base == "" {
		set.Base = changes.Base
	}
	var out []store.EvalTrialArtifactFile
	diff := store.EvalTrialArtifactFile{Kind: store.EvalArtifactDiff, Kept: true}
	if patch, truncated, err := a.git.Patch(ctx, dir, changes.Base, EvalArtifactCap); err != nil {
		diff.Kept, diff.Status = false, "unreadable: "+err.Error()
	} else {
		diff.Content, diff.Truncated, diff.Size, diff.Digest = []byte(patch), truncated, int64(len(patch)), contentDigest([]byte(patch))
	}
	out = append(out, diff)
	// One row per path: what the working tree holds now wins over what was
	// committed.
	byPath := map[string]gitrepo.ChangedFile{}
	var paths []string
	for _, f := range append(append([]gitrepo.ChangedFile{}, changes.Committed...), changes.Uncommitted...) {
		if _, seen := byPath[f.Path]; !seen {
			paths = append(paths, f.Path)
		}
		byPath[f.Path] = f
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		set.Reason = EvalArtifactsUnreadable + ": " + err.Error()
		return out
	}
	defer root.Close()
	complete := !changes.Truncated
	var total int64
	for _, path := range paths {
		f := byPath[path]
		row := store.EvalTrialArtifactFile{Kind: store.EvalArtifactFile, Path: path, Status: string(f.Status), Kept: true}
		if f.Status == gitrepo.FileDeleted {
			out = append(out, row)
			continue
		}
		content, err := readRegular(root, path, EvalArtifactCap-total)
		switch {
		case errors.Is(err, errNotRegular):
			// A link or a folder has no content to keep or check.
			row.Kept = false
		case err != nil:
			row.Kept, complete = false, false
		default:
			total += int64(len(content))
			row.Content, row.Size, row.Digest = content, int64(len(content)), contentDigest(content)
		}
		out = append(out, row)
	}
	set.FilesComplete, set.FilesBytes = complete, total
	return out
}

// knowledgePages keeps each page Legato wrote under the trial's knowledge
// roots, as it is now: EvalArtifactCap in all.
func (a *EvalArtifacts) knowledgePages(ctx context.Context, trialID string) []store.EvalTrialArtifactFile {
	roots, err := a.db.KnowledgeRootsOfTrial(ctx, trialID)
	if err != nil {
		log.Printf("evals: the knowledge roots of trial %s: %v", trialID, err)
		return nil
	}
	var out []store.EvalTrialArtifactFile
	var total int64
	for _, r := range roots {
		paths, err := a.db.KnowledgeWrittenPaths(ctx, r.Root)
		if err != nil || len(paths) == 0 {
			continue
		}
		root, err := os.OpenRoot(r.Root)
		if err != nil {
			continue
		}
		for _, path := range paths {
			row := store.EvalTrialArtifactFile{Kind: store.EvalArtifactKnowledgePage, Path: path, Kept: true}
			content, err := readRegular(root, path, EvalArtifactCap-total)
			if err != nil {
				row.Kept, row.Status = false, "unreadable"
			} else {
				total += int64(len(content))
				row.Content, row.Size, row.Digest = content, int64(len(content)), contentDigest(content)
			}
			out = append(out, row)
		}
		root.Close()
	}
	return out
}

var (
	errNotRegular = errors.New("not a regular file")
	errOverCap    = errors.New("over the cap of what is kept")
)

// readRegular reads a regular file under root, never through a link, of at
// most room bytes.
func readRegular(root *os.Root, path string, room int64) ([]byte, error) {
	info, err := root.Lstat(filepath.FromSlash(path))
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errNotRegular
	}
	if info.Size() > room {
		return nil, errOverCap
	}
	f, err := root.Open(filepath.FromSlash(path))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	content, err := io.ReadAll(io.LimitReader(f, room+1))
	if err != nil {
		return nil, err
	}
	if int64(len(content)) > room {
		return nil, errOverCap
	}
	return content, nil
}

func contentDigest(data []byte) string {
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// EvalAfterTrial are the after-trial steps an eval-started trial's end
// runs before its cleanup, in order: its artifacts kept, then its
// skill_check scorers run on them (scoring nil scores none here; the
// sweep scores them later from the kept files). The spec's order puts the
// skill_check first; it reads what is kept, so keeping comes first, both
// before the world is torn down.
func EvalAfterTrial(artifacts *EvalArtifacts, scoring *EvalScoring) []EvalTrialEnded {
	hooks := []EvalTrialEnded{artifacts.Keep}
	if scoring != nil {
		hooks = append(hooks, func(ctx context.Context, trial store.EvalTrial) {
			scoring.ScoreTrialKind(ctx, trial, workflowengine.ScorerKindSkillCheck)
		})
	}
	return hooks
}
