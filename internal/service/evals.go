package service

import (
	"context"
	"errors"
	"fmt"

	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// ErrEvalNotFound is an eval no evals folder has.
var ErrEvalNotFound = errors.New("eval not found")

// EvalServiceOptions are what the eval service reads, each on every call
// so a changed file or configuration is seen at once.
type EvalServiceOptions struct {
	// WorkflowFolders are the workflows folders in increasing precedence
	// (workflowengine.Folders); the evals folders are beside them.
	WorkflowFolders func(context.Context) []workflowengine.Folder
	// Workflows are the definitions an eval may name, built-ins included.
	Workflows func(context.Context) []*workflowengine.Definition
	// Checks are the checks that need what the engine does not know: tiers
	// and profiles (LEG-918), a judge tool's capability (LEG-931), the
	// usage rules a meter_ceiling is compared with.
	Checks []workflowengine.EvalCheck
	// SkillScriptHash gives a skill_check script's content hash for its
	// scorer's digest (LEG-929).
	SkillScriptHash func(skill, script string) (string, error)
}

// EvalService loads the eval files against the workflow definitions. It
// keeps nothing: each call reads the folders again.
type EvalService struct {
	opts EvalServiceOptions
}

// NewEvalService makes an eval service.
func NewEvalService(opts EvalServiceOptions) *EvalService {
	return &EvalService{opts: opts}
}

// Folders are the evals folders, in increasing precedence.
func (s *EvalService) Folders(ctx context.Context) []workflowengine.Folder {
	if s.opts.WorkflowFolders == nil {
		return nil
	}
	return workflowengine.EvalFolders(s.opts.WorkflowFolders(ctx))
}

func (s *EvalService) load(ctx context.Context) workflowengine.EvalLoad {
	load := workflowengine.EvalLoad{Folders: s.Folders(ctx), Checks: s.opts.Checks, SkillScriptHash: s.opts.SkillScriptHash}
	if s.opts.Workflows != nil {
		load.Workflows = s.opts.Workflows(ctx)
	}
	return load
}

// List loads every eval, valid or not, by name.
// With no eval file in any folder it reads no workflow: the run hooks and
// the sweep list the evals often, and most Legatos have none.
func (s *EvalService) List(ctx context.Context) []workflowengine.LoadedEval {
	if !workflowengine.HasEvalFiles(s.Folders(ctx)) {
		return []workflowengine.LoadedEval{}
	}
	return workflowengine.LoadEvals(s.load(ctx))
}

// Get loads the eval of that name, valid or not; ErrEvalNotFound when no
// folder has it.
func (s *EvalService) Get(ctx context.Context, name string) (workflowengine.LoadedEval, error) {
	for _, loaded := range s.List(ctx) {
		if loaded.Name == name {
			return loaded, nil
		}
	}
	return workflowengine.LoadedEval{}, fmt.Errorf("%w: %s", ErrEvalNotFound, name)
}

// CheckFile loads one eval file wherever it is, as it would load in its
// folder, without comparing it with the evals beside it.
func (s *EvalService) CheckFile(ctx context.Context, path string) workflowengine.LoadedEval {
	return workflowengine.LoadEvalFile(s.load(ctx), path)
}

// EvalSummary is an eval as a list shows it: the Evals tab and legato
// eval list.
type EvalSummary struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	Folder  string `json:"folder,omitempty"`
	Valid   bool   `json:"valid"`
	Kind    string `json:"kind,omitempty"`
	Mode    string `json:"mode,omitempty"`
	Subject struct {
		Workflow string `json:"workflow,omitempty"`
		Step     string `json:"step,omitempty"`
		// Inline is a pure eval's subject of its own steps.
		Inline bool `json:"inline,omitempty"`
	} `json:"subject"`
	Variants []string `json:"variants,omitempty"`
	Tags     []string `json:"tags,omitempty"`
	Scorers  int      `json:"scorers"`
	Cases    int      `json:"cases,omitempty"`
	// Schedule is a pure eval's schedule in words.
	Schedule string                      `json:"schedule,omitempty"`
	Digest   string                      `json:"digest,omitempty"`
	Errors   []workflowengine.Diagnostic `json:"errors"`
	Warnings []workflowengine.Diagnostic `json:"warnings"`
	Shadows  []string                    `json:"shadows,omitempty"`
}

// SummarizeEval is a loaded eval as a list shows it.
func SummarizeEval(loaded workflowengine.LoadedEval) EvalSummary {
	out := EvalSummary{Name: loaded.Name, Path: loaded.Path, Folder: loaded.Folder, Valid: loaded.Valid, Digest: loaded.Digest, Shadows: loaded.Shadows,
		Errors: nonNilDiagnostics(loaded.Errors()), Warnings: nonNilDiagnostics(loaded.Warnings())}
	e := loaded.Eval
	if e == nil {
		return out
	}
	out.Kind, out.Mode, out.Tags = e.Kind, e.Mode, e.Tags
	out.Subject.Workflow, out.Subject.Step, out.Subject.Inline = e.Subject.Workflow, e.Subject.Step, e.Subject.Inline()
	for _, v := range e.Variants {
		out.Variants = append(out.Variants, v.Name)
	}
	out.Scorers, out.Cases = len(e.Scorers), len(e.Cases)
	if e.Schedule != nil && e.Kind == workflowengine.EvalPure && loaded.Valid {
		out.Schedule = e.Schedule.Describe()
	}
	return out
}

func nonNilDiagnostics(diagnostics []workflowengine.Diagnostic) []workflowengine.Diagnostic {
	if diagnostics == nil {
		return []workflowengine.Diagnostic{}
	}
	return diagnostics
}
