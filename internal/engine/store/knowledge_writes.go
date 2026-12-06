package store

import (
	"context"
	"fmt"
	"time"
)

// ListKnowledgeWritesByTask is every write Legato made to a page for a task
// (an agent's, or a workflow step's whose run is related to it), newest
// first.
func (s *Store) ListKnowledgeWritesByTask(ctx context.Context, taskID string) ([]KnowledgeWrite, error) {
	var rows []struct {
		Root        string `db:"root"`
		Path        string `db:"path"`
		Kind        string `db:"kind"`
		HashBefore  string `db:"hash_before"`
		HashAfter   string `db:"hash_after"`
		InstanceID  string `db:"instance_id"`
		TaskID      string `db:"task_id"`
		ExecutionID string `db:"execution_id"`
		AgentTool   string `db:"agent_tool"`
		RunID       string `db:"run_id"`
		StepID      string `db:"step_id"`
		Repo        string `db:"repo"`
		WrittenAt   string `db:"written_at"`
	}
	if err := s.db.SelectContext(ctx, &rows, `
		SELECT root, path, kind, hash_before, hash_after, instance_id, task_id,
			execution_id, agent_tool, run_id, step_id, repo, written_at
		FROM knowledge_writes WHERE task_id = ?
		ORDER BY written_at DESC, id DESC`, taskID); err != nil {
		return nil, err
	}
	out := make([]KnowledgeWrite, 0, len(rows))
	for _, r := range rows {
		at, err := time.Parse(time.RFC3339, r.WrittenAt)
		if err != nil {
			return nil, fmt.Errorf("knowledge write to %s: written_at: %w", r.Path, err)
		}
		out = append(out, KnowledgeWrite{
			Root: r.Root, Path: r.Path, Kind: r.Kind, HashBefore: r.HashBefore, HashAfter: r.HashAfter,
			InstanceID: r.InstanceID, TaskID: r.TaskID, ExecutionID: r.ExecutionID, AgentTool: r.AgentTool,
			RunID: r.RunID, StepID: r.StepID, Repo: r.Repo, WrittenAt: at,
		})
	}
	return out, nil
}
