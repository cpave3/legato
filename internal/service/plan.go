package service

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/planvalidate"
	"github.com/cpave3/legato/internal/engine/store"
)

type PlanService struct {
	store        *store.Store
	tmux         TmuxManager
	bus          *events.Bus
	interactions *ArtifactInteractionService
	images       documentImages
}

func NewPlanService(s *store.Store, tmux TmuxManager, bus *events.Bus) *PlanService {
	return &PlanService{store: s, tmux: tmux, bus: bus, interactions: NewArtifactInteractionService(s, tmux),
		images: documentImages{route: PlanImageRoute}}
}

// SetImageDir names the folder Legato keeps its copies of plans' image
// files in. Without one, a plan that names an image file is turned down.
func (p *PlanService) SetImageDir(dir string) {
	p.images.root = dir
}

// RemoveOrphanImages removes the kept image files that nothing names any
// more: those of a plan that is gone, and those no revision or answer of a
// plan names. Nothing calls for it at the moment a task and its plans go, so
// a server runs it when it starts.
func (p *PlanService) RemoveOrphanImages(ctx context.Context) error {
	if p.images.root == "" {
		return nil
	}
	named, err := p.store.ListPlanImageSets(ctx)
	if err != nil {
		return err
	}
	return p.images.sweep(named)
}

// OpenImage opens Legato's copy of an image a plan shows, by the folder and
// file its address names. It answers store.ErrNotFound for anything that is
// not such a copy.
func (p *PlanService) OpenImage(folder, file string) (*AgentUIImageFile, error) {
	return p.images.open(folder, file)
}

// PlanImageProblems says what is wrong with the image files a plan's
// Markdown names, for a bundle in bundleDir. It stores nothing, so a plan
// can be checked before it is submitted.
func PlanImageProblems(markdown []byte, bundleDir string) []planvalidate.Diagnostic {
	_, problems := findMarkdownImages(string(markdown), planBundleImage(bundleDir, bundleDir))
	return problems
}

// planBundleImage resolves an image a plan's Markdown names to a file of
// its bundle. A plan shows only files of its own bundle, so that the bundle
// is whole by itself. root is the folder that must hold where the image's
// links lead: the bundle itself, or a folder above it that Legato chose
// (an output's working directory), since a link at the bundle's own place
// would otherwise move the whole bundle somewhere else.
func planBundleImage(bundleDir, root string) func(destination string) (string, error) {
	outside := errors.New("a plan's image must be a file inside the plan bundle, named by a relative path such as assets/board.png")
	return func(destination string) (string, error) {
		if filepath.IsAbs(destination) {
			return "", outside
		}
		named := filepath.Join(bundleDir, filepath.FromSlash(destination))
		if !pathWithin(bundleDir, named) {
			return "", outside
		}
		// Where links lead counts, not where they lie.
		resolved, err := filepath.EvalSymlinks(named)
		// codeeval-ignore lost-errors/error-to-success: a path that does not resolve has no link to follow (a missing file, or a dangling link whose target is missing too); reading it reports it missing
		if err != nil {
			return named, nil
		}
		trusted, err := filepath.EvalSymlinks(root)
		if err != nil || !pathWithin(trusted, resolved) {
			return "", outside
		}
		return resolved, nil
	}
}

// SetAgentService wires the agent service for Chimera-aware delivery of
// plan question interactions to Chimera agents via the HTTP API.
func (p *PlanService) SetAgentService(a AgentService) {
	p.interactions.SetAgentService(a)
}

type PlanOption struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

type PlanQuestionSpec struct {
	ID                 string       `json:"id"`
	Kind               string       `json:"kind"`
	Prompt             string       `json:"prompt"`
	Rationale          string       `json:"rationale,omitempty"`
	Required           bool         `json:"required,omitempty"`
	Options            []PlanOption `json:"options,omitempty"`
	RecommendedOptions []string     `json:"recommended_options,omitempty"`
}

type PlanManifest struct {
	SchemaVersion int                `json:"schema_version"`
	Title         string             `json:"title"`
	Summary       string             `json:"summary,omitempty"`
	Questions     []PlanQuestionSpec `json:"questions,omitempty"`
}

type PlanView struct {
	Plan     store.Plan         `json:"plan"`
	Revision store.PlanRevision `json:"revision"`
	// Images is the image files the revision's Markdown shows.
	Images []DocumentImage `json:"images,omitempty"`
	// Designs is the designs the revision's design blocks embed, each at
	// the revision pinned when it was submitted (LEG-1051).
	Designs   []PlanDesign             `json:"designs,omitempty"`
	Questions []store.PlanQuestion     `json:"questions"`
	Responses []store.PlanResponse     `json:"responses"`
	Comments  []store.PlanComment      `json:"comments"`
	Messages  []store.PlanMessage      `json:"messages"`
	Origins   []store.PlanReviewOrigin `json:"origins"`
	// MessageImages is the image files each message shows, by message ID.
	MessageImages map[int][]DocumentImage `json:"message_images,omitempty"`
}

type PlanQueueItem struct {
	PlanID             string `json:"plan_id"`
	TaskID             string `json:"task_id"`
	Name               string `json:"name"`
	Title              string `json:"title"`
	Summary            string `json:"summary"`
	Status             string `json:"status"`
	Revision           int    `json:"revision"`
	UnansweredRequired int    `json:"unanswered_required"`
	UpdatedAt          string `json:"updated_at"`
	// Kind is plan, spec, triage or design; Approval required or none.
	Kind     string `json:"kind"`
	Approval string `json:"approval"`
}

type PlanOriginInput struct {
	ReviewPassID   string   `json:"review_pass_id"`
	FindingIDs     []string `json:"finding_ids"`
	ClaimantTaskID string   `json:"claimant_task_id,omitempty"`
	// ExecutionID is the execution of the agent that submits the plan
	// (LEGATO_EXECUTION_ID), recorded on the plan and its revision when
	// Legato knows it; "" outside an agent.
	ExecutionID string `json:"execution_id,omitempty"`
}

func (p *PlanService) Submit(ctx context.Context, taskID, name, bundleDir string) (*PlanView, error) {
	return p.SubmitWithOrigin(ctx, taskID, name, bundleDir, PlanOriginInput{})
}

func (p *PlanService) SubmitWithOrigin(ctx context.Context, taskID, name, bundleDir string, origin PlanOriginInput) (*PlanView, error) {
	return p.SubmitBundle(ctx, taskID, name, bundleDir, origin, PlanSubmitOptions{})
}

// PlanSubmitOptions are what `legato plan submit` may say of a plan beyond
// its bundle.
type PlanSubmitOptions struct {
	// Kind is the plan's kind; empty keeps an existing plan's, else plan.
	Kind string
	// NoApproval publishes the plan: it never waits for the operator. Left
	// false, an existing plan keeps its approval, and a new one needs it.
	NoApproval bool
}

// SubmitBundle submits a plan bundle: a folder with plan.md and, when it
// says more than its title, plan.json; or a Markdown file, whose folder is
// its bundle. Without plan.json the title is the Markdown's first heading.
func (p *PlanService) SubmitBundle(ctx context.Context, taskID, name, bundle string, origin PlanOriginInput, opts PlanSubmitOptions) (*PlanView, error) {
	if _, err := p.store.GetTask(ctx, taskID); err != nil {
		return nil, err
	}
	bundle, err := filepath.Abs(bundle)
	if err != nil {
		return nil, fmt.Errorf("resolve plan bundle: %w", err)
	}
	bundle = filepath.Clean(bundle)
	bundleDir, markdownPath, manifestPath := bundle, filepath.Join(bundle, "plan.md"), filepath.Join(bundle, "plan.json")
	if info, err := os.Stat(bundle); err == nil && info.Mode().IsRegular() {
		bundleDir, markdownPath, manifestPath = filepath.Dir(bundle), bundle, ""
	}
	markdown, err := os.ReadFile(markdownPath)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", filepath.Base(markdownPath), err)
	}
	manifest, manifestBytes, err := readPlanManifest(manifestPath, markdownPath, string(markdown))
	if err != nil {
		return nil, err
	}
	kind, approval := opts.Kind, ""
	if opts.NoApproval {
		approval = store.PlanApprovalNone
	}
	sourcePath := bundleDir
	if manifestPath == "" {
		// A lone file has no bundle that cleanup could remove.
		sourcePath = ""
	}
	return p.storeRevision(ctx, planDraft{
		taskID: taskID, name: name, manifest: manifest, manifestJSON: string(manifestBytes), markdown: string(markdown),
		label: filepath.Base(markdownPath), imageDir: bundleDir, kind: kind, approval: approval,
		sourcePath: sourcePath, origin: origin,
	})
}

// readPlanManifest reads and checks plan.json at path; with none there
// (or no path, for a lone Markdown file) the manifest is the Markdown's
// title alone, which must be there.
func readPlanManifest(path, markdownPath, markdown string) (PlanManifest, []byte, error) {
	var manifest PlanManifest
	var raw []byte
	if path != "" {
		read, err := os.ReadFile(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return manifest, nil, fmt.Errorf("read plan.json: %w", err)
		}
		raw = read
	}
	if raw == nil {
		manifest = PlanManifest{SchemaVersion: 1, Title: markdownTitle(markdown)}
		if manifest.Title == "" {
			return manifest, nil, fmt.Errorf("%s has no # heading to title the plan, and there is no plan.json beside it", filepath.Base(markdownPath))
		}
		raw, _ = json.Marshal(manifest)
	} else {
		decoder := json.NewDecoder(strings.NewReader(string(raw)))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&manifest); err != nil {
			return manifest, nil, fmt.Errorf("decode plan.json: %w", err)
		}
	}
	return manifest, raw, validatePlanManifest(manifest, markdown)
}

// planDraft is a revision about to be stored, however it came.
type planDraft struct {
	taskID, name string
	manifest     PlanManifest
	manifestJSON string
	markdown     string
	// label names the Markdown in an error, such as plan.md.
	label string
	// imageDir is the folder the Markdown's images are files of, and
	// imageRoot, when set, the folder their links must lead into: by
	// default imageDir.
	imageDir, imageRoot string
	// kind and approval are the plan's; empty keeps an existing plan's,
	// else plan and required.
	kind, approval string
	source         string
	sourcePath     string
	origin         PlanOriginInput
}

// storeRevision checks a draft's Markdown and stores it as the plan's next
// revision, the plan made when it is the first.
func (p *PlanService) storeRevision(ctx context.Context, draft planDraft) (*PlanView, error) {
	found, err := checkPlanDraft(draft)
	if err != nil {
		return nil, err
	}
	pins, designProblems, err := pinPlanDesigns(ctx, p.store, draft.taskID, []byte(draft.markdown))
	if err != nil {
		return nil, err
	}
	if len(designProblems) != 0 {
		messages := make([]string, 0, len(designProblems))
		for _, problem := range designProblems {
			messages = append(messages, planvalidate.FormatDiagnostic(draft.label, problem))
		}
		return nil, fmt.Errorf("validate %s:\n%s", draft.label, strings.Join(messages, "\n"))
	}
	next, err := p.nextRevision(ctx, draft)
	if err != nil {
		return nil, err
	}
	taskID, name, planID, revisionNumber := draft.taskID, draft.name, next.planID, next.number
	kind, approval, status := next.kind, next.approval, next.status
	// Copied last: everything else about the submission is known to be good.
	keptImages, addedImages, err := p.images.keep(planID, found)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", draft.label, err)
	}
	revisionID := randomPlanID("pr-")
	questions := make([]store.PlanQuestion, 0, len(draft.manifest.Questions))
	for _, spec := range draft.manifest.Questions {
		options, _ := json.Marshal(spec.Options)
		recommended, _ := json.Marshal(spec.RecommendedOptions)
		questions = append(questions, store.PlanQuestion{
			ID: randomPlanID("pq-"), PlanID: planID, RevisionID: revisionID,
			Key: spec.ID, Kind: spec.Kind, Prompt: spec.Prompt, Rationale: spec.Rationale,
			Required: spec.Required, OptionsJSON: string(options), RecommendedJSON: string(recommended),
		})
	}
	plan := store.Plan{ID: planID, TaskID: taskID, Name: name, Title: draft.manifest.Title,
		Summary: draft.manifest.Summary, Status: status, LatestRevision: revisionNumber, SourceBundlePath: draft.sourcePath,
		Kind: kind, Approval: approval, Source: next.source}
	revision := store.PlanRevision{ID: revisionID, PlanID: planID, Revision: revisionNumber,
		Markdown: draft.markdown, ManifestJSON: draft.manifestJSON, Images: keptImages, Designs: encodePlanDesignPins(pins)}
	origin := draft.origin
	if executionID := p.proposingExecution(ctx, origin.ExecutionID); executionID != nil {
		plan.ExecutionID, revision.ExecutionID = executionID, executionID
	}
	if err := p.store.InsertPlanRevisionWithOrigins(ctx, plan, revision, questions, origin.ReviewPassID, origin.FindingIDs); err != nil {
		p.images.discard(planID, addedImages)
		return nil, err
	}
	if origin.ClaimantTaskID != "" {
		if _, claimErr := p.store.GetArtifactClaim(ctx, "plan", planID); claimErr != nil {
			if !errors.Is(claimErr, store.ErrNotFound) {
				return nil, claimErr
			}
			if _, _, claimErr = p.interactions.Claim(ctx, "plan", planID, origin.ClaimantTaskID); claimErr != nil {
				return nil, claimErr
			}
		}
		// A claim held already, by this claimant or another, stands.
	}
	p.publish(plan, revisionID, PlanSubmittedKind(plan))
	return p.Plan(ctx, planID)
}

// proposingExecution is the execution a submission names, when Legato
// knows it: a name it does not know is not recorded (unknown, never a
// guess).
func (p *PlanService) proposingExecution(ctx context.Context, executionID string) *string {
	executionID = strings.TrimSpace(executionID)
	if executionID == "" {
		return nil
	}
	execution, err := p.store.GetExecution(ctx, executionID)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			log.Printf("plans: reading the proposing execution %s: %v", executionID, err)
		}
		return nil
	}
	return &execution.ID
}

// checkPlanDraft checks a draft's Markdown (its visuals and images), kind
// and approval, and returns the image files it names.
func checkPlanDraft(draft planDraft) ([]markdownImage, error) {
	visualDiagnostics, err := planvalidate.Validate([]byte(draft.markdown), planvalidate.Options{})
	if err != nil {
		return nil, fmt.Errorf("validate %s: %w", draft.label, err)
	}
	if len(visualDiagnostics) != 0 {
		messages := make([]string, 0, len(visualDiagnostics))
		for _, diagnostic := range visualDiagnostics {
			messages = append(messages, planvalidate.FormatDiagnostic(draft.label, diagnostic))
		}
		return nil, fmt.Errorf("validate %s:\n%s", draft.label, strings.Join(messages, "\n"))
	}
	found, imageProblems := findMarkdownImages(draft.markdown, planBundleImage(draft.imageDir, cmp.Or(draft.imageRoot, draft.imageDir)))
	if len(imageProblems) != 0 {
		return nil, fmt.Errorf("validate %s:\n%w", draft.label, imageProblemsError(draft.label, imageProblems))
	}
	if draft.kind != "" && !slices.Contains(store.PlanKinds, draft.kind) {
		return nil, fmt.Errorf("a plan's kind is one of %s, not %q", strings.Join(store.PlanKinds, ", "), draft.kind)
	}
	if draft.approval != "" && draft.approval != store.PlanApprovalRequired && draft.approval != store.PlanApprovalNone {
		return nil, fmt.Errorf("a plan's approval is required or none, not %q", draft.approval)
	}
	return found, nil
}

// planRevisionSlot is where a draft lands: its plan's ID, the revision's
// number, and the plan's kind, approval and status after it.
type planRevisionSlot struct {
	planID                 string
	number                 int
	kind, approval, status string
	// source is who delivers its verdicts: the draft's, else an existing
	// plan's (an author resubmitting a workflow's plan keeps it the
	// workflow's), else agent.
	source string
}

// nextRevision is where a draft lands: a new plan's first revision, or an
// existing plan's next, which keeps its kind and approval unless the draft
// names them.
func (p *PlanService) nextRevision(ctx context.Context, draft planDraft) (planRevisionSlot, error) {
	slot := planRevisionSlot{planID: "pl-" + draft.taskID, number: 1, kind: draft.kind, approval: draft.approval, source: draft.source}
	if draft.name != "" {
		slot.planID += "-" + draft.name
	}
	existing, err := p.store.GetPlanByTaskName(ctx, draft.taskID, draft.name)
	switch {
	case err == nil:
		slot.planID, slot.number = existing.ID, existing.LatestRevision+1
		slot.kind = cmp.Or(slot.kind, existing.Kind)
		slot.approval = cmp.Or(slot.approval, existing.Approval)
		slot.source = cmp.Or(slot.source, existing.Source)
	case !errors.Is(err, store.ErrNotFound):
		return slot, err
	}
	slot.kind = cmp.Or(slot.kind, store.PlanKindPlan)
	slot.approval = cmp.Or(slot.approval, store.PlanApprovalRequired)
	slot.source = cmp.Or(slot.source, store.PlanSourceAgent)
	slot.status = "proposed"
	if slot.approval == store.PlanApprovalNone {
		slot.status = store.PlanStatusPublished
	}
	return slot, nil
}

// PlanSubmittedKind is the PlanChangedPayload kind of a new revision:
// submitted for a plan that waits for the operator, published for one that
// never does, which moves no stage.
func PlanSubmittedKind(plan store.Plan) string {
	if plan.Status == store.PlanStatusPublished {
		return store.PlanStatusPublished
	}
	return "submitted"
}

// markdownTitle is the text of a Markdown document's first # heading
// outside a fenced block, "" when it has none.
func markdownTitle(markdown string) string {
	fence := ""
	for _, line := range strings.Split(markdown, "\n") {
		trimmed := strings.TrimSpace(line)
		if fence != "" {
			if strings.HasPrefix(trimmed, fence) {
				fence = ""
			}
			continue
		}
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			fence = trimmed[:3]
			continue
		}
		if title, ok := strings.CutPrefix(trimmed, "# "); ok {
			if title = strings.TrimSpace(strings.TrimRight(strings.TrimSpace(title), "#")); title != "" {
				return title
			}
		}
	}
	return ""
}

func validatePlanManifest(manifest PlanManifest, markdown string) error {
	if manifest.SchemaVersion != 1 {
		return fmt.Errorf("plan.json schema_version must be 1")
	}
	if strings.TrimSpace(manifest.Title) == "" {
		return fmt.Errorf("plan.json title is required")
	}
	if strings.TrimSpace(markdown) == "" {
		return fmt.Errorf("plan.md must not be empty")
	}
	seen := map[string]bool{}
	for _, question := range manifest.Questions {
		if question.ID == "" || seen[question.ID] {
			return fmt.Errorf("plan question IDs must be non-empty and unique")
		}
		seen[question.ID] = true
		if question.Kind != "single_choice" && question.Kind != "multiple_choice" && question.Kind != "free_text" {
			return fmt.Errorf("question %q has invalid kind %q", question.ID, question.Kind)
		}
		if strings.TrimSpace(question.Prompt) == "" {
			return fmt.Errorf("question %q prompt is required", question.ID)
		}
		if question.Kind == "free_text" {
			if len(question.Options) != 0 || len(question.RecommendedOptions) != 0 {
				return fmt.Errorf("free-text question %q cannot define options", question.ID)
			}
			continue
		}
		if len(question.Options) == 0 {
			return fmt.Errorf("question %q requires options", question.ID)
		}
		optionIDs := map[string]bool{}
		for _, option := range question.Options {
			if option.ID == "" || strings.TrimSpace(option.Label) == "" || optionIDs[option.ID] {
				return fmt.Errorf("question %q option IDs must be unique and labels are required", question.ID)
			}
			optionIDs[option.ID] = true
		}
		for _, recommendation := range question.RecommendedOptions {
			if !optionIDs[recommendation] {
				return fmt.Errorf("question %q recommends unknown option %q", question.ID, recommendation)
			}
		}
		if question.Kind == "single_choice" && len(question.RecommendedOptions) > 1 {
			return fmt.Errorf("single-choice question %q can recommend at most one option", question.ID)
		}
	}
	return nil
}

func (p *PlanService) Resolve(ctx context.Context, taskID, name string) (*store.Plan, error) {
	return p.store.GetPlanByTaskName(ctx, taskID, name)
}

// ResolveForRead finds the plan a read names: the task's plan of that
// name, or with no name the task's unnamed plan, else its latest plan.
// Only reads fall back to the latest plan: a change names its plan.
func (p *PlanService) ResolveForRead(ctx context.Context, taskID, name string) (*store.Plan, error) {
	plan, err := p.store.GetPlanByTaskName(ctx, taskID, name)
	if name != "" || !errors.Is(err, store.ErrNotFound) {
		return plan, err
	}
	plans, err := p.store.ListPlansByTask(ctx, taskID)
	if err != nil {
		return nil, err
	}
	if len(plans) == 0 {
		return nil, store.ErrNotFound
	}
	return &plans[0], nil
}

// TaskPlans lists a task's plans, newest first, whatever their status:
// each in brief, its text read with Plan.
func (p *PlanService) TaskPlans(ctx context.Context, taskID string) ([]PlanQueueItem, error) {
	if _, err := p.store.GetTask(ctx, taskID); err != nil {
		return nil, err
	}
	plans, err := p.store.ListPlansByTask(ctx, taskID)
	if err != nil {
		return nil, err
	}
	out := []PlanQueueItem{}
	for _, plan := range plans {
		item, err := p.queueItem(ctx, plan)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, nil
}

func (p *PlanService) Plan(ctx context.Context, planID string) (*PlanView, error) {
	return p.PlanAt(ctx, planID, 0)
}

// PlanAt is a plan as one of its revisions has it: its Markdown, images,
// questions and answers. 0 is the latest revision. Comments and messages
// are the whole plan's, each naming its revision.
func (p *PlanService) PlanAt(ctx context.Context, planID string, number int) (*PlanView, error) {
	plan, err := p.store.GetPlan(ctx, planID)
	if err != nil {
		return nil, err
	}
	if number <= 0 {
		number = plan.LatestRevision
	}
	revision, err := p.store.GetPlanRevision(ctx, planID, number)
	if err != nil {
		return nil, err
	}
	questions, err := p.store.ListPlanQuestions(ctx, revision.ID)
	if err != nil {
		return nil, err
	}
	responses, err := p.store.ListPlanResponses(ctx, revision.ID)
	if err != nil {
		return nil, err
	}
	comments, err := p.store.ListPlanComments(ctx, planID)
	if err != nil {
		return nil, err
	}
	messages, err := p.store.ListPlanMessages(ctx, planID)
	if err != nil {
		return nil, err
	}
	origins, err := p.store.ListPlanReviewOrigins(ctx, planID)
	if err != nil {
		return nil, err
	}
	if questions == nil {
		questions = []store.PlanQuestion{}
	}
	if responses == nil {
		responses = []store.PlanResponse{}
	}
	if comments == nil {
		comments = []store.PlanComment{}
	}
	if messages == nil {
		messages = []store.PlanMessage{}
	}
	if origins == nil {
		origins = []store.PlanReviewOrigin{}
	}
	designs, err := p.planDesigns(ctx, *revision)
	if err != nil {
		return nil, err
	}
	view := &PlanView{Plan: *plan, Revision: *revision, Questions: questions, Responses: responses, Comments: comments, Messages: messages, Origins: origins,
		Images: p.images.list(planID, revision.Images), Designs: designs}
	for _, message := range messages {
		if images := p.images.list(planID, message.Images); len(images) > 0 {
			if view.MessageImages == nil {
				view.MessageImages = map[int][]DocumentImage{}
			}
			view.MessageImages[message.ID] = images
		}
	}
	return view, nil
}

// listedPlans are the plans the Plans page, the queue and their counts
// list: every one but an eval task's (IsEval).
func (p *PlanService) listedPlans(ctx context.Context) ([]store.Plan, error) {
	plans, err := p.store.ListPlans(ctx)
	if err != nil {
		return nil, err
	}
	marks, err := ReadEvalMarks(ctx, p.store)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(plans, func(plan store.Plan) bool { return marks.IsEval(plan.TaskID) }), nil
}

func (p *PlanService) QueueCount(ctx context.Context) (int, error) {
	plans, err := p.listedPlans(ctx)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, plan := range plans {
		if plan.Status == "proposed" || plan.Status == "changes_requested" {
			count++
		}
	}
	return count, nil
}

func (p *PlanService) Queue(ctx context.Context) ([]PlanQueueItem, error) {
	plans, err := p.listedPlans(ctx)
	if err != nil {
		return nil, err
	}
	var out []PlanQueueItem
	for _, plan := range plans {
		if plan.Status != "proposed" && plan.Status != "changes_requested" {
			continue
		}
		item, err := p.queueItem(ctx, plan)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	if out == nil {
		out = []PlanQueueItem{}
	}
	return out, nil
}

// queueItem is a plan in brief, with its unanswered required questions.
func (p *PlanService) queueItem(ctx context.Context, plan store.Plan) (PlanQueueItem, error) {
	revision, err := p.store.GetPlanRevision(ctx, plan.ID, plan.LatestRevision)
	if err != nil {
		return PlanQueueItem{}, err
	}
	count, err := p.store.CountUnansweredRequiredPlanQuestions(ctx, revision.ID)
	if err != nil {
		return PlanQueueItem{}, err
	}
	return PlanQueueItem{PlanID: plan.ID, TaskID: plan.TaskID, Name: plan.Name,
		Title: plan.Title, Summary: plan.Summary, Status: plan.Status, Revision: plan.LatestRevision,
		UnansweredRequired: count, UpdatedAt: plan.UpdatedAt, Kind: plan.Kind, Approval: plan.Approval}, nil
}

var ErrPlanQuestionsUnanswered = errors.New("required plan questions must be answered before approval")

// ErrPlanCommentReadOnly refuses an edit of a comment the operator did not
// write, such as a critic's finding.
var ErrPlanCommentReadOnly = errors.New("only the operator's own comments can be edited")

type PlanResponseInput struct {
	Values []string `json:"values,omitempty"`
	Text   string   `json:"text,omitempty"`
}

func (p *PlanService) Respond(ctx context.Context, planID, questionKey string, input PlanResponseInput) error {
	view, err := p.Plan(ctx, planID)
	if err != nil {
		return err
	}
	question, err := p.store.GetPlanQuestionByKey(ctx, view.Revision.ID, questionKey)
	if err != nil {
		return err
	}
	if err := validatePlanResponse(*question, input); err != nil {
		return err
	}
	values, _ := json.Marshal(input.Values)
	if err := p.store.UpsertPlanResponse(ctx, store.PlanResponse{ID: randomPlanID("pres-"), PlanID: planID,
		RevisionID: view.Revision.ID, QuestionID: question.ID, ValuesJSON: string(values), Text: input.Text}); err != nil {
		return err
	}
	p.publish(view.Plan, view.Revision.ID, "response")
	return nil
}

func validatePlanResponse(question store.PlanQuestion, input PlanResponseInput) error {
	if question.Kind == "free_text" {
		if strings.TrimSpace(input.Text) == "" {
			return fmt.Errorf("question %q requires text", question.Key)
		}
		return nil
	}
	if len(input.Values) == 0 || (question.Kind == "single_choice" && len(input.Values) != 1) {
		return fmt.Errorf("question %q requires %s selection", question.Key, strings.ReplaceAll(question.Kind, "_", " "))
	}
	var options []PlanOption
	if err := json.Unmarshal([]byte(question.OptionsJSON), &options); err != nil {
		return err
	}
	allowed := map[string]bool{}
	for _, option := range options {
		allowed[option.ID] = true
	}
	for _, value := range input.Values {
		if !allowed[value] {
			return fmt.Errorf("question %q has no option %q", question.Key, value)
		}
	}
	return nil
}

type PlanCommentInput struct {
	Body           string `json:"body"`
	SelectionStart *int   `json:"selection_start,omitempty"`
	SelectionEnd   *int   `json:"selection_end,omitempty"`
	SelectedText   string `json:"selected_text,omitempty"`
	Prefix         string `json:"prefix,omitempty"`
	Suffix         string `json:"suffix,omitempty"`
}

func (p *PlanService) AddComment(ctx context.Context, planID string, input PlanCommentInput) (*store.PlanComment, error) {
	view, err := p.Plan(ctx, planID)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(input.Body) == "" {
		return nil, fmt.Errorf("comment body is required")
	}
	if input.SelectionStart != nil || input.SelectionEnd != nil {
		if input.SelectionStart == nil || input.SelectionEnd == nil || *input.SelectionStart < 0 || *input.SelectionEnd <= *input.SelectionStart || *input.SelectionEnd > len(view.Revision.Markdown) {
			return nil, fmt.Errorf("invalid plan text selection")
		}
		if view.Revision.Markdown[*input.SelectionStart:*input.SelectionEnd] != input.SelectedText {
			return nil, fmt.Errorf("selected text no longer matches plan revision")
		}
	}
	comment := store.PlanComment{ID: randomPlanID("pc-"), PlanID: planID, RevisionID: view.Revision.ID,
		Body: input.Body, SelectionStart: input.SelectionStart, SelectionEnd: input.SelectionEnd,
		SelectedText: input.SelectedText, Prefix: input.Prefix, Suffix: input.Suffix}
	if err := p.store.InsertPlanComment(ctx, comment); err != nil {
		return nil, err
	}
	p.publish(view.Plan, view.Revision.ID, "comment")
	return &comment, nil
}

func (p *PlanService) UpdateComment(ctx context.Context, planID, commentID, body string) (*store.PlanComment, error) {
	body = strings.TrimSpace(body)
	if body == "" {
		return nil, fmt.Errorf("comment body is required")
	}
	view, err := p.Plan(ctx, planID)
	if err != nil {
		return nil, err
	}
	if slices.ContainsFunc(view.Comments, func(c store.PlanComment) bool { return c.ID == commentID && c.AuthorKind != store.PlanCommentOperator }) {
		return nil, ErrPlanCommentReadOnly
	}
	comment, err := p.store.UpdatePlanCommentBody(ctx, planID, commentID, body)
	if err != nil {
		return nil, err
	}
	p.publish(view.Plan, comment.RevisionID, "comment_updated")
	return comment, nil
}

// RequestChanges asks the plan's author to revise it. While a workflow gate
// waits on the plan (LEG-780), the request is that gate's revise: the
// workflow's revise steps tell the author, so the plan does not as well; a
// gate with no revise refuses it.
func (p *PlanService) RequestChanges(ctx context.Context, planID string) error {
	view, err := p.Plan(ctx, planID)
	if err != nil {
		return err
	}
	if view.Plan.Status != "proposed" {
		return fmt.Errorf("plan must be proposed to request changes")
	}
	bound, err := requestChangesWhileBound(ctx, p.store, "plan", planID)
	if err != nil {
		return err
	}
	if err := p.store.SubmitPlanComments(ctx, view.Revision.ID); err != nil {
		return err
	}
	if err := p.store.UpdatePlanStatus(ctx, planID, "changes_requested"); err != nil {
		return err
	}
	if view.Plan.Source != store.PlanSourceWorkflow && !bound {
		_, _, err = p.interactions.Enqueue(ctx, "plan", planID, view.Revision.ID, "", "changes_requested",
			fmt.Sprintf("[legato plan] Changes requested on plan %s. Run `legato plan feedback --json` to read responses and comments, revise the bundle, then resubmit it.", planID), view.Plan.TaskID)
		if err != nil {
			return err
		}
	}
	p.publish(view.Plan, view.Revision.ID, "changes_requested")
	return nil
}

func (p *PlanService) Approve(ctx context.Context, planID string, cleanupAfterImplementation ...bool) error {
	view, err := p.Plan(ctx, planID)
	if err != nil {
		return err
	}
	if view.Plan.Status != "proposed" {
		return fmt.Errorf("plan must be proposed to approve")
	}
	count, err := p.store.CountUnansweredRequiredPlanQuestions(ctx, view.Revision.ID)
	if err != nil {
		return err
	}
	if count > 0 {
		return ErrPlanQuestionsUnanswered
	}
	cleanup := len(cleanupAfterImplementation) > 0 && cleanupAfterImplementation[0]
	if err := p.store.ApprovePlan(ctx, planID, cleanup); err != nil {
		return err
	}
	completeCommand := fmt.Sprintf("legato plan complete --task %s", view.Plan.TaskID)
	if view.Plan.Name != "" {
		completeCommand += fmt.Sprintf(" --name %s", view.Plan.Name)
	}
	message := fmt.Sprintf("[legato plan] Plan %s was approved. You may begin implementation. After successful implementation and verification, run: %s", planID, completeCommand)
	if cleanup {
		message = fmt.Sprintf("[legato plan] Plan %s was approved with cleanup requested. After successful implementation and verification, run: %s", planID, completeCommand)
	}
	if view.Plan.Source != store.PlanSourceWorkflow {
		if _, _, err := p.interactions.Enqueue(ctx, "plan", planID, view.Revision.ID, "", "approved", message, view.Plan.TaskID); err != nil {
			return err
		}
	}
	p.publish(view.Plan, view.Revision.ID, "approved")
	return nil
}

func (p *PlanService) Reject(ctx context.Context, planID string) error {
	view, err := p.Plan(ctx, planID)
	if err != nil {
		return err
	}
	if view.Plan.Status != "proposed" && view.Plan.Status != "changes_requested" {
		return fmt.Errorf("plan cannot be rejected from %s", view.Plan.Status)
	}
	if err := p.store.UpdatePlanStatus(ctx, planID, "rejected"); err != nil {
		return err
	}
	if view.Plan.Source != store.PlanSourceWorkflow {
		if _, _, err := p.interactions.Enqueue(ctx, "plan", planID, view.Revision.ID, "", "rejected",
			fmt.Sprintf("[legato plan] Plan %s was rejected. Do not implement it unless the plan is reopened and later approved.", planID), view.Plan.TaskID); err != nil {
			return err
		}
	}
	p.publish(view.Plan, view.Revision.ID, "rejected")
	return nil
}

// AwaitVerdict puts a plan up for the operator's verdict on its latest
// revision: a workflow gate that names it opens (LEG-780). A published plan,
// or one changes were requested on that no new revision has answered, is
// proposed; any other is left as it is.
func (p *PlanService) AwaitVerdict(ctx context.Context, planID string) error {
	view, err := p.Plan(ctx, planID)
	if err != nil {
		return err
	}
	if view.Plan.Status != store.PlanStatusPublished && view.Plan.Status != "changes_requested" {
		return nil
	}
	if err := p.store.UpdatePlanStatus(ctx, planID, "proposed"); err != nil {
		return err
	}
	p.publish(view.Plan, view.Revision.ID, "proposed")
	return nil
}

func (p *PlanService) Reopen(ctx context.Context, planID string) error {
	view, err := p.Plan(ctx, planID)
	if err != nil {
		return err
	}
	if view.Plan.Status != "rejected" {
		return fmt.Errorf("only rejected plans can be reopened")
	}
	if err := p.store.UpdatePlanStatus(ctx, planID, "proposed"); err != nil {
		return err
	}
	p.publish(view.Plan, view.Revision.ID, "reopened")
	return nil
}

func (p *PlanService) Revisions(ctx context.Context, planID string) ([]store.PlanRevision, error) {
	return p.store.ListPlanRevisions(ctx, planID)
}

type PlanCompletionResult struct {
	PlanID           string `json:"plan_id"`
	Status           string `json:"status"`
	CleanedUp        bool   `json:"cleaned_up"`
	AlreadyCompleted bool   `json:"already_completed"`
}

func (p *PlanService) Complete(ctx context.Context, planID string) (*PlanCompletionResult, error) {
	view, err := p.Plan(ctx, planID)
	if err != nil {
		return nil, err
	}
	if view.Plan.Status == "completed" {
		return &PlanCompletionResult{PlanID: planID, Status: "completed", CleanedUp: view.Plan.CleanupAfterImplementation, AlreadyCompleted: true}, nil
	}
	if view.Plan.Status != "approved" {
		return nil, fmt.Errorf("plan must be approved to complete")
	}
	cleaned := false
	if view.Plan.CleanupAfterImplementation && view.Plan.SourceBundlePath != "" {
		if err := validatePlanBundleForCleanup(view.Plan.SourceBundlePath); err != nil {
			return nil, err
		}
		if err := os.RemoveAll(view.Plan.SourceBundlePath); err != nil {
			return nil, fmt.Errorf("remove plan bundle %q: %w", view.Plan.SourceBundlePath, err)
		}
		cleaned = true
	}
	if err := p.store.CompletePlan(ctx, planID); err != nil {
		if cleaned {
			return nil, fmt.Errorf("plan files were removed but completion could not be recorded: %w", err)
		}
		return nil, err
	}
	p.publish(view.Plan, view.Revision.ID, "completed")
	return &PlanCompletionResult{PlanID: planID, Status: "completed", CleanedUp: cleaned}, nil
}

func validatePlanBundleForCleanup(path string) error {
	path = filepath.Clean(path)
	if path == "" || path == "." || path == string(filepath.Separator) {
		return fmt.Errorf("unsafe plan bundle path %q", path)
	}
	if filepath.Base(path) == "plans" && filepath.Base(filepath.Dir(path)) == ".legato" {
		return fmt.Errorf("refusing to remove plans root %q", path)
	}
	if _, err := os.Stat(filepath.Join(path, ".git")); err == nil {
		return fmt.Errorf("refusing to remove repository root %q", path)
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("validate repository marker in %q: %w", path, err)
	}
	for _, marker := range []string{"plan.md", "plan.json"} {
		info, err := os.Stat(filepath.Join(path, marker))
		if marker == "plan.json" && errors.Is(err, os.ErrNotExist) {
			// plan.json is optional (LEG-766): plan.md marks the bundle.
			continue
		}
		if err != nil {
			return fmt.Errorf("validate plan bundle %q: %s: %w", path, marker, err)
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("validate plan bundle %q: %s is not a regular file", path, marker)
		}
	}
	return nil
}

func (p *PlanService) Withdraw(ctx context.Context, planID string) error {
	view, err := p.Plan(ctx, planID)
	if err != nil {
		return err
	}
	if view.Plan.Status == "approved" || view.Plan.Status == "completed" {
		return fmt.Errorf("%s plans cannot be withdrawn", view.Plan.Status)
	}
	if err := p.store.DeletePlan(ctx, planID); err != nil {
		return err
	}
	p.images.remove(planID)
	p.publish(view.Plan, view.Revision.ID, "withdrawn")
	return nil
}

func (p *PlanService) AskQuestion(ctx context.Context, planID, text string) (string, error) {
	view, err := p.Plan(ctx, planID)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(text) == "" {
		return "", fmt.Errorf("question text is required")
	}
	threadID := randomPlanID("pt-")
	line := fmt.Sprintf("[legato plan] Question on plan %s: %s — reply by running: legato plan answer %s %q (or --file <path> for Markdown, which can show an image file beside it)", planID, text, threadID, "<your answer>")
	message, err := p.store.InsertPlanMessage(ctx, store.PlanMessage{PlanID: planID, RevisionID: view.Revision.ID,
		ThreadID: threadID, Kind: "question", Author: "user", Body: text}, false)
	if err != nil {
		return "", err
	}
	_, delivered, err := p.interactions.Enqueue(ctx, "plan", planID, view.Revision.ID, threadID, "question", line, view.Plan.TaskID)
	if err != nil {
		return "", err
	}
	if delivered {
		if err := p.store.MarkPlanMessageDelivered(ctx, message.ID); err != nil {
			return "", err
		}
	}
	p.publish(view.Plan, view.Revision.ID, "question")
	if !delivered {
		return threadID, ErrAgentOffline
	}
	return threadID, nil
}

func (p *PlanService) Answer(ctx context.Context, planID, threadID, text string) error {
	return p.AnswerFrom(ctx, planID, threadID, text, "")
}

// AnswerFrom answers a question about a plan. The answer is Markdown, and
// an image file it names is shown with it: imageDir is the folder a relative
// path is taken from, and empty is the working directory.
func (p *PlanService) AnswerFrom(ctx context.Context, planID, threadID, text, imageDir string) error {
	view, err := p.Plan(ctx, planID)
	if err != nil {
		return err
	}
	if strings.TrimSpace(text) == "" {
		return fmt.Errorf("answer text is required")
	}
	found, problems := findMarkdownImages(text, reviewImage(imageDir))
	if len(problems) != 0 {
		return imageProblemsError("answer", problems)
	}
	images, added, err := p.images.keep(planID, found)
	if err != nil {
		return fmt.Errorf("answer: %w", err)
	}
	if _, err := p.store.InsertPlanMessage(ctx, store.PlanMessage{PlanID: planID, RevisionID: view.Revision.ID,
		ThreadID: threadID, Kind: "answer", Author: "agent", Body: text, Images: images}, true); err != nil {
		p.images.discard(planID, added)
		return err
	}
	p.publish(view.Plan, view.Revision.ID, "answer")
	return nil
}

func (p *PlanService) Claim(ctx context.Context, planID, claimantTaskID string) (*store.ArtifactClaim, *store.ArtifactClaim, error) {
	if _, err := p.store.GetPlan(ctx, planID); err != nil {
		return nil, nil, err
	}
	return p.interactions.Claim(ctx, "plan", planID, claimantTaskID)
}

func (p *PlanService) Inbox(ctx context.Context, claimantTaskID string, acknowledge bool) ([]store.ArtifactInteraction, error) {
	return p.interactions.Inbox(ctx, claimantTaskID, acknowledge)
}

func (p *PlanService) StartInteractionDelivery(ctx context.Context, interval time.Duration) func() {
	return p.interactions.Start(ctx, interval)
}

func (p *PlanService) publish(plan store.Plan, revisionID, kind string) {
	if p.bus == nil {
		return
	}
	p.bus.Publish(events.Event{Type: events.EventPlanChanged, Payload: events.PlanChangedPayload{
		PlanID: plan.ID, TaskID: plan.TaskID, RevisionID: revisionID, Kind: kind,
	}})
}

func randomPlanID(prefix string) string {
	bytes := make([]byte, 5)
	_, _ = rand.Read(bytes)
	return prefix + hex.EncodeToString(bytes)
}
