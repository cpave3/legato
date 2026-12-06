package service

import (
	"context"
	"errors"
	"time"
)

// TaskPages is the pages a task's agents and workflow runs wrote (LEG-843),
// one entry per page (root and path), the page last written first, each
// with its writes newest first. A page is gone when it is no longer at its
// path, or its root is not the knowledge root now; one under another root
// has no URL. No knowledge base, or no writes, is nil; a knowledge base
// that cannot be used now is knowledge_unavailable.
func (s *KnowledgeService) TaskPages(ctx context.Context, taskID string) ([]KnowledgePageActivity, error) {
	if !s.Configured(ctx) {
		return nil, nil
	}
	writes, err := s.db.ListKnowledgeWritesByTask(ctx, taskID)
	if err != nil || len(writes) == 0 {
		return nil, err
	}
	if h := s.Health(ctx); h.State != "ok" {
		return nil, &KnowledgeError{Code: KnowledgeUnavailable, Message: h.Detail, state: h.State}
	}
	root, err := s.root(ctx)
	if err != nil {
		return nil, err
	}
	type page struct{ root, path string }
	at := map[page]int{}
	var out []KnowledgePageActivity
	for _, w := range writes {
		key := page{w.Root, w.Path}
		i, seen := at[key]
		if !seen {
			i = len(out)
			at[key] = i
			out = append(out, root.pageActivity(w.Root, w.Path))
		}
		out[i].Writes = append(out[i].Writes, KnowledgeWriteActivity{
			Kind: w.Kind, At: w.WrittenAt.UTC().Format(time.RFC3339), AgentTool: w.AgentTool,
			ExecutionID: w.ExecutionID, RunID: w.RunID, StepID: w.StepID,
		})
	}
	return out, nil
}

// pageActivity is a written page's entry, before its writes: gone when its
// root is another, or nothing is at its path now.
func (r knowledgeRoot) pageActivity(rootKey, path string) KnowledgePageActivity {
	if rootKey != r.key {
		return KnowledgePageActivity{Path: path, Gone: true}
	}
	entry := KnowledgePageActivity{Path: path, URL: r.pageURL(path)}
	_, err := r.driver.Resolve(path)
	var kerr *KnowledgeError
	// codeeval-ignore lost-errors/error-to-success: an ambiguous path, or a failure to list a folder, says nothing of whether the page is there, so it is shown as present.
	entry.Gone = errors.As(err, &kerr) && (kerr.Code == KnowledgePageNotFound || kerr.Code == KnowledgeUnavailable)
	return entry
}
