package service

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"

	"github.com/cpave3/legato/internal/engine/store"
)

// knowledge.write (LEG-845; workflowengine.KnowledgeWriteStepType): a page
// created, appended to or replaced without an agent. A retried attempt of
// the same run and step never refuses or repeats its own write: what it
// wrote is found on the page itself (legato.created_by or updated_by and
// the body, or the append's marker). See docs/ai/workflows.md § Knowledge
// steps.
const KnowledgeWriteStepType = "knowledge.write"

// The modes of knowledge.write.
const (
	knowledgeWriteCreate  = "create"
	knowledgeWriteAppend  = "append"
	knowledgeWriteReplace = "replace"
)

// KnowledgeWriter is what knowledge.write needs of the knowledge base;
// *KnowledgeService is one.
type KnowledgeWriter interface {
	Create(ctx context.Context, actor KnowledgeActor, in CreatePage) (WrittenPage, error)
	Edit(ctx context.Context, actor KnowledgeActor, in EditPage) (WrittenPage, error)
	Append(ctx context.Context, actor KnowledgeActor, in AppendPage) (WrittenPage, error)
	Read(ctx context.Context, path string) (KnowledgePageView, error)
	URLFor(ctx context.Context, path string) string
}

// knowledgeWriteRuns reads a run's file outputs, for body_path, and the
// related task, for the repository a page with no folder goes under;
// *store.Store is one.
type knowledgeWriteRuns interface {
	planPublishRuns
	GetTask(ctx context.Context, id string) (*store.Task, error)
}

// KnowledgeWriteExecutor is knowledge.write.
type KnowledgeWriteExecutor struct {
	knowledge KnowledgeWriter
	runs      knowledgeWriteRuns
	changed   func(taskID string)
}

// NewKnowledgeWriteExecutor makes knowledge.write over the knowledge base;
// with none, its steps fail knowledge_off. runs reads a run's file outputs
// and its related task.
func NewKnowledgeWriteExecutor(knowledge KnowledgeWriter, runs knowledgeWriteRuns) *KnowledgeWriteExecutor {
	return &KnowledgeWriteExecutor{knowledge: knowledge, runs: runs}
}

// SetChanged is told of the related task of each write that lands, so
// running Legatos refresh its pages (the agent tools' knowledge_changed);
// a retry that finds its own write tells nothing.
func (e *KnowledgeWriteExecutor) SetChanged(changed func(taskID string)) { e.changed = changed }

func (e *KnowledgeWriteExecutor) Type() string { return KnowledgeWriteStepType }

// Cancel has nothing to undo: a page written stays written.
func (e *KnowledgeWriteExecutor) Cancel(context.Context, store.WorkflowStepAttempt) error { return nil }

// knowledgeWriteInput is a knowledge.write step's with, checked against
// its mode.
type knowledgeWriteInput struct {
	mode, title, path, folder, body, bodyPath, version string
	// tags is nil when not given: a replace then keeps the page's.
	tags *[]string
}

// knowledgeWriteInvalid is invalid_input naming the input at fault.
func knowledgeWriteInvalid(format string, args ...any) error {
	return knowledgeErr(KnowledgeInvalidInput, fmt.Sprintf(format, args...))
}

// knowledgeWriteInputOf reads and checks a step's with. An input counts as
// given when it is present and not empty.
func knowledgeWriteInputOf(with map[string]any) (knowledgeWriteInput, error) {
	var in knowledgeWriteInput
	for name, into := range map[string]*string{
		"mode": &in.mode, "title": &in.title, "path": &in.path, "folder": &in.folder,
		"body": &in.body, "body_path": &in.bodyPath, "version": &in.version,
	} {
		value, err := workflowString(with, name, false)
		if err != nil {
			return in, knowledgeWriteInvalid("with %s must be text", name)
		}
		*into = value
	}
	if raw, given := with["tags"]; given && raw != nil && raw != "" {
		tags, err := knowledgeStepTags(raw)
		if err != nil {
			return in, err
		}
		if tags == nil {
			tags = []string{}
		}
		in.tags = &tags
	}
	in.mode = strings.TrimSpace(in.mode)
	if in.mode == "" {
		in.mode = knowledgeWriteCreate
	}
	if (in.body == "") == (in.bodyPath == "") {
		return in, knowledgeWriteInvalid("with body or body_path: give exactly one")
	}
	return in, in.checkMode()
}

// checkMode refuses the inputs the mode does not take, and those it needs
// that are missing.
func (in knowledgeWriteInput) checkMode() error {
	switch in.mode {
	case knowledgeWriteCreate:
		switch {
		case in.version != "":
			return knowledgeWriteInvalid("with version is for replace only")
		case in.title == "" && in.path == "":
			return knowledgeWriteInvalid("with title or path: create needs one")
		case in.folder != "" && in.path != "":
			return knowledgeWriteInvalid("with folder is for create with title, not with path: put the folder in path")
		}
		return nil
	case knowledgeWriteAppend, knowledgeWriteReplace:
		switch {
		case in.path == "":
			return knowledgeWriteInvalid("with path: %s needs the page's path", in.mode)
		case in.title != "":
			return knowledgeWriteInvalid("with title is for create only")
		case in.folder != "":
			return knowledgeWriteInvalid("with folder is for create only")
		case in.mode == knowledgeWriteAppend && in.tags != nil:
			return knowledgeWriteInvalid("with tags is for create and replace, not append")
		case in.mode == knowledgeWriteAppend && in.version != "":
			return knowledgeWriteInvalid("with version is for replace only")
		case in.mode == knowledgeWriteReplace && in.version == "":
			return knowledgeWriteInvalid("with version: replace needs the version the page was read at")
		}
		return nil
	}
	return knowledgeWriteInvalid("with mode must be create, append or replace, not %q", in.mode)
}

func (e *KnowledgeWriteExecutor) Start(ctx context.Context, step ResolvedWorkflowStep) (WorkflowExecutionResult, error) {
	in, err := knowledgeWriteInputOf(step.With)
	if err != nil {
		return WorkflowExecutionResult{}, knowledgeStepFailure(err)
	}
	if in.bodyPath != "" {
		if in.body, err = e.bodyFile(ctx, step.RunID, in.bodyPath); err != nil {
			return WorkflowExecutionResult{}, err
		}
	}
	if e.knowledge == nil {
		return WorkflowExecutionResult{}, knowledgeStepFailure(knowledgeNotGiven)
	}
	actor, err := e.actor(ctx, step)
	if err != nil {
		return WorkflowExecutionResult{}, err
	}
	var written WrittenPage
	var replayed bool
	switch in.mode {
	case knowledgeWriteCreate:
		written, replayed, err = e.create(ctx, actor, in)
	case knowledgeWriteReplace:
		written, replayed, err = e.replace(ctx, actor, in)
	default:
		written, replayed, err = e.append(ctx, actor, in)
	}
	if err != nil {
		return WorkflowExecutionResult{}, knowledgeStepFailure(err)
	}
	if !replayed && e.changed != nil && actor.RelatedTask != "" {
		e.changed(actor.RelatedTask)
	}
	return WorkflowExecutionResult{Status: "succeeded", Outputs: map[string]any{
		"path": written.Path, "version": written.Version, "url": written.URL,
	}}, nil
}

// bodyFile reads body_path, which must be one of the run's file outputs,
// up to the page size limit and a byte more: a larger file is
// page_too_large.
func (e *KnowledgeWriteExecutor) bodyFile(ctx context.Context, runID, bodyPath string) (string, error) {
	if e.runs == nil {
		return "", errors.New("knowledge.write needs the run's file outputs, which this Legato was not given")
	}
	_, artifact, err := managedRunOutput(ctx, e.runs, runID, bodyPath)
	if errors.Is(err, errNotManagedOutput) {
		return "", knowledgeStepFailure(knowledgeErr(KnowledgeInvalidInput, err.Error()))
	}
	if err != nil {
		return "", err
	}
	file, err := os.Open(artifact.ManagedPath)
	if err != nil {
		return "", fmt.Errorf("with body_path: %w", err)
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, knowledgeMaxBytes+1))
	if err != nil {
		return "", fmt.Errorf("with body_path: %w", err)
	}
	if len(data) > knowledgeMaxBytes {
		return "", knowledgeStepRefused(KnowledgePageTooLarge, fmt.Sprintf("with body_path is over %d bytes, the page size limit", knowledgeMaxBytes))
	}
	return string(data), nil
}

// actor is the step as a writer: its run, its path, the run's related task
// and that task's repository as owner/name.
func (e *KnowledgeWriteExecutor) actor(ctx context.Context, step ResolvedWorkflowStep) (KnowledgeActor, error) {
	actor := KnowledgeActor{Run: step.RunID, Step: step.StepID, RelatedTask: step.RelatedTaskID}
	if step.RelatedTaskID == "" || e.runs == nil {
		return actor, nil
	}
	task, err := e.runs.GetTask(ctx, step.RelatedTaskID)
	if errors.Is(err, store.ErrNotFound) {
		return actor, nil
	}
	if err != nil {
		return actor, fmt.Errorf("the run's related task: %w", err)
	}
	// codeeval-ignore lost-errors/error-to-success: a code context that cannot be read names no repository, and the page goes under general/, as for a task with none.
	code, _ := store.ParseCodeContext(task.CodeContext)
	if code != nil {
		actor.Repo = knowledgeRepoOf(code.Repo)
	}
	return actor, nil
}

// knowledgeRepoOf is a code context's repository as owner/name: as it is
// when it is that, else read as a remote (a URL, or host/owner/name);
// "" when neither gives two safe segments.
func knowledgeRepoOf(repo string) string {
	repo = strings.TrimSpace(repo)
	if SafeKnowledgeRepo(repo) {
		return repo
	}
	owner, name, ok := ParseRepoRemote(repo)
	if !ok {
		owner, name, ok = ParseRepoRemote("https://" + repo)
	}
	if ok && SafeKnowledgeRepo(owner+"/"+name) {
		return owner + "/" + name
	}
	return ""
}

// create makes the page. A page already there is this step's own write
// when its created_by names this run and step and its body is the same:
// the step then succeeds with it, replayed.
func (e *KnowledgeWriteExecutor) create(ctx context.Context, actor KnowledgeActor, in knowledgeWriteInput) (WrittenPage, bool, error) {
	page := CreatePage{Title: in.title, Body: in.body, Folder: in.folder}
	if in.tags != nil {
		page.Tags = *in.tags
	}
	if in.path != "" {
		page.Name = path.Base(in.path)
		if dir := path.Dir(in.path); dir != "." {
			page.Folder = dir
		}
	}
	written, err := e.knowledge.Create(ctx, actor, page)
	var kerr *KnowledgeError
	if !errors.As(err, &kerr) || kerr.Code != KnowledgePageExists {
		return written, false, err
	}
	written, err = e.ownWrite(ctx, actor, kerr.Path, "created_by", in.body, err)
	return written, true, err
}

// replace rewrites the page's body at the version given. A page that has
// moved on is this step's own write when its updated_by names this run and
// step and its body is the same: the step then succeeds with it, replayed.
func (e *KnowledgeWriteExecutor) replace(ctx context.Context, actor KnowledgeActor, in knowledgeWriteInput) (WrittenPage, bool, error) {
	written, err := e.knowledge.Edit(ctx, actor, EditPage{
		Path: in.path, Version: in.version, Body: in.body, Tags: in.tags, Kind: knowledgeWriteReplace,
	})
	var kerr *KnowledgeError
	if !errors.As(err, &kerr) || kerr.Code != KnowledgeVersionConflict {
		return written, false, err
	}
	written, err = e.ownWrite(ctx, actor, cmp.Or(kerr.Path, in.path), "updated_by", in.body, err)
	return written, true, err
}

// ownWrite is the page at pagePath when its legato block (created_by or
// updated_by) names this run and step and its body is the same as body;
// else refused, the write's own failure.
func (e *KnowledgeWriteExecutor) ownWrite(ctx context.Context, actor KnowledgeActor, pagePath, block, body string, refused error) (WrittenPage, error) {
	page, err := e.knowledge.Read(ctx, pagePath)
	if err != nil {
		return WrittenPage{}, refused
	}
	legato, _ := page.Frontmatter["legato"].(map[string]any)
	by, _ := legato[block].(map[string]any)
	if by["run"] != actor.Run || by["step"] != actor.Step || !sameKnowledgeBody(page.Body, body) {
		return WrittenPage{}, refused
	}
	return e.written(ctx, page), nil
}

// append adds the body as a section whose heading ends in this run and
// step's marker, unless the marker is on the page already: the append
// landed, and the step succeeds with the page as it is, replayed.
func (e *KnowledgeWriteExecutor) append(ctx context.Context, actor KnowledgeActor, in knowledgeWriteInput) (WrittenPage, bool, error) {
	page, err := e.knowledge.Read(ctx, in.path)
	if err != nil {
		return WrittenPage{}, false, err
	}
	marker := knowledgeAppendMarker(actor)
	if strings.Contains(page.Body, marker) {
		return e.written(ctx, page), true, nil
	}
	written, err := e.knowledge.Append(ctx, actor, AppendPage{Path: page.Path, Text: in.body, Marker: marker})
	return written, false, err
}

// knowledgeAppendMarker ends the heading of a section knowledge.write
// appends: hidden in Obsidian's reading view, and found again by a retry.
func knowledgeAppendMarker(actor KnowledgeActor) string {
	return "<!-- legato:run=" + actor.Run + " step=" + actor.Step + " -->"
}

func (e *KnowledgeWriteExecutor) written(ctx context.Context, page KnowledgePageView) WrittenPage {
	return WrittenPage{Path: page.Path, Version: page.Version, URL: e.knowledge.URLFor(ctx, page.Path)}
}

// sameKnowledgeBody compares a page's body with a step's: CRLF as LF, and
// trailing newlines left out.
func sameKnowledgeBody(page, body string) bool {
	norm := func(s string) string { return strings.TrimRight(strings.ReplaceAll(s, "\r\n", "\n"), "\n") }
	return norm(page) == norm(body)
}

// The process's knowledge service is what knowledge.write writes through.
var _ KnowledgeWriter = (*KnowledgeService)(nil)
