package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/cpave3/legato/internal/engine/events"
	gitpkg "github.com/cpave3/legato/internal/engine/git"
	"github.com/cpave3/legato/internal/engine/store"
)

// ErrNoRepository is returned when Legato has no repository directory recorded
// for a task. Linked worktrees, swarm directories, and ordinary agent working
// directories are all supported.
var ErrNoRepository = fmt.Errorf("task has no recorded Git repository; launch an agent in a repository or link a worktree")

// subtaskTrailerPrefix marks conductor checkpoint commits with the swarm
// sub-task they ratify, e.g. "Legato-Subtask: st-0123456789".
const subtaskTrailerPrefix = "Legato-Subtask:"

const (
	reviewSeqNoteBase = 1 << 20 // note steps sort after commits
	reviewSeqDirty    = 1 << 30 // the dirty step always sorts last
)

// ReviewService maintains review tours: commit-skeleton sync, agent
// annotations, the reviewed watermark, and the Q&A transcript.
type ReviewService struct {
	store        *store.Store
	tmux         TmuxManager // nil-safe: questions are stored but undeliverable
	bus          *events.Bus // nil-safe
	interactions *ArtifactInteractionService
	// images are the image files that narration and answers show; planImages
	// those of the plans a pass captured, which the plan service keeps.
	images     documentImages
	planImages documentImages
	// repoCache is where the repository cache keeps a repository, for a
	// brief's changes once its loop's clone is gone; nil reads the clone
	// only.
	repoCache func(repo string) string
}

func NewReviewService(s *store.Store, tmux TmuxManager, bus *events.Bus) *ReviewService {
	return &ReviewService{store: s, tmux: tmux, bus: bus, interactions: NewArtifactInteractionService(s, tmux),
		images: documentImages{route: ReviewImageRoute}, planImages: documentImages{route: PlanImageRoute}}
}

// SetImageDirs names the folder Legato keeps its copies of reviews' image
// files in, and the one the plan service keeps plans' in. Without the first,
// narration or an answer that names an image file is turned down.
func (r *ReviewService) SetImageDirs(reviewDir, planDir string) {
	r.images.root = reviewDir
	r.planImages.root = planDir
}

// RemoveOrphanImages removes the kept image files that nothing names any
// more: those of a tour that is gone, and those no step or answer of a tour
// names (an edited chapter, a restarted pass). A server runs it when it
// starts.
func (r *ReviewService) RemoveOrphanImages(ctx context.Context) error {
	if r.images.root == "" {
		return nil
	}
	named, err := r.store.ListReviewImageSets(ctx)
	if err != nil {
		return err
	}
	return r.images.sweep(named)
}

// OpenImage opens Legato's copy of an image a review shows, by the folder
// and file its address names. It answers store.ErrNotFound for anything that
// is not such a copy.
func (r *ReviewService) OpenImage(folder, file string) (*AgentUIImageFile, error) {
	return r.images.open(folder, file)
}

// reviewImage resolves an image that review Markdown names to a file: an
// absolute path, or one relative to dir. An empty dir is the working
// directory, which is where an agent's command runs.
func reviewImage(dir string) func(destination string) (string, error) {
	return func(destination string) (string, error) {
		file := filepath.FromSlash(destination)
		if !filepath.IsAbs(file) {
			file = filepath.Join(dir, file)
		}
		absolute, err := filepath.Abs(file)
		if err != nil {
			return "", fmt.Errorf("%s is not a path Legato can read", destination)
		}
		return absolute, nil
	}
}

// keepMarkdownImages copies the image files that a tour's Markdown names
// and returns them in the store's encoding, with the copies it made. what
// names the text in an error: "narration", "answer".
func (r *ReviewService) keepMarkdownImages(tourID, what, markdown, dir string) (encoded string, added []string, err error) {
	found, problems := findMarkdownImages(markdown, reviewImage(dir))
	if len(problems) != 0 {
		return "", nil, imageProblemsError(what, problems)
	}
	encoded, added, err = r.images.keep(tourID, found)
	if err != nil {
		return "", nil, fmt.Errorf("%s: %w", what, err)
	}
	return encoded, added, nil
}

// SetAgentService wires the agent service for Chimera-aware delivery of
// review question interactions to Chimera agents via the HTTP API.
func (r *ReviewService) SetAgentService(a AgentService) {
	r.interactions.SetAgentService(a)
}

func (r *ReviewService) Claim(ctx context.Context, tourID, claimantTaskID string) (*store.ArtifactClaim, *store.ArtifactClaim, error) {
	if _, err := r.store.GetReviewTour(ctx, tourID); err != nil {
		return nil, nil, err
	}
	return r.interactions.Claim(ctx, "review", tourID, claimantTaskID)
}

func (r *ReviewService) Inbox(ctx context.Context, claimantTaskID string, acknowledge bool) ([]store.ArtifactInteraction, error) {
	return r.interactions.Inbox(ctx, claimantTaskID, acknowledge)
}

// EnsureReviewTour returns the named tour for a task, creating it when absent.
func (r *ReviewService) EnsureReviewTour(ctx context.Context, taskID, name string) (*store.ReviewTour, error) {
	return r.store.EnsureReviewTour(ctx, taskID, name)
}

func (r *ReviewService) ResolveReviewTour(ctx context.Context, taskID, name string) (*store.ReviewTour, error) {
	if name == "" {
		return r.store.GetDefaultReviewTour(ctx, taskID)
	}
	tours, err := r.store.ListReviewToursByTask(ctx, taskID)
	if err != nil {
		return nil, err
	}
	for i := range tours {
		if tours[i].Name == name {
			return &tours[i], nil
		}
	}
	return nil, store.ErrNotFound
}

func (r *ReviewService) resolveTourID(ctx context.Context, taskID, name string) (string, error) {
	tour, err := r.store.EnsureReviewTour(ctx, taskID, name)
	if err != nil {
		return "", err
	}
	return tour.ID, nil
}

func (r *ReviewService) tourTask(ctx context.Context, tourID string) (*store.ReviewTour, *store.Task, error) {
	tour, err := r.store.GetReviewTour(ctx, tourID)
	if err != nil {
		return nil, nil, err
	}
	task, err := r.store.GetTask(ctx, tour.TaskID)
	if err != nil {
		return nil, nil, err
	}
	return tour, task, nil
}

// Sync imports worktree commits into tour steps and refreshes the synthetic
// dirty step. It is idempotent and runs before every read or mutation so the
// tour always reflects the worktree.
func (r *ReviewService) repositoryForTask(ctx context.Context, task *store.Task) (string, error) {
	if task.WorktreePath != nil && *task.WorktreePath != "" {
		return *task.WorktreePath, nil
	}
	if task.SwarmWorkingDir != nil && *task.SwarmWorkingDir != "" {
		return *task.SwarmWorkingDir, nil
	}
	if tour, err := r.store.GetDefaultReviewTour(ctx, task.ID); err == nil && tour.RepositoryPath != "" {
		return tour.RepositoryPath, nil
	}
	if dir, err := r.store.LatestTaskWorkingDir(ctx, task.ID); err == nil && dir != "" {
		return dir, nil
	}
	return "", ErrNoRepository
}

// BeginCapture records the current HEAD as the baseline for an ordinary
// repository session before the agent starts changing files. Linked worktrees
// continue to derive their base from the configured base branch during Sync.
func (r *ReviewService) BeginCapture(ctx context.Context, taskID, repo string) error {
	if repo == "" {
		return ErrNoRepository
	}
	base, err := gitpkg.Head(ctx, repo)
	if err != nil {
		return err
	}
	tourID, err := r.resolveTourID(ctx, taskID, "")
	if err != nil {
		return err
	}
	_, err = r.store.UpdateReviewTour(ctx, tourID, func(tour *store.ReviewTour) {
		if tour.BaseSHA == "" {
			tour.BaseSHA = base
		}
		tour.RepositoryPath = repo
	})
	return err
}

func (r *ReviewService) Sync(ctx context.Context, tourID string) error {
	tour, err := r.store.GetReviewTour(ctx, tourID)
	if err != nil {
		return err
	}
	hasHandoff, err := r.store.HasHandoffPackets(ctx, tourID)
	if err != nil {
		return err
	}
	if tour.Status == "reviewed" && !hasHandoff {
		return nil
	}
	taskID := tour.TaskID
	task, err := r.store.GetTask(ctx, taskID)
	if err != nil {
		return err
	}
	repo, err := r.repositoryForTask(ctx, task)
	if err != nil {
		return err
	}

	base := tour.BaseSHA
	if task.WorktreeBaseBranch != nil && *task.WorktreeBaseBranch != "" {
		base, err = gitpkg.MergeBase(ctx, repo, *task.WorktreeBaseBranch)
		if err != nil {
			return err
		}
	} else if base == "" {
		// This only occurs for legacy ordinary sessions created before spawn-time
		// baseline capture. Starting at HEAD still permits dirty-step review.
		base, err = gitpkg.Head(ctx, repo)
		if err != nil {
			return err
		}
	}
	if tour.Status == "reviewed" {
		return r.observeHandoff(ctx, tourID, base, repo)
	}
	commits, err := gitpkg.CommitsAhead(ctx, repo, base)
	if err != nil {
		return err
	}

	if tour.BaseSHA != base {
		if _, err := r.store.UpdateReviewTour(ctx, tourID, func(rt *store.ReviewTour) {
			rt.BaseSHA = base
		}); err != nil {
			return err
		}
	}

	changed := false
	for i, c := range commits {
		subtaskID, narration := extractSubtaskTrailer(c.Body)
		inserted, err := r.store.InsertReviewStep(ctx, store.ReviewStep{
			ID:        generateReviewStepID(),
			TaskID:    taskID,
			TourID:    tourID,
			Kind:      "commit",
			CommitSHA: c.SHA,
			Files:     "[]",
			Title:     c.Subject,
			Narration: narration,
			Seq:       i,
			SubtaskID: subtaskID,
		})
		if err != nil {
			return err
		}
		changed = changed || inserted
	}

	liveSHAs := make([]string, len(commits))
	for i, c := range commits {
		liveSHAs[i] = c.SHA
	}
	if err := r.store.MarkReviewStepsOrphaned(ctx, taskID, liveSHAs); err != nil {
		return err
	}

	dirtyChanged, err := r.syncDirtyStep(ctx, tourID, taskID, repo)
	if err != nil {
		return err
	}
	changed = changed || dirtyChanged

	// New work past the watermark re-enters the review queue.
	if changed {
		tour, err := r.store.GetReviewTour(ctx, tourID)
		if err != nil {
			return err
		}
		if tour.Status == "reviewed" {
			if _, err := r.store.UpdateReviewTour(ctx, tourID, func(rt *store.ReviewTour) {
				rt.Status = "ready"
			}); err != nil {
				return err
			}
		}
		r.publish(tourID, "", "synced")
	}
	if hasHandoff {
		return r.observeHandoff(ctx, tourID, base, repo)
	}
	return nil
}

// AnnotateArgs carries an agent annotation. SHA anchors to a commit step
// (default: the newest commit). Files with no SHA creates a file-anchored
// note step instead.
type ChapterInclude struct {
	FilePath string
	Hunk     int
}

type ChapterArgs struct {
	Title     string
	Narration string
	// NarrationDir is the folder a relative image path in the narration is
	// taken from. Empty is the working directory.
	NarrationDir string
	Risk         string
	OrderHint    *int
	Includes     []ChapterInclude
}

// CreateChapter groups arbitrary base-to-HEAD hunks into one authored review step.
func (r *ReviewService) CreateChapter(ctx context.Context, tourID string, a ChapterArgs) (string, error) {
	if strings.TrimSpace(a.Title) == "" {
		return "", fmt.Errorf("chapter title is required")
	}
	if len(a.Includes) == 0 {
		return "", fmt.Errorf("chapter requires at least one included hunk")
	}
	if err := r.Sync(ctx, tourID); err != nil {
		return "", err
	}
	tour, task, err := r.tourTask(ctx, tourID)
	if err != nil {
		return "", err
	}
	repo, err := r.repositoryForTask(ctx, task)
	if err != nil {
		return "", err
	}
	taskID := tour.TaskID
	raw, err := gitpkg.DiffRange(ctx, repo, tour.BaseSHA, "HEAD")
	if err != nil {
		return "", err
	}
	files := gitpkg.ParseUnifiedDiff(raw)
	stepID := generateReviewStepID()
	step := &store.ReviewStep{ID: stepID, TaskID: taskID, TourID: tourID, PassID: ""}
	members, err := resolveChapterIncludes(tour, step, files, a.Includes)
	if err != nil {
		return "", err
	}
	steps, err := r.store.ListReviewSteps(ctx, tourID)
	if err != nil {
		return "", err
	}
	chapterSeq := 0
	for _, step := range steps {
		if step.Kind == "chapter" && step.Seq >= chapterSeq {
			chapterSeq = step.Seq + 1
		}
	}
	// Copied last: everything else about the chapter is known to be good.
	images, added, err := r.keepMarkdownImages(tourID, "narration", a.Narration, a.NarrationDir)
	if err != nil {
		return "", err
	}
	err = r.store.InsertReviewChapter(ctx, store.ReviewStep{ID: stepID, TaskID: taskID, TourID: tourID, Kind: "chapter", Files: "[]",
		Title: a.Title, Narration: a.Narration, Images: images, Risk: a.Risk, OrderHint: a.OrderHint, Seq: chapterSeq}, members)
	if err != nil {
		r.images.discard(tourID, added)
		return "", err
	}
	r.publish(tourID, stepID, "chapter")
	return stepID, nil
}

type ChapterEditArgs struct {
	Title     *string
	Narration *string
	// NarrationDir is the folder a relative image path in the new narration
	// is taken from. Empty is the working directory.
	NarrationDir    string
	Risk            *string
	OrderHint       *int
	ClearOrderHint  bool
	Includes        []ChapterInclude
	ReplaceIncludes bool
}

func resolveChapterIncludes(tour *store.ReviewTour, step *store.ReviewStep, files []gitpkg.FileDiff, includes []ChapterInclude) ([]store.ReviewChapterHunk, error) {
	members := make([]store.ReviewChapterHunk, 0, len(includes))
	for i, include := range includes {
		if include.Hunk < 1 {
			return nil, fmt.Errorf("hunk must be a 1-based positive number")
		}
		var selected *gitpkg.FileDiff
		for j := range files {
			if files[j].OldPath == include.FilePath || files[j].NewPath == include.FilePath {
				selected = &files[j]
				break
			}
		}
		if selected == nil {
			return nil, fmt.Errorf("file %q is not in the review diff", include.FilePath)
		}
		if include.Hunk > len(selected.Hunks) {
			return nil, fmt.Errorf("file %q has %d hunks; cannot select hunk %d", include.FilePath, len(selected.Hunks), include.Hunk)
		}
		members = append(members, store.ReviewChapterHunk{ID: generateReviewID("rch-"), TaskID: tour.TaskID, TourID: tour.ID,
			PassID: step.PassID, StepID: step.ID, FilePath: include.FilePath, HunkAnchor: selected.Hunks[include.Hunk-1].Anchor, Seq: i})
	}
	return members, nil
}

// EditChapter patches chapter metadata and optionally replaces hunk memberships.
func (r *ReviewService) EditChapter(ctx context.Context, tourID, stepPrefix string, a ChapterEditArgs) (string, error) {
	tour, task, err := r.tourTask(ctx, tourID)
	if err != nil {
		return "", err
	}
	step, err := r.store.GetReviewStepByPrefix(ctx, tour.TaskID, stepPrefix)
	if err != nil {
		return "", err
	}
	if step.TourID != tourID || step.Kind != "chapter" {
		return "", store.ErrNotFound
	}
	if a.Title != nil {
		if strings.TrimSpace(*a.Title) == "" {
			return "", fmt.Errorf("chapter title is required")
		}
		step.Title = *a.Title
	}
	if a.Narration != nil {
		step.Narration = *a.Narration
	}
	if a.Risk != nil {
		step.Risk = *a.Risk
	}
	if a.OrderHint != nil {
		step.OrderHint = a.OrderHint
	}
	if a.ClearOrderHint {
		step.OrderHint = nil
	}
	step.ReviewedAt = nil

	var members []store.ReviewChapterHunk
	if a.ReplaceIncludes {
		if len(a.Includes) == 0 {
			return "", fmt.Errorf("chapter requires at least one included hunk")
		}
		repo, err := r.repositoryForTask(ctx, task)
		if err != nil {
			return "", err
		}
		raw, err := gitpkg.DiffRange(ctx, repo, tour.BaseSHA, "HEAD")
		if err != nil {
			return "", err
		}
		files := gitpkg.ParseUnifiedDiff(raw)
		members, err = resolveChapterIncludes(tour, step, files, a.Includes)
		if err != nil {
			return "", err
		}
	}
	var added []string
	if a.Narration != nil {
		// Copied last: everything else about the edit is known to be good.
		// The copies the old narration named stay until nothing names them.
		step.Images, added, err = r.keepMarkdownImages(tourID, "narration", *a.Narration, a.NarrationDir)
		if err != nil {
			return "", err
		}
	}
	if err := r.store.UpdateReviewChapter(ctx, *step, members, a.ReplaceIncludes); err != nil {
		r.images.discard(tourID, added)
		return "", err
	}
	if err := r.markTourCapturing(ctx, tour); err != nil {
		return "", err
	}
	r.publish(tourID, step.ID, "chapter_edited")
	return step.ID, nil
}

// RemoveChapter deletes one authored chapter without affecting its selected code.
func (r *ReviewService) RemoveChapter(ctx context.Context, tourID, stepPrefix string) (string, error) {
	tour, err := r.store.GetReviewTour(ctx, tourID)
	if err != nil {
		return "", err
	}
	step, err := r.store.GetReviewStepByPrefix(ctx, tour.TaskID, stepPrefix)
	if err != nil {
		return "", err
	}
	if step.TourID != tourID || step.Kind != "chapter" {
		return "", store.ErrNotFound
	}
	if err := r.store.DeleteReviewChapter(ctx, step.ID); err != nil {
		return "", err
	}
	if err := r.markTourCapturing(ctx, tour); err != nil {
		return "", err
	}
	r.publish(tourID, step.ID, "chapter_removed")
	return step.ID, nil
}

type AnnotateArgs struct {
	SHA       string
	Text      string
	Files     []string
	Risk      string
	OrderHint *int
	SubtaskID string
	Hunk      *int
	LineStart *int
	LineEnd   *int
}

// Annotate enriches the tour: appends narration, sets risk and reading order
// on a commit step, or records a file-anchored note.
func (r *ReviewService) Annotate(ctx context.Context, tourID string, a AnnotateArgs) (string, error) {
	if err := r.Sync(ctx, tourID); err != nil {
		return "", err
	}
	tour, err := r.store.GetReviewTour(ctx, tourID)
	if err != nil {
		return "", err
	}
	taskID := tour.TaskID

	if a.Hunk != nil {
		return r.insertHunkNote(ctx, tourID, taskID, a)
	}
	if a.SHA == "" && len(a.Files) > 0 {
		return r.insertNoteStep(ctx, tourID, taskID, a)
	}

	steps, err := r.store.ListReviewSteps(ctx, tourID)
	if err != nil {
		return "", err
	}
	target, err := resolveAnnotateTarget(steps, a.SHA)
	if err != nil {
		return "", err
	}
	updated, err := r.store.UpdateReviewStep(ctx, target.ID, func(st *store.ReviewStep) {
		st.Narration = appendNarration(st.Narration, a.Text)
		st.ReviewedAt = nil
		if a.Risk != "" {
			st.Risk = a.Risk
		}
		if a.OrderHint != nil {
			st.OrderHint = a.OrderHint
		}
		if a.SubtaskID != "" {
			st.SubtaskID = a.SubtaskID
		}
	})
	if err != nil {
		return "", err
	}
	if err := r.markTourCapturing(ctx, tour); err != nil {
		return "", err
	}
	r.publish(tourID, updated.ID, "annotated")
	return updated.ID, nil
}

func (r *ReviewService) insertHunkNote(ctx context.Context, tourID, taskID string, a AnnotateArgs) (string, error) {
	if len(a.Files) != 1 {
		return "", fmt.Errorf("--hunk requires exactly one --file path")
	}
	if *a.Hunk < 1 {
		return "", fmt.Errorf("--hunk must be a 1-based positive number")
	}
	steps, err := r.store.ListReviewSteps(ctx, tourID)
	if err != nil {
		return "", err
	}
	target, err := resolveAnnotateTarget(steps, a.SHA)
	if err != nil {
		return "", err
	}
	files, err := r.StepDiff(ctx, tourID, target.ID)
	if err != nil {
		return "", err
	}
	path := a.Files[0]
	var file *gitpkg.FileDiff
	for i := range files {
		if files[i].OldPath == path || files[i].NewPath == path {
			file = &files[i]
			break
		}
	}
	if file == nil {
		return "", fmt.Errorf("file %q is not in commit %s", path, target.CommitSHA)
	}
	if *a.Hunk > len(file.Hunks) {
		return "", fmt.Errorf("file %q has %d hunks; cannot select hunk %d", path, len(file.Hunks), *a.Hunk)
	}
	selectedHunk := file.Hunks[*a.Hunk-1]
	var lineAnchor string
	if a.LineStart != nil || a.LineEnd != nil {
		if a.LineStart == nil || a.LineEnd == nil || *a.LineStart < 1 || *a.LineEnd < *a.LineStart || *a.LineEnd > len(selectedHunk.Lines) {
			return "", fmt.Errorf("hunk %d has %d lines; cannot select lines %v-%v", *a.Hunk, len(selectedHunk.Lines), intValue(a.LineStart), intValue(a.LineEnd))
		}
		lineAnchor = reviewLineAnchor(selectedHunk.Lines[*a.LineStart-1 : *a.LineEnd])
	}
	id := generateReviewHunkNoteID()
	if err := r.store.InsertReviewHunkNote(ctx, store.ReviewHunkNote{
		ID: id, TaskID: taskID, TourID: tourID, StepID: target.ID, FilePath: path,
		HunkAnchor: selectedHunk.Anchor, LineStart: a.LineStart, LineEnd: a.LineEnd,
		LineAnchor: lineAnchor, Body: a.Text, Risk: a.Risk, OrderHint: a.OrderHint,
	}); err != nil {
		return "", err
	}
	if _, err := r.store.UpdateReviewStep(ctx, target.ID, func(st *store.ReviewStep) {
		st.ReviewedAt = nil
	}); err != nil {
		return "", err
	}
	tour, err := r.store.GetReviewTour(ctx, tourID)
	if err != nil {
		return "", err
	}
	if err := r.markTourCapturing(ctx, tour); err != nil {
		return "", err
	}
	r.publish(tourID, target.ID, "annotated")
	return id, nil
}

func intValue(value *int) int {
	if value == nil {
		return 0
	}
	return *value
}

func strValue(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func reviewLineAnchor(lines []gitpkg.Line) string {
	hash := sha256.New()
	for _, line := range lines {
		hash.Write([]byte(line.Text))
		hash.Write([]byte{'\n'})
	}
	return hex.EncodeToString(hash.Sum(nil))
}

type AnnotationEditArgs struct {
	Text           *string
	Risk           *string
	OrderHint      *int
	ClearOrderHint bool
	FilePath       *string
	Hunk           *int
	LineStart      *int
	LineEnd        *int
	ClearLines     bool
}

// EditAnnotation patches any identity returned by review annotate.
func (r *ReviewService) EditAnnotation(ctx context.Context, tourID, prefix string, a AnnotationEditArgs) (string, error) {
	tour, err := r.store.GetReviewTour(ctx, tourID)
	if err != nil {
		return "", err
	}
	if a.Text != nil && strings.TrimSpace(*a.Text) == "" {
		return "", fmt.Errorf("annotation text is required")
	}
	if strings.HasPrefix(prefix, "rhn-") {
		note, err := r.store.GetReviewHunkNoteByPrefix(ctx, tourID, prefix)
		if err != nil {
			return "", err
		}
		if a.Text != nil {
			note.Body = *a.Text
		}
		if a.Risk != nil {
			note.Risk = *a.Risk
		}
		if a.OrderHint != nil {
			note.OrderHint = a.OrderHint
		}
		if a.ClearOrderHint {
			note.OrderHint = nil
		}
		if a.FilePath != nil || a.Hunk != nil {
			if a.FilePath == nil || a.Hunk == nil {
				return "", fmt.Errorf("moving a hunk annotation requires both --file and --hunk")
			}
			files, err := r.StepDiff(ctx, tourID, note.StepID)
			if err != nil {
				return "", err
			}
			selected, lineAnchor, err := resolveHunkSelection(files, *a.FilePath, *a.Hunk, a.LineStart, a.LineEnd)
			if err != nil {
				return "", err
			}
			note.FilePath, note.HunkAnchor, note.LineAnchor = *a.FilePath, selected.Anchor, lineAnchor
			note.LineStart, note.LineEnd = a.LineStart, a.LineEnd
		} else if a.LineStart != nil || a.LineEnd != nil {
			files, err := r.StepDiff(ctx, tourID, note.StepID)
			if err != nil {
				return "", err
			}
			hunkNumber, err := findHunkNumber(files, note.FilePath, note.HunkAnchor)
			if err != nil {
				return "", err
			}
			selected, lineAnchor, err := resolveHunkSelection(files, note.FilePath, hunkNumber, a.LineStart, a.LineEnd)
			if err != nil {
				return "", err
			}
			note.HunkAnchor, note.LineStart, note.LineEnd, note.LineAnchor = selected.Anchor, a.LineStart, a.LineEnd, lineAnchor
		}
		if a.ClearLines {
			note.LineStart, note.LineEnd, note.LineAnchor = nil, nil, ""
		}
		if err := r.store.UpdateReviewHunkNote(ctx, *note); err != nil {
			return "", err
		}
		if err := r.markTourCapturing(ctx, tour); err != nil {
			return "", err
		}
		r.publish(tourID, note.StepID, "annotation_edited")
		return note.ID, nil
	}

	step, err := r.store.GetReviewStepByPrefix(ctx, tour.TaskID, prefix)
	if err != nil {
		return "", err
	}
	if step.TourID != tourID || (step.Kind != "commit" && step.Kind != "note") {
		return "", store.ErrNotFound
	}
	if a.Text != nil {
		step.Narration = *a.Text
	}
	if a.Risk != nil {
		step.Risk = *a.Risk
	}
	if a.OrderHint != nil {
		step.OrderHint = a.OrderHint
	}
	if a.ClearOrderHint {
		step.OrderHint = nil
	}
	if a.Hunk != nil || a.LineStart != nil || a.LineEnd != nil || a.ClearLines {
		return "", fmt.Errorf("hunk and line anchors only apply to durable hunk annotations")
	}
	if a.FilePath != nil {
		if step.Kind != "note" {
			return "", fmt.Errorf("--file without --hunk can only move a file-note annotation")
		}
		encoded, err := json.Marshal([]string{*a.FilePath})
		if err != nil {
			return "", err
		}
		step.Files = string(encoded)
	}
	step.ReviewedAt = nil
	if _, err := r.store.UpdateReviewStep(ctx, step.ID, func(st *store.ReviewStep) { *st = *step }); err != nil {
		return "", err
	}
	if err := r.markTourCapturing(ctx, tour); err != nil {
		return "", err
	}
	r.publish(tourID, step.ID, "annotation_edited")
	return step.ID, nil
}

func resolveHunkSelection(files []gitpkg.FileDiff, path string, hunk int, start, end *int) (*gitpkg.Hunk, string, error) {
	if hunk < 1 {
		return nil, "", fmt.Errorf("--hunk must be a 1-based positive number")
	}
	var file *gitpkg.FileDiff
	for i := range files {
		if files[i].OldPath == path || files[i].NewPath == path {
			file = &files[i]
			break
		}
	}
	if file == nil {
		return nil, "", fmt.Errorf("file %q is not in the annotation diff", path)
	}
	if hunk > len(file.Hunks) {
		return nil, "", fmt.Errorf("file %q has %d hunks; cannot select hunk %d", path, len(file.Hunks), hunk)
	}
	selected := &file.Hunks[hunk-1]
	lineAnchor := ""
	if start != nil || end != nil {
		if start == nil || end == nil || *start < 1 || *end < *start || *end > len(selected.Lines) {
			return nil, "", fmt.Errorf("hunk %d has %d lines; cannot select lines %d-%d", hunk, len(selected.Lines), intValue(start), intValue(end))
		}
		lineAnchor = reviewLineAnchor(selected.Lines[*start-1 : *end])
	}
	return selected, lineAnchor, nil
}

func findHunkNumber(files []gitpkg.FileDiff, path, anchor string) (int, error) {
	for _, file := range files {
		if file.OldPath == path || file.NewPath == path {
			for i, h := range file.Hunks {
				if h.Anchor == anchor {
					return i + 1, nil
				}
			}
		}
	}
	return 0, fmt.Errorf("annotation anchor is no longer present in file %q; supply --file and --hunk", path)
}

// RemoveAnnotation removes a note identity or clears metadata on a commit identity.
func (r *ReviewService) RemoveAnnotation(ctx context.Context, tourID, prefix string) (string, error) {
	tour, err := r.store.GetReviewTour(ctx, tourID)
	if err != nil {
		return "", err
	}
	if strings.HasPrefix(prefix, "rhn-") {
		note, err := r.store.GetReviewHunkNoteByPrefix(ctx, tourID, prefix)
		if err != nil {
			return "", err
		}
		if err := r.store.DeleteReviewHunkNote(ctx, note.ID); err != nil {
			return "", err
		}
		if err := r.markTourCapturing(ctx, tour); err != nil {
			return "", err
		}
		r.publish(tourID, note.StepID, "annotation_removed")
		return note.ID, nil
	}
	step, err := r.store.GetReviewStepByPrefix(ctx, tour.TaskID, prefix)
	if err != nil {
		return "", err
	}
	if step.TourID != tourID || (step.Kind != "commit" && step.Kind != "note") {
		return "", store.ErrNotFound
	}
	if step.Kind == "note" {
		if err := r.store.DeleteReviewStep(ctx, step.ID); err != nil {
			return "", err
		}
	} else {
		if _, err := r.store.UpdateReviewStep(ctx, step.ID, func(st *store.ReviewStep) { st.Narration = ""; st.Risk = ""; st.OrderHint = nil; st.ReviewedAt = nil }); err != nil {
			return "", err
		}
	}
	if err := r.markTourCapturing(ctx, tour); err != nil {
		return "", err
	}
	r.publish(tourID, step.ID, "annotation_removed")
	return step.ID, nil
}

func (r *ReviewService) markTourCapturing(ctx context.Context, tour *store.ReviewTour) error {
	if tour.Status != "ready" && tour.Status != "reviewed" {
		return nil
	}
	_, err := r.store.UpdateReviewTour(ctx, tour.ID, func(rt *store.ReviewTour) { rt.Status = "capturing" })
	return err
}

func (r *ReviewService) insertNoteStep(ctx context.Context, tourID, taskID string, a AnnotateArgs) (string, error) {
	filesJSON, err := json.Marshal(a.Files)
	if err != nil {
		return "", err
	}
	steps, err := r.store.ListReviewSteps(ctx, tourID)
	if err != nil {
		return "", err
	}
	noteCount := 0
	for _, s := range steps {
		if s.Kind == "note" {
			noteCount++
		}
	}
	id := generateReviewStepID()
	if _, err := r.store.InsertReviewStep(ctx, store.ReviewStep{
		ID:        id,
		TaskID:    taskID,
		TourID:    tourID,
		Kind:      "note",
		Files:     string(filesJSON),
		Title:     noteTitle(a.Files),
		Narration: a.Text,
		Risk:      a.Risk,
		OrderHint: a.OrderHint,
		Seq:       reviewSeqNoteBase + noteCount,
		SubtaskID: a.SubtaskID,
	}); err != nil {
		return "", err
	}
	r.publish(tourID, id, "annotated")
	return id, nil
}

// resolveAnnotateTarget picks the commit step an annotation lands on: the
// exact SHA (full or abbreviated) when given, otherwise the newest commit.
func resolveAnnotateTarget(steps []store.ReviewStep, sha string) (*store.ReviewStep, error) {
	var newest *store.ReviewStep
	for i := range steps {
		s := &steps[i]
		if s.Kind != "commit" || s.OrphanedAt != nil {
			continue
		}
		if sha != "" && strings.HasPrefix(s.CommitSHA, sha) {
			return s, nil
		}
		if newest == nil || s.Seq > newest.Seq {
			newest = s
		}
	}
	if sha != "" {
		return nil, fmt.Errorf("no review step for commit %q (is it committed in the task worktree?)", sha)
	}
	if newest == nil {
		return nil, fmt.Errorf("no commit steps to annotate; commit your work first or use --file for a note")
	}
	return newest, nil
}

func appendNarration(existing, text string) string {
	if strings.TrimSpace(existing) == "" {
		return text
	}
	if strings.TrimSpace(text) == "" {
		return existing
	}
	return existing + "\n\n" + text
}

func noteTitle(files []string) string {
	if len(files) == 1 {
		return "Note: " + files[0]
	}
	return fmt.Sprintf("Note: %s (+%d more)", files[0], len(files)-1)
}

// Ready marks the tour as awaiting human review. Called by the agent when it
// considers its work complete.
func (r *ReviewService) Ready(ctx context.Context, tourID, summary string) error {
	if err := r.Sync(ctx, tourID); err != nil {
		return err
	}
	tour, task, err := r.tourTask(ctx, tourID)
	if err != nil {
		return err
	}
	if tour.Status == "reviewed" {
		unreviewed, err := r.unreviewedCount(ctx, tourID)
		if err != nil {
			return err
		}
		if unreviewed == 0 {
			return nil
		}
	}
	taskID := tour.TaskID
	repo, err := r.repositoryForTask(ctx, task)
	if err != nil {
		return err
	}
	head, err := gitpkg.Head(ctx, repo)
	if err != nil {
		return err
	}
	if err := r.rebuildRemainingChapter(ctx, tourID, taskID, repo, head); err != nil {
		return err
	}
	now := time.Now().UTC().Format("2006-01-02 15:04:05")
	_, err = r.store.UpdateReviewTour(ctx, tourID, func(rt *store.ReviewTour) {
		rt.Status = "ready"
		rt.HeadSHA = head
		if summary != "" {
			rt.Summary = summary
		}
		rt.ReadyAt = &now
	})
	if err != nil {
		return err
	}
	pass, err := r.store.GetActiveReviewPass(ctx, tourID)
	if err != nil {
		return err
	}
	if _, err := r.store.UpdateReviewPass(ctx, pass.ID, func(rp *store.ReviewPass) {
		rp.Status = "ready"
		rp.HeadSHA = head
		if summary != "" {
			rp.Summary = summary
		}
		rp.ReadyAt = &now
	}); err != nil {
		return err
	}
	r.publish(tourID, "", "ready")
	return nil
}

func (r *ReviewService) rebuildRemainingChapter(ctx context.Context, tourID, taskID, repo, head string) error {
	steps, err := r.store.ListReviewSteps(ctx, tourID)
	if err != nil {
		return err
	}
	covered := map[string]bool{}
	hasAuthored := false
	for _, step := range steps {
		if step.Kind != "chapter" {
			continue
		}
		members, err := r.store.ListReviewChapterHunks(ctx, step.ID)
		if err != nil {
			return err
		}
		generated := len(members) > 0 && members[0].Generated
		if generated {
			if err := r.store.DeleteReviewChapter(ctx, step.ID); err != nil {
				return err
			}
			continue
		}
		hasAuthored = true
		for _, member := range members {
			covered[member.FilePath+"\x00"+member.HunkAnchor] = true
		}
	}
	if !hasAuthored {
		return nil
	}
	tour, err := r.store.GetReviewTour(ctx, tourID)
	if err != nil {
		return err
	}
	raw, err := gitpkg.DiffRange(ctx, repo, tour.BaseSHA, head)
	if err != nil {
		return err
	}
	stepID := generateReviewStepID()
	var members []store.ReviewChapterHunk
	seq := 0
	for _, file := range gitpkg.ParseUnifiedDiff(raw) {
		path := file.NewPath
		if path == "" || path == "/dev/null" {
			path = file.OldPath
		}
		for _, hunk := range file.Hunks {
			if covered[path+"\x00"+hunk.Anchor] || covered[file.OldPath+"\x00"+hunk.Anchor] || covered[file.NewPath+"\x00"+hunk.Anchor] {
				continue
			}
			members = append(members, store.ReviewChapterHunk{ID: generateReviewID("rch-"), TaskID: taskID, TourID: tourID, StepID: stepID, FilePath: path, HunkAnchor: hunk.Anchor, Seq: seq, Generated: true})
			seq++
		}
	}
	members = uniqueReviewChapterHunks(members)
	if len(members) == 0 {
		return nil
	}
	return r.store.InsertReviewChapter(ctx, store.ReviewStep{ID: stepID, TaskID: taskID, TourID: tourID, Kind: "chapter", Files: "[]", Title: "Remaining changes", Narration: "Changes not assigned to an authored review chapter.", Risk: "unsure", Seq: reviewSeqNoteBase - 1}, members)
}

func uniqueReviewChapterHunks(hunks []store.ReviewChapterHunk) []store.ReviewChapterHunk {
	seen := make(map[string]bool, len(hunks))
	unique := hunks[:0]
	for _, hunk := range hunks {
		key := hunk.FilePath + "\x00" + hunk.HunkAnchor
		if seen[key] {
			continue
		}
		seen[key] = true
		hunk.Seq = len(unique)
		unique = append(unique, hunk)
	}
	return unique
}

// Delete discards a task's complete review packet. Git history and task state
// are untouched; the next capture starts a fresh tour.
func (r *ReviewService) Delete(ctx context.Context, tourID string) error {
	_, err := r.DeleteMany(ctx, []string{tourID})
	return err
}

// DeleteMany atomically discards complete review packets and publishes queue
// updates only after every selected tour has been removed.
func (r *ReviewService) DeleteMany(ctx context.Context, tourIDs []string) (int, error) {
	tours, err := r.store.DeleteReviewTours(ctx, tourIDs)
	if err != nil {
		return 0, err
	}
	for _, tour := range tours {
		r.images.remove(tour.ID)
		r.publishDeleted(tour.ID, tour.TaskID)
	}
	return len(tours), nil
}

// Restart discards all authored and generated artifacts while preserving the
// capture boundary needed to rebuild the tour after a rebase or substantial rework.
type ReviewFindingInput struct {
	Body       string `json:"body"`
	StepID     string `json:"step_id,omitempty"`
	FilePath   string `json:"file_path,omitempty"`
	HunkAnchor string `json:"hunk_anchor,omitempty"`
	LineStart  *int   `json:"line_start,omitempty"`
	LineEnd    *int   `json:"line_end,omitempty"`
}

// validLineRange says a finding's lines are both left out, or both given
// with the first at least 1 and the last not before it.
func validLineRange(start, end *int) bool {
	if start == nil || end == nil {
		return start == nil && end == nil
	}
	return *start >= 1 && *end >= *start
}

func (r *ReviewService) CreateFinding(ctx context.Context, tourID string, input ReviewFindingInput) (*store.ReviewFinding, error) {
	input.Body = strings.TrimSpace(input.Body)
	if input.Body == "" {
		return nil, fmt.Errorf("finding body is required")
	}
	tour, err := r.store.GetReviewTour(ctx, tourID)
	if err != nil {
		return nil, err
	}
	pass, err := r.store.GetActiveReviewPass(ctx, tourID)
	if err != nil {
		return nil, err
	}
	if input.StepID != "" {
		step, err := r.store.GetReviewStepByPrefix(ctx, tour.TaskID, input.StepID)
		if err != nil {
			return nil, err
		}
		if step.TourID != tourID || step.PassID != pass.ID {
			return nil, store.ErrNotFound
		}
		input.StepID = step.ID
	}
	if !validLineRange(input.LineStart, input.LineEnd) {
		return nil, fmt.Errorf("finding line range is invalid")
	}
	finding := &store.ReviewFinding{ID: generateReviewID("rf-"), TaskID: tour.TaskID, TourID: tourID,
		PassID: pass.ID, StepID: input.StepID, FilePath: input.FilePath, HunkAnchor: input.HunkAnchor,
		LineStart: input.LineStart, LineEnd: input.LineEnd, Body: input.Body, Status: "open"}
	if err := r.store.InsertReviewFinding(ctx, *finding); err != nil {
		return nil, err
	}
	r.publish(tourID, input.StepID, "finding_created")
	return finding, nil
}

func (r *ReviewService) RequestPlan(ctx context.Context, tourID string, findingIDs []string) (*store.ReviewPlanRequest, error) {
	if len(findingIDs) == 0 {
		return nil, fmt.Errorf("at least one open finding is required")
	}
	tour, err := r.store.GetReviewTour(ctx, tourID)
	if err != nil {
		return nil, err
	}
	pass, err := r.store.GetActiveReviewPass(ctx, tourID)
	if err != nil {
		return nil, err
	}
	request, err := r.store.InsertReviewPlanRequest(ctx, store.ReviewPlanRequest{
		ID: generateReviewID("rpr-"), TaskID: tour.TaskID, TourID: tourID, PassID: pass.ID,
	}, findingIDs)
	if err != nil {
		return nil, err
	}
	command := fmt.Sprintf("legato plan submit <bundle-dir> --task %s --review-pass %s", tour.TaskID, pass.ID)
	for _, findingID := range findingIDs {
		command += " --finding " + findingID
	}
	line := fmt.Sprintf("[legato review] Follow-up plan requested from pass %s findings %s. Author the plan bundle, then run: %s", pass.ID, strings.Join(findingIDs, ","), command)
	_, delivered, err := r.interactions.Enqueue(ctx, "review", tourID, pass.ID, request.ID, "plan_requested", line, tour.TaskID)
	if err != nil {
		return nil, err
	}
	if delivered {
		if err := r.store.MarkReviewPlanRequestDelivered(ctx, request.ID); err != nil {
			return nil, err
		}
		requests, err := r.store.ListReviewPlanRequestsByPass(ctx, pass.ID)
		if err != nil {
			return nil, err
		}
		request = &requests[len(requests)-1]
	}
	r.publish(tourID, "", "plan_requested")
	if !delivered {
		return request, ErrAgentOffline
	}
	return request, nil
}

func (r *ReviewService) AdvancePass(ctx context.Context, tourID, guidance string) error {
	tour, err := r.store.GetReviewTour(ctx, tourID)
	if err != nil {
		return err
	}
	if _, err := r.store.AdvanceReviewPass(ctx, tourID, strings.TrimSpace(guidance)); err != nil {
		return err
	}
	r.publishEvent(tour.ID, tour.TaskID, "", "pass_advanced")
	return nil
}

func (r *ReviewService) Restart(ctx context.Context, tourID string) error {
	return r.RestartWithFeedback(ctx, tourID, "")
}

func (r *ReviewService) RestartWithFeedback(ctx context.Context, tourID, feedback string) error {
	tour, err := r.store.GetReviewTour(ctx, tourID)
	if err != nil {
		return err
	}
	if err := r.store.RestartReviewTourWithGuidance(ctx, tourID, strings.TrimSpace(feedback)); err != nil {
		return err
	}
	r.publishEvent(tour.ID, tour.TaskID, "", "restarted")
	return nil
}

// Complete finishes the human review: stamps every step reviewed, records the
// newest commit SHA as the watermark, and closes the tour.
func (r *ReviewService) Complete(ctx context.Context, tourID string) error {
	if err := r.Sync(ctx, tourID); err != nil {
		return err
	}
	steps, err := r.store.ListReviewSteps(ctx, tourID)
	if err != nil {
		return err
	}
	now := time.Now().UTC().Format("2006-01-02 15:04:05")
	watermark := ""
	maxSeq := -1
	for _, s := range steps {
		if s.ReviewedAt == nil {
			if _, err := r.store.UpdateReviewStep(ctx, s.ID, func(st *store.ReviewStep) {
				st.ReviewedAt = &now
			}); err != nil {
				return err
			}
		}
		if s.Kind == "commit" && s.OrphanedAt == nil && s.Seq > maxSeq {
			maxSeq = s.Seq
			watermark = s.CommitSHA
		}
	}
	if _, err := r.store.UpdateReviewTour(ctx, tourID, func(rt *store.ReviewTour) {
		rt.Status = "reviewed"
		if rt.HeadSHA != "" {
			rt.LastReviewedSHA = rt.HeadSHA
		} else if watermark != "" {
			rt.LastReviewedSHA = watermark
		}
	}); err != nil {
		return err
	}
	pass, err := r.store.GetActiveReviewPass(ctx, tourID)
	if err != nil {
		return err
	}
	if _, err := r.store.UpdateReviewPass(ctx, pass.ID, func(rp *store.ReviewPass) {
		rp.Status = "reviewed"
		rp.ReviewedAt = &now
	}); err != nil {
		return err
	}
	r.publish(tourID, "", "reviewed")
	return nil
}

// syncDirtyStep maintains the synthetic step representing uncommitted work:
// created when the worktree is dirty, re-flagged unreviewed when its content
// changes, removed when the worktree is clean. Returns whether anything changed.
func (r *ReviewService) syncDirtyStep(ctx context.Context, tourID, taskID, repo string) (bool, error) {
	diff, err := gitpkg.DiffWorktree(ctx, repo)
	if err != nil {
		return false, err
	}
	status, err := gitpkg.StatusPorcelain(ctx, repo)
	if err != nil {
		return false, err
	}
	steps, err := r.store.ListReviewSteps(ctx, tourID)
	if err != nil {
		return false, err
	}
	var existing *store.ReviewStep
	for i := range steps {
		if steps[i].Kind == "dirty" {
			existing = &steps[i]
			break
		}
	}

	if strings.TrimSpace(status) == "" {
		if existing != nil {
			return true, r.store.DeleteReviewStep(ctx, existing.ID)
		}
		return false, nil
	}

	fingerprint := dirtyFingerprint(status, diff)
	if existing == nil {
		_, err := r.store.InsertReviewStep(ctx, store.ReviewStep{
			ID:               generateReviewStepID(),
			TaskID:           taskID,
			TourID:           tourID,
			Kind:             "dirty",
			Files:            "[]",
			Title:            "Uncommitted changes",
			Seq:              reviewSeqDirty,
			DirtyFingerprint: fingerprint,
		})
		return true, err
	}
	if existing.DirtyFingerprint != fingerprint {
		_, err := r.store.UpdateReviewStep(ctx, existing.ID, func(st *store.ReviewStep) {
			st.DirtyFingerprint = fingerprint
			st.ReviewedAt = nil
		})
		return true, err
	}
	return false, nil
}

// ReviewChapterView is chapter metadata plus its durable hunk memberships.
type ReviewChapterView struct {
	ID         string                    `json:"id"`
	Title      string                    `json:"title"`
	Narration  string                    `json:"narration"`
	Risk       string                    `json:"risk"`
	OrderHint  *int                      `json:"order_hint,omitempty"`
	Seq        int                       `json:"seq"`
	Generated  bool                      `json:"generated"`
	ReviewedAt *string                   `json:"reviewed_at,omitempty"`
	Hunks      []store.ReviewChapterHunk `json:"hunks"`
}

// ReviewChaptersView is the ordered chapter index for one tour.
type ReviewChaptersView struct {
	Tour     store.ReviewTour    `json:"tour"`
	Chapters []ReviewChapterView `json:"chapters"`
}

// ReviewChapterDetail adds the selected structured diff to chapter metadata.
type ReviewChapterDetail struct {
	ReviewChapterView
	Diff      []gitpkg.FileDiff      `json:"diff"`
	HunkNotes []store.ReviewHunkNote `json:"hunk_notes"`
}

// Chapters returns every persisted chapter in review order with its durable
// memberships. Generated chapters remain identifiable to automation.
func (r *ReviewService) Chapters(ctx context.Context, tourID string) (*ReviewChaptersView, error) {
	tour, err := r.store.GetReviewTour(ctx, tourID)
	if err != nil {
		return nil, err
	}
	steps, err := r.store.ListReviewSteps(ctx, tourID)
	if err != nil {
		return nil, err
	}
	chapters := make([]ReviewChapterView, 0)
	for _, step := range steps {
		if step.Kind != "chapter" {
			continue
		}
		chapter, err := r.chapterView(ctx, step)
		if err != nil {
			return nil, err
		}
		chapters = append(chapters, chapter)
	}
	return &ReviewChaptersView{Tour: *tour, Chapters: chapters}, nil
}

// Chapter returns one chapter selected by full ID or unambiguous prefix,
// including only the base-to-head hunks assigned to it.
func (r *ReviewService) Chapter(ctx context.Context, tourID, stepPrefix string) (*ReviewChapterDetail, error) {
	tour, err := r.store.GetReviewTour(ctx, tourID)
	if err != nil {
		return nil, err
	}
	step, err := r.store.GetReviewStepByPrefix(ctx, tour.TaskID, stepPrefix)
	if err != nil {
		return nil, err
	}
	if step.TourID != tourID || step.Kind != "chapter" {
		return nil, store.ErrNotFound
	}
	chapter, err := r.chapterView(ctx, *step)
	if err != nil {
		return nil, err
	}
	diff, err := r.StepDiff(ctx, tourID, step.ID)
	if err != nil {
		return nil, err
	}
	if diff == nil {
		diff = []gitpkg.FileDiff{}
	}
	notes, err := r.store.ListReviewHunkNotes(ctx, tourID)
	if err != nil {
		return nil, err
	}
	notes = projectHunkNotesToChapter(notes, chapter)
	notes = reanchorLineNotes(notes, diff)
	return &ReviewChapterDetail{ReviewChapterView: chapter, Diff: diff, HunkNotes: notes}, nil
}

func (r *ReviewService) chapterView(ctx context.Context, step store.ReviewStep) (ReviewChapterView, error) {
	hunks, err := r.store.ListReviewChapterHunks(ctx, step.ID)
	if err != nil {
		return ReviewChapterView{}, err
	}
	if hunks == nil {
		hunks = []store.ReviewChapterHunk{}
	}
	generated := len(hunks) > 0
	for _, hunk := range hunks {
		if !hunk.Generated {
			generated = false
			break
		}
	}
	return ReviewChapterView{
		ID: step.ID, Title: step.Title, Narration: step.Narration, Risk: step.Risk,
		OrderHint: step.OrderHint, Seq: step.Seq, Generated: generated,
		ReviewedAt: step.ReviewedAt, Hunks: hunks,
	}, nil
}

// ReviewTourView is the assembled read model for the review UIs.
type ReviewPassView struct {
	Pass         store.ReviewPass          `json:"pass"`
	CapturedPlan *store.ReviewPassPlan     `json:"captured_plan,omitempty"`
	Steps        []store.ReviewStep        `json:"steps"`
	Messages     []store.ReviewMessage     `json:"messages"`
	HunkNotes    []store.ReviewHunkNote    `json:"hunk_notes"`
	Findings     []store.ReviewFinding     `json:"findings"`
	PlanRequests []store.ReviewPlanRequest `json:"plan_requests"`
}

type ReviewTourView struct {
	Tour      store.ReviewTour       `json:"tour"`
	Passes    []ReviewPassView       `json:"passes"`
	Steps     []store.ReviewStep     `json:"steps"`
	Messages  []store.ReviewMessage  `json:"messages"`
	HunkNotes []store.ReviewHunkNote `json:"hunk_notes"`
	// The image files that the tour's Markdown shows: a step's narration by
	// step ID, a message's body by message ID, and a pass's captured plan by
	// pass ID. They cover every pass of the tour.
	StepImages    map[string][]DocumentImage `json:"step_images,omitempty"`
	MessageImages map[int][]DocumentImage    `json:"message_images,omitempty"`
	PlanImages    map[string][]DocumentImage `json:"plan_images,omitempty"`
	// Brief is the newest review brief of the tour's task: what needs the
	// operator after its review loop approved, shown before the steps.
	Brief *ReviewBriefView `json:"brief,omitempty"`
}

// addImages records, in a tour's view, where the images of its steps and
// messages are served.
func (r *ReviewService) addImages(view *ReviewTourView, steps []store.ReviewStep, messages []store.ReviewMessage) {
	for _, step := range steps {
		if images := r.images.list(view.Tour.ID, step.Images); len(images) > 0 {
			if view.StepImages == nil {
				view.StepImages = map[string][]DocumentImage{}
			}
			view.StepImages[step.ID] = images
		}
	}
	for _, message := range messages {
		if images := r.images.list(view.Tour.ID, message.Images); len(images) > 0 {
			if view.MessageImages == nil {
				view.MessageImages = map[int][]DocumentImage{}
			}
			view.MessageImages[message.ID] = images
		}
	}
}

// Tour returns the persisted tour projection: header, ordered steps, transcript.
func (r *ReviewService) Tour(ctx context.Context, tourID string) (*ReviewTourView, error) {
	tour, err := r.store.GetReviewTour(ctx, tourID)
	if err != nil {
		return nil, err
	}
	steps, err := r.store.ListReviewSteps(ctx, tourID)
	if err != nil {
		return nil, err
	}
	steps = reviewableSteps(ctx, r.store, steps, tour.LastReviewedSHA != "")
	msgs, err := r.store.ListReviewMessages(ctx, tourID)
	if err != nil {
		return nil, err
	}
	hunkNotes, err := r.store.ListReviewHunkNotes(ctx, tourID)
	if err != nil {
		return nil, err
	}
	if steps == nil {
		steps = []store.ReviewStep{}
	}
	if msgs == nil {
		msgs = []store.ReviewMessage{}
	}
	hunkNotes, err = projectHunkNotesToVisibleChapters(ctx, r.store, steps, hunkNotes)
	if err != nil {
		return nil, err
	}
	if hunkNotes == nil {
		hunkNotes = []store.ReviewHunkNote{}
	}
	passes, err := r.store.ListReviewPasses(ctx, tourID)
	if err != nil {
		return nil, err
	}
	view := &ReviewTourView{Tour: *tour, Steps: steps, Messages: msgs, HunkNotes: hunkNotes}
	r.addImages(view, steps, msgs)
	if view.Brief, err = LatestReviewBriefForTask(ctx, r.store, tour.TaskID); err != nil {
		return nil, err
	}
	passViews := make([]ReviewPassView, 0, len(passes))
	for _, pass := range passes {
		passSteps, err := r.store.ListReviewStepsByPass(ctx, pass.ID)
		if err != nil {
			return nil, err
		}
		passMessages, err := r.store.ListReviewMessagesByPass(ctx, pass.ID)
		if err != nil {
			return nil, err
		}
		passNotes, err := r.store.ListReviewHunkNotesByPass(ctx, pass.ID)
		if err != nil {
			return nil, err
		}
		passFindings, err := r.store.ListReviewFindingsByPass(ctx, pass.ID)
		if err != nil {
			return nil, err
		}
		passRequests, err := r.store.ListReviewPlanRequestsByPass(ctx, pass.ID)
		if err != nil {
			return nil, err
		}
		if passSteps == nil {
			passSteps = []store.ReviewStep{}
		}
		if passMessages == nil {
			passMessages = []store.ReviewMessage{}
		}
		if passNotes == nil {
			passNotes = []store.ReviewHunkNote{}
		}
		if passFindings == nil {
			passFindings = []store.ReviewFinding{}
		}
		if passRequests == nil {
			passRequests = []store.ReviewPlanRequest{}
		}
		passView := ReviewPassView{Pass: pass, Steps: passSteps, Messages: passMessages, HunkNotes: passNotes, Findings: passFindings, PlanRequests: passRequests}
		r.addImages(view, passSteps, passMessages)
		if plan, err := r.store.GetReviewPassPlan(ctx, pass.ID); err == nil {
			passView.CapturedPlan = plan
			if images := r.planImages.list(plan.PlanID, plan.Images); len(images) > 0 {
				if view.PlanImages == nil {
					view.PlanImages = map[string][]DocumentImage{}
				}
				view.PlanImages[pass.ID] = images
			}
		} else if !errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
		passViews = append(passViews, passView)
	}
	view.Passes = passViews
	return view, nil
}

func projectHunkNotesToVisibleChapters(ctx context.Context, s *store.Store, steps []store.ReviewStep, notes []store.ReviewHunkNote) ([]store.ReviewHunkNote, error) {
	chapters := make([]ReviewChapterView, 0)
	visible := make(map[string]bool, len(steps))
	for _, step := range steps {
		visible[step.ID] = true
		if step.Kind != "chapter" {
			continue
		}
		hunks, err := s.ListReviewChapterHunks(ctx, step.ID)
		if err != nil {
			return nil, err
		}
		chapters = append(chapters, ReviewChapterView{ID: step.ID, Hunks: hunks})
	}
	if len(chapters) == 0 {
		return notes, nil
	}

	projected := make([]store.ReviewHunkNote, 0, len(notes))
	for _, note := range notes {
		if visible[note.StepID] {
			projected = append(projected, note)
			continue
		}
		matches := chapterMatchesForNote(note, chapters)
		projected = append(projected, matches...)
	}
	return projected, nil
}

func projectHunkNotesToChapter(notes []store.ReviewHunkNote, chapter ReviewChapterView) []store.ReviewHunkNote {
	projected := make([]store.ReviewHunkNote, 0)
	for _, note := range notes {
		projected = append(projected, chapterMatchesForNote(note, []ReviewChapterView{chapter})...)
	}
	return projected
}

func chapterMatchesForNote(note store.ReviewHunkNote, chapters []ReviewChapterView) []store.ReviewHunkNote {
	var exact []store.ReviewHunkNote
	var sameFile []store.ReviewHunkNote
	for _, chapter := range chapters {
		fileMatched := false
		for _, hunk := range chapter.Hunks {
			if note.FilePath != hunk.FilePath {
				continue
			}
			fileMatched = true
			if note.HunkAnchor == hunk.HunkAnchor {
				copy := note
				copy.StepID = chapter.ID
				exact = append(exact, copy)
				break
			}
		}
		if fileMatched {
			copy := note
			copy.StepID = chapter.ID
			sameFile = append(sameFile, copy)
		}
	}
	if len(exact) > 0 {
		return exact
	}
	if len(sameFile) == 1 {
		return sameFile
	}
	return nil
}

func reanchorLineNotes(notes []store.ReviewHunkNote, diff []gitpkg.FileDiff) []store.ReviewHunkNote {
	for i := range notes {
		note := &notes[i]
		if note.LineStart == nil || note.LineEnd == nil || note.LineAnchor == "" {
			continue
		}
		type match struct {
			hunkAnchor string
			start      int
			end        int
		}
		var matches []match
		for _, file := range diff {
			if note.FilePath != file.NewPath && note.FilePath != file.OldPath {
				continue
			}
			span := *note.LineEnd - *note.LineStart + 1
			for _, hunk := range file.Hunks {
				for start := 0; start+span <= len(hunk.Lines); start++ {
					if reviewLineAnchor(hunk.Lines[start:start+span]) == note.LineAnchor {
						matches = append(matches, match{hunkAnchor: hunk.Anchor, start: start + 1, end: start + span})
					}
				}
			}
		}
		if len(matches) == 1 {
			note.HunkAnchor = matches[0].hunkAnchor
			note.LineStart = &matches[0].start
			note.LineEnd = &matches[0].end
		}
	}
	return notes
}

func reviewableSteps(ctx context.Context, s *store.Store, steps []store.ReviewStep, includeFollowUps bool) []store.ReviewStep {
	if !hasAuthoredChapter(ctx, s, steps) {
		return steps
	}
	visible := make([]store.ReviewStep, 0, len(steps))
	for _, step := range steps {
		if step.Kind == "chapter" || (includeFollowUps && step.ReviewedAt == nil && step.OrphanedAt == nil) {
			visible = append(visible, step)
		}
	}
	return visible
}

func hasAuthoredChapter(ctx context.Context, s *store.Store, steps []store.ReviewStep) bool {
	for _, step := range steps {
		if step.Kind != "chapter" {
			continue
		}
		members, err := s.ListReviewChapterHunks(ctx, step.ID)
		if err == nil {
			for _, member := range members {
				if !member.Generated {
					return true
				}
			}
		}
	}
	return false
}

// StepDiff computes the diff a step anchors to, parsed into the interchange
// format both UIs render.
func (r *ReviewService) StepDiff(ctx context.Context, tourID, stepID string) ([]gitpkg.FileDiff, error) {
	tour, task, err := r.tourTask(ctx, tourID)
	if err != nil {
		return nil, err
	}
	taskID := tour.TaskID
	repo, err := r.repositoryForTask(ctx, task)
	if err != nil {
		return nil, err
	}

	step, err := r.store.GetReviewStepByPrefix(ctx, taskID, stepID)
	if err != nil {
		return nil, err
	}
	if step.TourID != tourID {
		return nil, store.ErrNotFound
	}

	var raw string
	switch step.Kind {
	case "commit":
		if !gitpkg.CommitExists(ctx, repo, step.CommitSHA) {
			return nil, fmt.Errorf("commit %s no longer exists (history was rewritten)", step.CommitSHA)
		}
		raw, err = gitpkg.ShowCommit(ctx, repo, step.CommitSHA)
	case "dirty":
		raw, err = gitpkg.DiffWorktree(ctx, repo)
	case "chapter":
		tour, tourErr := r.store.GetReviewTour(ctx, tourID)
		if tourErr != nil {
			return nil, tourErr
		}
		head := tour.HeadSHA
		if head == "" {
			head = "HEAD"
		}
		raw, err = gitpkg.DiffRange(ctx, repo, tour.BaseSHA, head)
		if err != nil {
			break
		}
		members, memberErr := r.store.ListReviewChapterHunks(ctx, step.ID)
		if memberErr != nil {
			return nil, memberErr
		}
		return filterChapterDiff(gitpkg.ParseUnifiedDiff(raw), members), nil
	case "note":
		var files []string
		if jsonErr := json.Unmarshal([]byte(step.Files), &files); jsonErr != nil {
			return nil, jsonErr
		}
		tour, tourErr := r.store.GetReviewTour(ctx, tourID)
		if tourErr != nil {
			return nil, tourErr
		}
		raw, err = gitpkg.DiffFiles(ctx, repo, tour.BaseSHA, files)
	default:
		return nil, fmt.Errorf("unknown step kind %q", step.Kind)
	}
	if err != nil {
		return nil, err
	}
	return gitpkg.ParseUnifiedDiff(raw), nil
}

func filterChapterDiff(files []gitpkg.FileDiff, members []store.ReviewChapterHunk) []gitpkg.FileDiff {
	byPath := make(map[string]gitpkg.FileDiff, len(files))
	for _, file := range files {
		byPath[file.NewPath] = file
		byPath[file.OldPath] = file
	}
	out := make([]gitpkg.FileDiff, 0)
	indexes := map[string]int{}
	for _, member := range members {
		file, ok := byPath[member.FilePath]
		if !ok {
			continue
		}
		for _, hunk := range file.Hunks {
			if hunk.Anchor != member.HunkAnchor {
				continue
			}
			idx, exists := indexes[member.FilePath]
			if !exists {
				file.Hunks = []gitpkg.Hunk{}
				out = append(out, file)
				idx = len(out) - 1
				indexes[member.FilePath] = idx
			}
			out[idx].Hunks = append(out[idx].Hunks, hunk)
			break
		}
	}
	if out == nil {
		return []gitpkg.FileDiff{}
	}
	return out
}

// ReviewBadgeState is the review summary attached to a task card.
type ReviewBadgeState struct {
	TourID     string `json:"tour_id"`
	Name       string `json:"name"`
	Unreviewed int    `json:"unreviewed"`
	Ready      bool   `json:"ready"`
}

// ReviewBadgeStates returns review badge data keyed by task ID. A tour is ready
// only while it has visible unreviewed work.
func (r *ReviewService) ReviewBadgeStates(ctx context.Context) (map[string]ReviewBadgeState, error) {
	tours, err := r.store.ListReviewTours(ctx)
	if err != nil {
		return nil, err
	}
	states := make(map[string]ReviewBadgeState, len(tours))
	seenTasks := make(map[string]bool, len(tours))
	for _, listedTour := range tours {
		if seenTasks[listedTour.TaskID] {
			continue
		}
		seenTasks[listedTour.TaskID] = true
		taskTours, err := r.store.ListReviewToursByTask(ctx, listedTour.TaskID)
		if err != nil {
			return nil, err
		}
		state := ReviewBadgeState{}
		for _, tour := range taskTours {
			if tour.Status != "ready" {
				continue
			}
			unreviewed, err := r.unreviewedCount(ctx, tour.ID)
			if err != nil {
				return nil, err
			}
			state.Unreviewed += unreviewed
			ready := unreviewed > 0
			if state.TourID == "" || (ready && !state.Ready) {
				state.TourID = tour.ID
				state.Name = tour.Name
			}
			state.Ready = state.Ready || ready
		}
		states[listedTour.TaskID] = state
	}
	return states, nil
}

func (r *ReviewService) unreviewedCount(ctx context.Context, tourID string) (int, error) {
	return unreviewedTourCount(ctx, r.store, tourID)
}

// unreviewedTourCount is how many of a tour's visible steps are not yet
// reviewed.
func unreviewedTourCount(ctx context.Context, db *store.Store, tourID string) (int, error) {
	steps, err := db.ListReviewSteps(ctx, tourID)
	if err != nil {
		return 0, err
	}
	tour, err := db.GetReviewTour(ctx, tourID)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, step := range reviewableSteps(ctx, db, steps, tour.LastReviewedSHA != "") {
		if step.ReviewedAt == nil && step.OrphanedAt == nil {
			count++
		}
	}
	return count, nil
}

// The kinds of review queue entry: a ready tour, or a review loop's brief
// with no ready tour to carry it (review_brief_queue.go).
const (
	ReviewQueueTour  = "tour"
	ReviewQueueBrief = "brief"
)

// ReviewQueueItem is one entry in the "needs your review" queue: a tour
// (TourID), or a review loop's brief (LoopID, BriefID; no TourID). A tour
// that carries a brief names it too.
type ReviewQueueItem struct {
	Kind       string `json:"kind"`
	TourID     string `json:"tour_id"`
	TaskID     string `json:"task_id"`
	Name       string `json:"name"`
	Title      string `json:"title"`
	Status     string `json:"status"`
	Summary    string `json:"summary"`
	Unreviewed int    `json:"unreviewed"`
	UpdatedAt  string `json:"updated_at"`
	ReadyAt    string `json:"ready_at"`
	ActivityAt string `json:"activity_at"`
	PassID     string `json:"pass_id"`
	HeadSHA    string `json:"head_sha"`
	// The brief: its loop, revision and pull requests, how many of its
	// items still need the operator, and whether the briefer found
	// nothing that needs them.
	BriefID       string `json:"brief_id,omitempty"`
	LoopID        string `json:"loop_id,omitempty"`
	LoopState     string `json:"loop_state,omitempty"`
	Revision      int    `json:"revision,omitempty"`
	PRs           []int  `json:"prs,omitempty"`
	BriefCount    int    `json:"brief_count"`
	NothingNeeded bool   `json:"nothing_needed,omitempty"`
	// How the brief's items stand (LEG-778, briefQueueState): with no
	// outcome (BriefNeed), asked and answered by the agent (BriefAnswered),
	// asked with no answer yet (BriefWaiting), acknowledged or flagged
	// (BriefSettled); resolved items count in none. BriefTop is the most
	// severe of those that need the operator, BriefAskedAt when the newest
	// question still unanswered was asked (RFC 3339).
	BriefNeed     int             `json:"brief_need"`
	BriefAnswered int             `json:"brief_answered"`
	BriefWaiting  int             `json:"brief_waiting"`
	BriefSettled  int             `json:"brief_settled"`
	BriefTop      *ReviewQueueTop `json:"brief_top,omitempty"`
	BriefAskedAt  string          `json:"brief_asked_at,omitempty"`
	// AgentState is what the loop's author agent is doing (a brief entry
	// of an agent author's loop): its running session's activity, "" when
	// none runs.
	AgentState string `json:"agent_state,omitempty"`
	// Held says the loop's human gate waits on the brief, so Remove leaves
	// the entry in the queue.
	Held bool `json:"held"`
}

// ReviewQueueTop is the most severe brief item that needs the operator.
type ReviewQueueTop struct {
	Severity string `json:"severity"`
	Title    string `json:"title"`
}

// QueueCount is the number of review queue entries that need the
// operator (ReviewQueueNeeds), the rail's Review badge: an entry waiting on
// the agent, or needing nothing, is not counted (LEG-778). Reconciliation
// is an explicit command.
func (r *ReviewService) QueueCount(ctx context.Context) (int, error) {
	items, err := r.Queue(ctx)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, item := range items {
		if ReviewQueueGroup(item) == ReviewQueueNeeds {
			count++
		}
	}
	return count, nil
}

// Queue lists explicitly ready tours with unreviewed work, and the review
// loops' briefs no such tour carries.
func (r *ReviewService) Queue(ctx context.Context) ([]ReviewQueueItem, error) {
	tours, err := r.queueByStatus(ctx, "ready")
	if err != nil {
		return nil, err
	}
	briefs, err := r.briefQueue(ctx, tours)
	if err != nil {
		return nil, err
	}
	items := append(tours, briefs...)
	SortReviewQueue(items)
	return items, nil
}

// CapturingQueue lists incomplete tours for explicit diagnostic views.
func (r *ReviewService) CapturingQueue(ctx context.Context) ([]ReviewQueueItem, error) {
	return r.queueByStatus(ctx, "capturing")
}

func (r *ReviewService) queueByStatus(ctx context.Context, status string) ([]ReviewQueueItem, error) {
	tours, err := r.store.ListReviewTours(ctx)
	if err != nil {
		return nil, err
	}
	var items []ReviewQueueItem
	for _, tour := range tours {
		unreviewed, err := r.unreviewedCount(ctx, tour.ID)
		if err != nil {
			return nil, err
		}
		if tour.Status != status || unreviewed == 0 {
			continue
		}
		title := tour.TaskID
		if task, err := r.store.GetTask(ctx, tour.TaskID); err == nil {
			title = task.Title
		}
		activityAt := tour.UpdatedAt
		if tour.Status == "ready" && tour.ReadyAt != nil && *tour.ReadyAt != "" {
			activityAt = *tour.ReadyAt
		}
		passID, headSHA := "", tour.HeadSHA
		if pass, passErr := r.store.GetActiveReviewPass(ctx, tour.ID); passErr == nil {
			passID, headSHA = pass.ID, pass.HeadSHA
		} else if passErr != store.ErrNotFound {
			return nil, passErr
		}
		items = append(items, ReviewQueueItem{
			Kind: ReviewQueueTour, TourID: tour.ID, TaskID: tour.TaskID, Name: tour.Name,
			Title: title, Status: tour.Status, Summary: tour.Summary, Unreviewed: unreviewed,
			UpdatedAt: tour.UpdatedAt, ReadyAt: strValue(tour.ReadyAt), ActivityAt: activityAt, PassID: passID, HeadSHA: headSHA,
		})
	}
	sort.Slice(items, func(i, j int) bool {
		return items[i].ActivityAt > items[j].ActivityAt
	})
	return items, nil
}

// ErrAgentOffline is returned by AskQuestion when the task has no live agent
// session. The question is still stored (undelivered) so it isn't lost.
var ErrAgentOffline = fmt.Errorf("agent session is not running; question saved but not delivered")

// ErrInvalidLineSelection indicates that selected browser lines no longer
// identify a valid contiguous range in the current step diff.
var ErrInvalidLineSelection = errors.New("invalid review line selection")

// ReviewQuestion is a reviewer message with optional source context.
type ReviewQuestion struct {
	Text      string               `json:"text"`
	Selection *ReviewLineSelection `json:"selection,omitempty"`
}

// ReviewLineSelection identifies a contiguous range by canonical diff identity.
type ReviewLineSelection struct {
	FilePath   string `json:"file_path"`
	HunkAnchor string `json:"hunk_anchor"`
	Start      int    `json:"start"`
	End        int    `json:"end"`
}

// AskQuestion stores a reviewer question on a step and delivers it into the
// task's agent pane (solo agent, or the conductor for swarm tasks — the
// conductor authored the packet and can relay to workers itself).
func (r *ReviewService) AskQuestion(ctx context.Context, tourID, stepID string, question ReviewQuestion) error {
	if err := r.Sync(ctx, tourID); err != nil {
		return err
	}
	tour, err := r.store.GetReviewTour(ctx, tourID)
	if err != nil {
		return err
	}
	taskID := tour.TaskID
	step, err := r.store.GetReviewStepByPrefix(ctx, taskID, stepID)
	if err != nil {
		return err
	}
	if step.TourID != tourID {
		return store.ErrNotFound
	}

	body := question.Text
	if question.Selection != nil {
		excerpt, err := r.reviewSelectionExcerpt(ctx, tourID, step.ID, *question.Selection)
		if err != nil {
			return err
		}
		body += "\n\n" + excerpt
	}

	line := fmt.Sprintf(
		"[legato review] Question on step %s (%q): %s — Reply in Markdown through this safe stdin command:\n\nlegato review answer %s --file - <<'LEGATO_ANSWER'\n<your Markdown answer>\nLEGATO_ANSWER\n\nThe quoted heredoc delimiter prevents shell interpretation. Use fenced code blocks where useful.",
		step.ID, step.Title, body, step.ID)

	message, err := r.store.InsertReviewMessage(ctx, store.ReviewMessage{
		TaskID: taskID, TourID: tourID, StepID: step.ID, Kind: "question", Author: "user", Body: body,
	}, false)
	if err != nil {
		return err
	}
	_, delivered, err := r.interactions.Enqueue(ctx, "review", tourID, "", step.ID, "question", line, taskID)
	if err != nil {
		return err
	}
	if delivered {
		if err := r.store.MarkReviewMessageDelivered(ctx, message.ID); err != nil {
			return err
		}
	}
	r.publish(tourID, step.ID, "question")
	if !delivered {
		return ErrAgentOffline
	}
	return nil
}

func (r *ReviewService) reviewSelectionExcerpt(ctx context.Context, tourID, stepID string, selection ReviewLineSelection) (string, error) {
	files, err := r.StepDiff(ctx, tourID, stepID)
	if err != nil {
		return "", err
	}
	for _, file := range files {
		if selection.FilePath != file.NewPath && selection.FilePath != file.OldPath {
			continue
		}
		for _, hunk := range file.Hunks {
			if selection.HunkAnchor != hunk.Anchor {
				continue
			}
			if selection.Start < 0 || selection.End < selection.Start || selection.End >= len(hunk.Lines) {
				return "", fmt.Errorf("%w: line range is outside the selected hunk", ErrInvalidLineSelection)
			}
			var excerpt strings.Builder
			fmt.Fprintf(&excerpt, "**Selected lines from `%s` (`%s`):**\n\n```diff\n", selection.FilePath, hunk.Header)
			for _, line := range hunk.Lines[selection.Start : selection.End+1] {
				marker := " "
				lineNo := line.NewNo
				if line.Kind == gitpkg.LineAdded {
					marker = "+"
				} else if line.Kind == gitpkg.LineDeleted {
					marker = "-"
					lineNo = line.OldNo
				}
				fmt.Fprintf(&excerpt, "%s%d %s\n", marker, lineNo, line.Text)
			}
			excerpt.WriteString("```")
			return excerpt.String(), nil
		}
	}
	return "", fmt.Errorf("%w: file or hunk no longer matches the step diff", ErrInvalidLineSelection)
}

// Answer records an agent's reply to a reviewer question. stepID may be an
// ID prefix (as printed in the delivered question line).
func (r *ReviewService) Answer(ctx context.Context, tourID, stepID, text string) error {
	return r.AnswerFrom(ctx, tourID, stepID, text, "")
}

// AnswerFrom answers the latest question on a step. The answer is Markdown,
// and an image file it names is shown with it: imageDir is the folder a
// relative path is taken from, and empty is the working directory.
func (r *ReviewService) AnswerFrom(ctx context.Context, tourID, stepID, text, imageDir string) error {
	if !utf8.ValidString(text) {
		return fmt.Errorf("review answer must be valid UTF-8 text")
	}
	if strings.TrimSpace(text) == "" {
		return fmt.Errorf("review answer must not be blank")
	}
	if err := r.Sync(ctx, tourID); err != nil {
		return err
	}
	tour, err := r.store.GetReviewTour(ctx, tourID)
	if err != nil {
		return err
	}
	taskID := tour.TaskID
	step, err := r.store.GetReviewStepByPrefix(ctx, taskID, stepID)
	if err != nil {
		return err
	}
	if step.TourID != tourID {
		return store.ErrNotFound
	}
	images, added, err := r.keepMarkdownImages(tourID, "answer", text, imageDir)
	if err != nil {
		return err
	}
	if _, err := r.store.ReplaceLatestReviewAnswer(ctx, store.ReviewMessage{
		TaskID: taskID, TourID: tourID, StepID: step.ID, Kind: "answer", Author: "agent", Body: text, Images: images,
	}); err != nil {
		r.images.discard(tourID, added)
		if errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("review step has no question to answer: %w", err)
		}
		return err
	}
	r.publish(tourID, step.ID, "answer")
	return nil
}

// SetReviewed toggles the per-step reviewed mark.
func (r *ReviewService) SetReviewed(ctx context.Context, tourID, stepID string, reviewed bool) error {
	if err := r.Sync(ctx, tourID); err != nil {
		return err
	}
	tour, err := r.store.GetReviewTour(ctx, tourID)
	if err != nil {
		return err
	}
	taskID := tour.TaskID
	step, err := r.store.GetReviewStepByPrefix(ctx, taskID, stepID)
	if err != nil {
		return err
	}
	if step.TourID != tourID {
		return store.ErrNotFound
	}
	_, err = r.store.UpdateReviewStep(ctx, step.ID, func(st *store.ReviewStep) {
		if reviewed {
			now := time.Now().UTC().Format("2006-01-02 15:04:05")
			st.ReviewedAt = &now
		} else {
			st.ReviewedAt = nil
		}
	})
	if err != nil {
		return err
	}
	r.publish(tourID, step.ID, "reviewed")
	return nil
}

// extractSubtaskTrailer strips a "Legato-Subtask: <id>" trailer line from a
// commit body, returning the sub-task ID and the remaining narration.
func extractSubtaskTrailer(body string) (subtaskID, narration string) {
	var kept []string
	for _, line := range strings.Split(body, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, subtaskTrailerPrefix) {
			subtaskID = strings.TrimSpace(strings.TrimPrefix(trimmed, subtaskTrailerPrefix))
			continue
		}
		kept = append(kept, line)
	}
	return subtaskID, strings.TrimSpace(strings.Join(kept, "\n"))
}

// generateReviewStepID returns a 13-char id ("rs-" + 10 hex chars).
func generateReviewStepID() string {
	return generateReviewID("rs-")
}

func generateReviewHunkNoteID() string {
	return generateReviewID("rhn-")
}

func generateReviewID(prefix string) string {
	b := make([]byte, 5)
	_, _ = rand.Read(b)
	return prefix + hex.EncodeToString(b)
}

// dirtyFingerprint identifies the current uncommitted state, including index
// and worktree metadata that may not alter the rendered patch.
func dirtyFingerprint(status, diff string) string {
	sum := sha256.Sum256([]byte(status + "\x00" + diff))
	return hex.EncodeToString(sum[:])
}

func (r *ReviewService) publish(tourID, stepID, kind string) {
	if r.bus == nil {
		return
	}
	tour, err := r.store.GetReviewTour(context.Background(), tourID)
	if err != nil {
		return
	}
	r.publishEvent(tourID, tour.TaskID, stepID, kind)
}

func (r *ReviewService) publishDeleted(tourID, taskID string) {
	if r.bus != nil {
		r.publishEvent(tourID, taskID, "", "deleted")
	}
}

func (r *ReviewService) publishEvent(tourID, taskID, stepID, kind string) {
	if r.bus == nil {
		return
	}
	r.bus.Publish(events.Event{
		Type:    events.EventReviewChanged,
		Payload: events.ReviewChangedPayload{TaskID: taskID, TourID: tourID, StepID: stepID, Kind: kind},
		At:      time.Now(),
	})
}
