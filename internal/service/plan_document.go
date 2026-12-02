package service

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/cpave3/legato/internal/engine/store"
)

// Plans as a general document surface (LEG-766): a workflow publishes a
// Markdown file as a revision of a named plan on a task, with or without
// waiting for approval, and a critic's findings become comments on the
// revision they were raised against.

// MaxPlanDocumentBytes is the largest Markdown file a workflow publishes.
const MaxPlanDocumentBytes = 1 << 20

// PlanPublishInput is a Markdown file to publish as a plan's revision.
type PlanPublishInput struct {
	TaskID string
	// Name names the plan on its task: the same name is the same plan.
	Name string
	// Kind is plan, spec, triage or design; empty keeps an existing plan's.
	Kind string
	// Title is the plan's title; empty is the file's first # heading, else
	// the name.
	Title string
	// Approval is none (published, never waits) or required.
	Approval string
	// Path is the Markdown file. Its images are files of its folder,
	// unless ImageDir names another.
	Path string
	// ImageDir is the folder the Markdown's images are files of, when it
	// is not Path's: the folder an output was collected from, since the
	// collector copies the Markdown alone. The bundle rules hold there: no
	// path or link that leads out of it, raster images only.
	ImageDir string
	// ImageRoot, with ImageDir, is the folder Legato chose that must hold
	// where the images' links lead (the producing step's working
	// directory): ImageDir itself may be a link an agent made.
	ImageRoot string
}

// PlanPublished is what Publish did.
type PlanPublished struct {
	View *PlanView
	// Added is false when the file was the latest revision already, so no
	// revision was added.
	Added bool
}

// Publish publishes a Markdown file as the next revision of a task's named
// plan, made by a workflow: Legato's plan messages do not tell an agent of
// its verdicts, the step that published it does. A file whose text is the
// plan's latest revision already, while the plan waits or is published,
// adds no revision.
func (p *PlanService) Publish(ctx context.Context, in PlanPublishInput) (*PlanPublished, error) {
	if _, err := p.store.GetTask(ctx, in.TaskID); err != nil {
		return nil, err
	}
	if strings.TrimSpace(in.Name) == "" {
		return nil, errors.New("a published plan needs a name")
	}
	markdown, err := readPlanDocument(in.Path)
	if err != nil {
		return nil, err
	}
	if unchanged, err := p.publishedAlready(ctx, in, markdown); err != nil || unchanged != nil {
		return unchanged, err
	}
	title := cmp.Or(strings.TrimSpace(in.Title), markdownTitle(markdown), in.Name)
	manifest := PlanManifest{SchemaVersion: 1, Title: title}
	view, err := p.storeRevision(ctx, planDraft{
		taskID: in.TaskID, name: in.Name, manifest: manifest, manifestJSON: `{"schema_version":1}`, markdown: markdown,
		label: filepath.Base(in.Path), imageDir: cmp.Or(in.ImageDir, filepath.Dir(in.Path)), imageRoot: in.ImageRoot, kind: in.Kind, approval: in.Approval,
		source: store.PlanSourceWorkflow,
	})
	if err != nil {
		return nil, err
	}
	return &PlanPublished{View: view, Added: true}, nil
}

// readPlanDocument reads the Markdown file a workflow publishes: an
// absolute path of a regular file of text, not empty, of at most
// MaxPlanDocumentBytes.
//
// The file is opened without following a link in its last part, without
// blocking on a FIFO, and checked on the descriptor: a file someone else
// may control is never swapped for another the host can read.
func readPlanDocument(path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("the plan's file must be an absolute path, not %q", path)
	}
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", fmt.Errorf("the plan's file (a link is not followed): %w", err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return "", fmt.Errorf("the plan's file %s is not a regular file", path)
	}
	raw, err := io.ReadAll(io.LimitReader(file, MaxPlanDocumentBytes+1))
	if err != nil {
		return "", fmt.Errorf("the plan's file: %w", err)
	}
	if len(raw) > MaxPlanDocumentBytes {
		return "", fmt.Errorf("the plan's file %s is larger than %d bytes", path, MaxPlanDocumentBytes)
	}
	if !utf8.Valid(raw) {
		return "", fmt.Errorf("the plan's file %s is not text", path)
	}
	if strings.TrimSpace(string(raw)) == "" {
		return "", fmt.Errorf("the plan's file %s is empty", path)
	}
	return string(raw), nil
}

// publishedAlready is the plan as it is when markdown is its latest
// revision already, it waits or is published, and the input changes
// neither its kind nor its approval; nil when a revision is to be added.
func (p *PlanService) publishedAlready(ctx context.Context, in PlanPublishInput, markdown string) (*PlanPublished, error) {
	existing, err := p.store.GetPlanByTaskName(ctx, in.TaskID, in.Name)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	same := (existing.Status == "proposed" || existing.Status == store.PlanStatusPublished) &&
		cmp.Or(in.Approval, existing.Approval) == existing.Approval && cmp.Or(in.Kind, existing.Kind) == existing.Kind
	if !same {
		return nil, nil
	}
	latest, err := p.store.GetPlanRevision(ctx, existing.ID, existing.LatestRevision)
	if err != nil || latest.Markdown != markdown {
		return nil, nil
	}
	view, err := p.Plan(ctx, existing.ID)
	if err != nil {
		return nil, err
	}
	return &PlanPublished{View: view}, nil
}

// PlanCriticFinding is one of a critic's findings, as a refinement keeps
// it.
type PlanCriticFinding struct {
	ID       string
	Severity string
	Title    string
	Detail   string
	Quote    string
}

// PlanFindingOpen is the resolution of a finding no answer took.
const PlanFindingOpen = "open"

// criticContext is how much text a critic's comment keeps on either side
// of its quote, in bytes.
const criticContext = 40

// AddCriticFindings puts a critic's findings on a revision of a plan as
// comments: each anchored to the first place its quote is in that
// revision, else general. origin names where they came from (a
// refinement), and round its round; a finding stored already is left as
// it is. It returns how many it added.
func (p *PlanService) AddCriticFindings(ctx context.Context, planID string, revisionNumber int, origin string, round int, findings []PlanCriticFinding) (int, error) {
	plan, err := p.store.GetPlan(ctx, planID)
	if err != nil {
		return 0, err
	}
	revision, err := p.store.GetPlanRevision(ctx, planID, revisionNumber)
	if err != nil {
		return 0, err
	}
	comments := make([]store.PlanComment, 0, len(findings))
	for _, finding := range findings {
		body := strings.TrimSpace(finding.Detail)
		if body == "" {
			body = finding.Title
		}
		comment := store.PlanComment{ID: randomPlanID("pc-"), PlanID: planID, RevisionID: revision.ID, Body: body,
			Severity: finding.Severity, Title: finding.Title, Detail: finding.Detail, FindingID: finding.ID,
			Origin: origin, Round: round, Resolution: PlanFindingOpen}
		anchorQuote(&comment, revision.Markdown, finding.Quote)
		comments = append(comments, comment)
	}
	added, err := p.store.InsertCriticComments(ctx, comments)
	if err != nil {
		return 0, err
	}
	if added > 0 {
		p.publish(*plan, revision.ID, "critic")
	}
	return added, nil
}

// anchorQuote anchors a comment to the first exact match of quote in
// markdown, with some text on either side; a quote not found leaves it
// general. There is no fuzzy match, so an anchor is never wrong.
func anchorQuote(comment *store.PlanComment, markdown, quote string) {
	if strings.TrimSpace(quote) == "" {
		return
	}
	start := strings.Index(markdown, quote)
	if start < 0 {
		return
	}
	end := start + len(quote)
	comment.SelectionStart, comment.SelectionEnd, comment.SelectedText = &start, &end, quote
	before := max(0, start-criticContext)
	for before < start && !utf8.RuneStart(markdown[before]) {
		before++
	}
	after := min(len(markdown), end+criticContext)
	for after > end && after < len(markdown) && !utf8.RuneStart(markdown[after]) {
		after--
	}
	comment.Prefix, comment.Suffix = markdown[before:start], markdown[end:after]
}

// ResolveCriticFinding records how the author resolved a critic's finding:
// edited, out_of_scope, or another word a refinement uses, with the text
// that shows it.
func (p *PlanService) ResolveCriticFinding(ctx context.Context, planID, origin string, round int, findingID, resolution, quote string) error {
	plan, err := p.store.GetPlan(ctx, planID)
	if err != nil {
		return err
	}
	if err := p.store.ResolveCriticComment(ctx, planID, origin, round, findingID, resolution, quote); err != nil {
		return err
	}
	p.publish(*plan, "", "critic_resolved")
	return nil
}
