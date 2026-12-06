package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/cpave3/legato/internal/engine/store"
)

// The knowledge base's workflow steps (LEG-844; workflowengine's
// KnowledgeReadStepType and KnowledgeSearchStepType): a page read into a
// run, and a search of the pages. They are registered on every workflow
// service; whether a knowledge base is set is asked when a step runs.
const (
	KnowledgeReadStepType   = "knowledge.read"
	KnowledgeSearchStepType = "knowledge.search"
)

// knowledgeStepError is the code of a failure that is not a
// *KnowledgeError, such as the index failing to answer.
const knowledgeStepError = "knowledge_error"

// knowledge.search's limits: the default, and the most it may ask for.
const (
	knowledgeStepLimit    = 5
	knowledgeStepMaxLimit = 50
)

// KnowledgeReader is what the knowledge steps need of the knowledge base;
// *KnowledgeService is one.
type KnowledgeReader interface {
	Read(ctx context.Context, path string) (KnowledgePageView, error)
	Search(ctx context.Context, q SearchQuery) ([]SearchResult, error)
}

// knowledgeStepFailure is err as a step's failure: a *KnowledgeError keeps
// its code, so on_failure and if: can act on it; anything else is
// knowledge_error.
func knowledgeStepFailure(err error) error {
	var kerr *KnowledgeError
	if errors.As(err, &kerr) {
		return &WorkflowStepError{Code: kerr.Code, Err: err, Message: err.Error()}
	}
	return &WorkflowStepError{Code: knowledgeStepError, Err: err, Message: knowledgeStepError + ": " + err.Error()}
}

// knowledgeStepRefused is a failure of the step's own checks.
func knowledgeStepRefused(code, message string) error {
	return knowledgeStepFailure(knowledgeErr(code, message))
}

// knowledgeNotGiven is how a step fails on a workflow service given no
// knowledge base: as an instance with none set.
var knowledgeNotGiven = knowledgeErr(KnowledgeOff, "no knowledge base is set")

// KnowledgeReadExecutor is knowledge.read.
type KnowledgeReadExecutor struct{ knowledge KnowledgeReader }

// NewKnowledgeReadExecutor makes knowledge.read over the knowledge base;
// with none, its steps fail knowledge_off.
func NewKnowledgeReadExecutor(knowledge KnowledgeReader) *KnowledgeReadExecutor {
	return &KnowledgeReadExecutor{knowledge: knowledge}
}

func (e *KnowledgeReadExecutor) Type() string { return KnowledgeReadStepType }

// Cancel has nothing to undo: the step only reads.
func (e *KnowledgeReadExecutor) Cancel(context.Context, store.WorkflowStepAttempt) error { return nil }

// emptyKnowledgeReadOutputs are an optional step's outputs when there is
// no page.
func emptyKnowledgeReadOutputs() map[string]any {
	return map[string]any{"markdown": "", "title": "", "tags": []string{}, "version": "", "path": ""}
}

func (e *KnowledgeReadExecutor) Start(ctx context.Context, step ResolvedWorkflowStep) (WorkflowExecutionResult, error) {
	path, err := workflowString(step.With, "path", false)
	if err != nil {
		return WorkflowExecutionResult{}, knowledgeStepRefused(KnowledgeInvalidPath, "with path must be a page's path")
	}
	if strings.TrimSpace(path) == "" {
		return WorkflowExecutionResult{}, knowledgeStepRefused(KnowledgeInvalidPath, "with path is empty: name a page under the knowledge root")
	}
	optional, err := workflowBool(step.With, "optional")
	if err != nil {
		return WorkflowExecutionResult{}, knowledgeStepRefused(KnowledgeInvalidInput, "with optional must be true or false")
	}
	if e.knowledge == nil {
		return WorkflowExecutionResult{}, knowledgeStepFailure(knowledgeNotGiven)
	}
	page, err := e.knowledge.Read(ctx, path)
	var kerr *KnowledgeError
	if optional && errors.As(err, &kerr) && kerr.Code == KnowledgePageNotFound {
		return WorkflowExecutionResult{Status: "succeeded", Outputs: emptyKnowledgeReadOutputs()}, nil
	}
	if err != nil {
		return WorkflowExecutionResult{}, knowledgeStepFailure(err)
	}
	tags := page.Tags
	if tags == nil {
		tags = []string{}
	}
	return WorkflowExecutionResult{Status: "succeeded", Outputs: map[string]any{
		"markdown": page.Body, "title": page.Title, "tags": tags, "version": page.Version, "path": page.Path,
	}}, nil
}

// KnowledgeSearchExecutor is knowledge.search.
type KnowledgeSearchExecutor struct{ knowledge KnowledgeReader }

// NewKnowledgeSearchExecutor makes knowledge.search over the knowledge
// base; with none, its steps fail knowledge_off.
func NewKnowledgeSearchExecutor(knowledge KnowledgeReader) *KnowledgeSearchExecutor {
	return &KnowledgeSearchExecutor{knowledge: knowledge}
}

func (e *KnowledgeSearchExecutor) Type() string { return KnowledgeSearchStepType }

// Cancel has nothing to undo: the step only reads.
func (e *KnowledgeSearchExecutor) Cancel(context.Context, store.WorkflowStepAttempt) error {
	return nil
}

// knowledgeSearchOf is a knowledge.search step's with as a search, checked
// as Search would not: the limit is 1 to 50 (5 when empty), and an empty
// query needs a folder or tags.
func knowledgeSearchOf(with map[string]any) (SearchQuery, error) {
	query, err := workflowString(with, "query", false)
	if err != nil {
		return SearchQuery{}, knowledgeErr(KnowledgeInvalidInput, "with query must be text")
	}
	folder, err := workflowString(with, "folder", false)
	if err != nil {
		return SearchQuery{}, knowledgeErr(KnowledgeInvalidInput, "with folder must be text")
	}
	q := SearchQuery{Query: strings.TrimSpace(query), Folder: strings.Trim(folder, "/")}
	if q.Tags, err = knowledgeStepTags(with["tags"]); err != nil {
		return SearchQuery{}, err
	}
	if q.Limit, err = knowledgeStepLimitOf(with["limit"]); err != nil {
		return SearchQuery{}, err
	}
	if q.Query == "" && q.Folder == "" && len(q.Tags) == 0 {
		return SearchQuery{}, knowledgeErr(KnowledgeInvalidInput, "nothing to search by: give a query, a folder or tags")
	}
	return q, nil
}

// knowledgeStepTags is with tags: a list of strings, which an expression
// may give as JSON text.
func knowledgeStepTags(value any) ([]string, error) {
	invalid := knowledgeErr(KnowledgeInvalidInput, "with tags must be a list of strings")
	if text, ok := value.(string); ok {
		if strings.TrimSpace(text) == "" {
			return nil, nil
		}
		if err := json.Unmarshal([]byte(text), &value); err != nil {
			return nil, invalid
		}
	}
	if value == nil {
		return nil, nil
	}
	list, ok := value.([]any)
	if !ok {
		return nil, invalid
	}
	tags := make([]string, 0, len(list))
	for _, item := range list {
		tag, ok := item.(string)
		if !ok {
			return nil, invalid
		}
		if strings.TrimSpace(tag) != "" {
			tags = append(tags, tag)
		}
	}
	return tags, nil
}

// knowledgeStepLimitOf is with limit: 5 when empty, else 1 to 50, which an
// expression may give as text.
func knowledgeStepLimitOf(value any) (int, error) {
	if value == nil {
		return knowledgeStepLimit, nil
	}
	n, err := 0, error(nil)
	if text, ok := value.(string); ok {
		if strings.TrimSpace(text) == "" {
			return knowledgeStepLimit, nil
		}
		n, err = strconv.Atoi(strings.TrimSpace(text))
	} else {
		n, err = workflowInt(value)
	}
	if err != nil || n < 1 || n > knowledgeStepMaxLimit {
		return 0, knowledgeErr(KnowledgeInvalidInput, fmt.Sprintf("with limit must be a whole number from 1 to %d, not %v", knowledgeStepMaxLimit, value))
	}
	return n, nil
}

func (e *KnowledgeSearchExecutor) Start(ctx context.Context, step ResolvedWorkflowStep) (WorkflowExecutionResult, error) {
	q, err := knowledgeSearchOf(step.With)
	if err != nil {
		return WorkflowExecutionResult{}, knowledgeStepFailure(err)
	}
	if e.knowledge == nil {
		return WorkflowExecutionResult{}, knowledgeStepFailure(knowledgeNotGiven)
	}
	results, err := e.knowledge.Search(ctx, q)
	if err != nil {
		return WorkflowExecutionResult{}, knowledgeStepFailure(err)
	}
	if results == nil {
		results = []SearchResult{}
	}
	for i := range results {
		if results[i].Tags == nil {
			results[i].Tags = []string{}
		}
	}
	return WorkflowExecutionResult{Status: "succeeded", Outputs: map[string]any{"results": results, "count": len(results)}}, nil
}
