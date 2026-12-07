package store

import (
	"context"
	"sort"
)

// RunAgentFact is what an agent that worked in a workflow run was observed
// running: the facts a trial's observed variant is read from (LEG-918).
type RunAgentFact struct {
	ExecutionID string `db:"id"`
	AgentKind   string `db:"agent_kind"`
	// LaunchTier is the tier it was launched at ("" for the base launch
	// arguments), nil when not recorded (an execution from before LEG-908).
	LaunchTier *string `db:"launch_tier"`
	// Paths are the run's step paths it worked: the attempt it was started
	// for and those its usage was attributed to.
	Paths []string `db:"-"`
	// Models are the models its requests named, sorted; none before any
	// usage was captured.
	Models []string `db:"-"`
	// Account and Profile are its usage spans' first non-empty ones.
	Account string `db:"-"`
	Profile string `db:"-"`
	// UnderVariant: an attempt of the run started it under the run's
	// variant (AttemptSpawnVariant), a reuse step's respawn included.
	UnderVariant bool `db:"-"`
}

// RunAgentFacts are the agents that worked in a run, by start: those
// started for its steps and those its steps' usage was attributed to (a
// kept agent another step reused).
func (s *Store) RunAgentFacts(ctx context.Context, runID string) ([]RunAgentFact, error) {
	var facts []RunAgentFact
	if err := s.db.SelectContext(ctx, &facts, `SELECT id, agent_kind, launch_tier FROM executions
		WHERE workflow_run_id = ? OR id IN (SELECT execution_id FROM usage_spans WHERE run_id = ?)
		ORDER BY started_at, id`, runID, runID); err != nil {
		return nil, err
	}
	for i := range facts {
		f := &facts[i]
		if err := s.db.SelectContext(ctx, &f.Paths, `SELECT path FROM workflow_step_attempts WHERE run_id = ? AND (
				id = (SELECT workflow_attempt_id FROM executions WHERE id = ?)
				OR id IN (SELECT attempt_id FROM usage_spans WHERE execution_id = ?))
			GROUP BY path ORDER BY MIN(started_at), path`, runID, f.ExecutionID, f.ExecutionID); err != nil {
			return nil, err
		}
		if err := s.db.SelectContext(ctx, &f.Models, `SELECT model FROM usage_events WHERE execution_id = ? AND model <> ''
			UNION SELECT r.model FROM usage_rollups r JOIN usage_spans sp ON sp.id = r.span_id WHERE sp.execution_id = ? AND r.model <> ''`,
			f.ExecutionID, f.ExecutionID); err != nil {
			return nil, err
		}
		sort.Strings(f.Models)
		var named struct {
			Account string `db:"account"`
			Profile string `db:"profile"`
		}
		if err := s.db.GetContext(ctx, &named, `SELECT
			COALESCE((SELECT account FROM usage_spans WHERE execution_id = ? AND account <> '' ORDER BY started_ms, id LIMIT 1), '') AS account,
			COALESCE((SELECT profile FROM usage_spans WHERE execution_id = ? AND profile <> '' ORDER BY started_ms, id LIMIT 1), '') AS profile`,
			f.ExecutionID, f.ExecutionID); err != nil {
			return nil, err
		}
		f.Account, f.Profile = named.Account, named.Profile
		var under int
		if err := s.db.GetContext(ctx, &under, `SELECT COUNT(*) FROM workflow_step_attempts WHERE run_id = ? AND spawn = ? AND (
				id = (SELECT workflow_attempt_id FROM executions WHERE id = ?)
				OR id IN (SELECT attempt_id FROM usage_spans WHERE execution_id = ?))`,
			runID, AttemptSpawnVariant, f.ExecutionID, f.ExecutionID); err != nil {
			return nil, err
		}
		f.UnderVariant = under > 0
	}
	return facts, nil
}
