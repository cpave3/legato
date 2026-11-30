package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"
)

// What an agent was doing for its task, as usage is reported.
const (
	UsageRoleAuthor   = "author"
	UsageRoleReviewer = "reviewer"
	UsageRoleBriefer  = "briefer"
	UsageRoleCritic   = "critic"
	UsageRoleTriage   = "triage"
	UsageRoleSteward  = "steward"
	UsageRoleReeve    = "reeve"
	UsageRoleHook     = "hook"
)

// UsageSpan is what an execution's model requests are for, from StartedAt
// until its next span. The Root fields are the outermost run a nested run
// was called from and the step that called it; a run no workflow called is
// its own root.
type UsageSpan struct {
	ID          int64     `db:"id"`
	ExecutionID string    `db:"execution_id"`
	StartedAt   time.Time `db:"-"`
	StartedMS   int64     `db:"started_ms"`
	// TaskID is the task the work is for, AgentTaskID the one whose slot
	// the agent runs in: a reviewer's host task is not the card's.
	TaskID      string `db:"task_id"`
	TaskKey     string `db:"task_key"`
	TaskTitle   string `db:"task_title"`
	AgentTaskID string `db:"agent_task_id"`
	Slot        string `db:"slot"`
	Role        string `db:"role"`
	Tool        string `db:"tool"`
	Repo        string `db:"repo"`
	Account     string `db:"account"`
	Profile     string `db:"profile"`
	RunID       string `db:"run_id"`
	AttemptID   string `db:"attempt_id"`
	Workflow    string `db:"workflow"`
	Digest      string `db:"digest"`
	StepPath    string `db:"step_path"`

	RootRunID    string `db:"root_run_id"`
	RootWorkflow string `db:"root_workflow"`
	RootDigest   string `db:"root_digest"`
	RootStepPath string `db:"root_step_path"`

	LoopID string `db:"loop_id"`
	Pass   int    `db:"pass"`
}

// UsageEvent is one model request. CostMicroUSD is nil when no price is
// known for its model.
type UsageEvent struct {
	ExecutionID      string
	At               time.Time
	Tool             string
	Model            string
	RequestID        string
	InputTokens      int64
	OutputTokens     int64
	CacheReadTokens  int64
	CacheWriteTokens int64
	CostMicroUSD     *int64
	Subagent         bool
	Compaction       bool
	Estimated        bool
}

// UsageSum is the usage of one local day, span and model.
type UsageSum struct {
	Day              string `db:"day"`
	SpanID           int64  `db:"span_id"`
	Tool             string `db:"tool"`
	Model            string `db:"model"`
	Subagent         bool   `db:"subagent"`
	Compaction       bool   `db:"compaction"`
	Estimated        bool   `db:"estimated"`
	Requests         int    `db:"requests"`
	Unpriced         int    `db:"unpriced"`
	InputTokens      int64  `db:"input_tokens"`
	OutputTokens     int64  `db:"output_tokens"`
	CacheReadTokens  int64  `db:"cache_read_tokens"`
	CacheWriteTokens int64  `db:"cache_write_tokens"`
	CostMicroUSD     int64  `db:"cost_microusd"`
}

const usageSpanColumns = `id, execution_id, started_ms, task_id, task_key, task_title, agent_task_id, slot, role, tool, repo, account, profile,
	run_id, attempt_id, workflow, digest, step_path, root_run_id, root_workflow, root_digest, root_step_path, loop_id, pass`

// AddUsageSpan begins a span of an execution. What it leaves empty is filled
// from the execution, its task, its account, its job clone and its workflow
// run; a span that changes nothing of the one before it is not written.
func (s *Store) AddUsageSpan(ctx context.Context, span UsageSpan) error {
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := addUsageSpan(ctx, tx, span); err != nil {
		return err
	}
	return tx.Commit()
}

func addUsageSpan(ctx context.Context, tx *sqlx.Tx, span UsageSpan) (int64, error) {
	if span.ExecutionID == "" {
		return 0, errors.New("a usage span needs an execution")
	}
	span.StartedMS = span.StartedAt.UnixMilli()
	if err := fillUsageSpan(ctx, tx, &span); err != nil {
		return 0, err
	}
	var last UsageSpan
	err := tx.GetContext(ctx, &last, `SELECT `+usageSpanColumns+` FROM usage_spans WHERE execution_id = ? ORDER BY started_ms DESC, id DESC LIMIT 1`, span.ExecutionID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	if err == nil {
		same := span
		same.ID, same.StartedAt, same.StartedMS = last.ID, last.StartedAt, last.StartedMS
		if same == last {
			return last.ID, nil
		}
	}
	result, err := tx.NamedExecContext(ctx, `INSERT INTO usage_spans (execution_id, started_ms, task_id, task_key, task_title, agent_task_id, slot, role, tool, repo,
		account, profile, run_id, attempt_id, workflow, digest, step_path, root_run_id, root_workflow, root_digest, root_step_path, loop_id, pass)
		VALUES (:execution_id, :started_ms, :task_id, :task_key, :task_title, :agent_task_id, :slot, :role, :tool, :repo,
		:account, :profile, :run_id, :attempt_id, :workflow, :digest, :step_path, :root_run_id, :root_workflow, :root_digest, :root_step_path, :loop_id, :pass)`, span)
	if err != nil {
		return 0, fmt.Errorf("recording a usage span: %w", err)
	}
	return result.LastInsertId()
}

// fillUsageSpan completes a span from what the store knows.
func fillUsageSpan(ctx context.Context, tx *sqlx.Tx, span *UsageSpan) error {
	var e struct {
		TaskID      string `db:"task_id"`
		AgentTaskID string `db:"agent_task_id"`
		TaskTitle   string `db:"task_title"`
		RunID       string `db:"run_id"`
		AttemptID   string `db:"attempt_id"`
		Tool        string `db:"tool"`
		Role        string `db:"role"`
		WorkingDir  string `db:"working_dir"`
		Slot        string `db:"slot"`
		Account     string `db:"account"`
	}
	err := tx.GetContext(ctx, &e, `SELECT COALESCE(e.task_id, '') AS task_id, COALESCE(e.execution_task_id, '') AS agent_task_id, e.task_title,
			COALESCE(e.workflow_run_id, '') AS run_id, COALESCE(e.workflow_attempt_id, '') AS attempt_id, e.agent_kind AS tool, e.role, e.working_dir,
			COALESCE((SELECT a.slot FROM agent_sessions a WHERE a.id = e.agent_session_id), '') AS slot,
			COALESCE((SELECT json_extract(x.identity_json, '$.account') FROM execution_accounts x WHERE x.execution_id = e.id), '') AS account
		FROM executions e WHERE e.id = ?`, span.ExecutionID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	fill := func(to *string, from string) {
		if *to == "" {
			*to = from
		}
	}
	fill(&span.TaskID, e.TaskID)
	fill(&span.AgentTaskID, e.AgentTaskID)
	fill(&span.Tool, e.Tool)
	fill(&span.Slot, e.Slot)
	fill(&span.Slot, SlotMain)
	fill(&span.Account, e.Account)
	if span.RunID == "" && span.AttemptID == "" && span.LoopID == "" {
		span.RunID, span.AttemptID = e.RunID, e.AttemptID
	}
	// A reviewer's pass, for an execution whose spawn recorded no span.
	if span.LoopID == "" && span.RunID == "" && span.Slot == "reviewer" {
		var pass struct {
			LoopID   string `db:"loop_id"`
			Pass     int    `db:"pass"`
			RunID    string `db:"run_id"`
			TaskID   string `db:"task_id"`
			StepPath string `db:"step_path"`
		}
		err := tx.GetContext(ctx, &pass, `SELECT p.loop_id, p.pass, l.run_id, p.step_path,
			COALESCE(NULLIF(l.linked_task, ''), NULLIF(l.author_task, ''), '') AS task_id
			FROM review_loop_passes p JOIN review_loops l ON l.id = p.loop_id WHERE p.execution_id = ? ORDER BY p.pass DESC LIMIT 1`, span.ExecutionID)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err == nil {
			span.LoopID, span.Pass, span.RunID, span.StepPath = pass.LoopID, pass.Pass, pass.RunID, pass.StepPath
			if pass.TaskID != "" {
				span.TaskID = pass.TaskID
			}
		}
	}
	var task struct {
		Title string `db:"title"`
		Key   string `db:"key"`
		Kind  string `db:"kind"`
	}
	err = tx.GetContext(ctx, &task, `SELECT title, COALESCE(NULLIF(remote_id, ''), id) AS key, COALESCE(kind, '') AS kind FROM tasks WHERE id = ?`, span.TaskID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	fill(&span.TaskTitle, task.Title)
	fill(&span.TaskTitle, e.TaskTitle)
	fill(&span.TaskKey, task.Key)
	fill(&span.TaskKey, span.TaskID)
	fill(&span.Role, UsageRole(span.Slot, task.Kind, e.Role))
	if span.Repo == "" && e.WorkingDir != "" {
		if err := tx.GetContext(ctx, &span.Repo, `SELECT COALESCE(MAX(repo), '') FROM job_clones WHERE path = ?`, e.WorkingDir); err != nil {
			return err
		}
	}
	return fillUsageWorkflow(ctx, tx, span)
}

// fillUsageWorkflow names a span's workflow step and the run it is nested in.
func fillUsageWorkflow(ctx context.Context, tx *sqlx.Tx, span *UsageSpan) error {
	if span.AttemptID != "" {
		var attempt struct {
			RunID string `db:"run_id"`
			Path  string `db:"path"`
		}
		err := tx.GetContext(ctx, &attempt, `SELECT run_id, path FROM workflow_step_attempts WHERE id = ?`, span.AttemptID)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err == nil {
			span.RunID = attempt.RunID
			if span.StepPath == "" {
				span.StepPath = attempt.Path
			}
		}
	}
	if span.RunID == "" {
		return nil
	}
	type runRow struct {
		Workflow string `db:"workflow_name"`
		Digest   string `db:"definition_digest"`
		Parent   string `db:"parent_run_id"`
		Path     string `db:"parent_step_path"`
	}
	read := func(id string) (runRow, error) {
		var run runRow
		err := tx.GetContext(ctx, &run, `SELECT workflow_name, definition_digest, COALESCE(parent_run_id, '') AS parent_run_id, parent_step_path FROM workflow_runs WHERE id = ?`, id)
		return run, err
	}
	run, err := read(span.RunID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	span.Workflow, span.Digest = run.Workflow, run.Digest
	rootID, rootPath := span.RunID, span.StepPath
	// A parent chain is a few calls deep (workflow.run is bounded); the
	// count only guards against a loop in the data.
	for range 20 {
		if run.Parent == "" {
			break
		}
		path := run.Path
		parent, err := read(run.Parent)
		if err != nil {
			break
		}
		rootID, rootPath, run = run.Parent, path, parent
	}
	span.RootRunID, span.RootStepPath, span.RootWorkflow, span.RootDigest = rootID, rootPath, run.Workflow, run.Digest
	return nil
}

// UsageRole is an agent's role from where it runs: the Reeve, a swarm's
// role, the named slot it is in, else its task's author.
func UsageRole(slot, taskKind, executionRole string) string {
	switch {
	case taskKind == TaskKindReeve:
		return UsageRoleReeve
	case executionRole != "":
		return executionRole
	case slot != "" && slot != SlotMain:
		return slot
	}
	return UsageRoleAuthor
}

// usageSpanAt is the span of an execution at a time, the first one for a
// time before it. An execution without any gets one from what the store
// knows.
func usageSpanAt(ctx context.Context, tx *sqlx.Tx, executionID string, atMS int64) (int64, error) {
	var id int64
	err := tx.GetContext(ctx, &id, `SELECT id FROM usage_spans WHERE execution_id = ?
		ORDER BY started_ms <= ? DESC, CASE WHEN started_ms <= ? THEN -started_ms ELSE started_ms END, id DESC LIMIT 1`, executionID, atMS, atMS)
	if errors.Is(err, sql.ErrNoRows) {
		return addUsageSpan(ctx, tx, UsageSpan{ExecutionID: executionID, StartedAt: time.UnixMilli(atMS)})
	}
	return id, err
}

// RecordUsageEvents keeps model requests, each once: one read again only
// replaces what is kept when it used more (a transcript names a request
// while it is still being written). One older than what was pruned is left
// out.
func (s *Store) RecordUsageEvents(ctx context.Context, events []UsageEvent) error {
	return s.recordUsage(ctx, events, "", 0, "")
}

// RecordTranscriptUsage keeps a transcript's model requests and how far it
// was read, in one transaction: neither is ever kept without the other.
func (s *Store) RecordTranscriptUsage(ctx context.Context, events []UsageEvent, path string, readTo int64, state string) error {
	return s.recordUsage(ctx, events, path, readTo, state)
}

func (s *Store) recordUsage(ctx context.Context, events []UsageEvent, path string, readTo int64, state string) error {
	if len(events) == 0 && path == "" {
		return nil
	}
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var floor int64
	if err := tx.GetContext(ctx, &floor, `SELECT COALESCE((SELECT before_ms FROM usage_pruned WHERE id = 1), 0)`); err != nil {
		return err
	}
	for _, event := range events {
		if event.ExecutionID == "" || event.RequestID == "" || event.Tool == "" {
			return errors.New("a usage event needs an execution, a tool and a request ID")
		}
		at := event.At.UnixMilli()
		if at < floor {
			continue
		}
		span, err := usageSpanAt(ctx, tx, event.ExecutionID, at)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO usage_events (execution_id, span_id, at_ms, tool, model, request_id, input_tokens, output_tokens,
				cache_read_tokens, cache_write_tokens, cost_microusd, subagent, compaction, estimated)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (tool, request_id) DO UPDATE SET model = excluded.model, input_tokens = excluded.input_tokens, output_tokens = excluded.output_tokens,
				cache_read_tokens = excluded.cache_read_tokens, cache_write_tokens = excluded.cache_write_tokens, cost_microusd = excluded.cost_microusd
			WHERE excluded.input_tokens + excluded.output_tokens + excluded.cache_read_tokens + excluded.cache_write_tokens >
				usage_events.input_tokens + usage_events.output_tokens + usage_events.cache_read_tokens + usage_events.cache_write_tokens`,
			event.ExecutionID, span, at, event.Tool, event.Model, event.RequestID, event.InputTokens, event.OutputTokens,
			event.CacheReadTokens, event.CacheWriteTokens, event.CostMicroUSD, event.Subagent, event.Compaction, event.Estimated); err != nil {
			return fmt.Errorf("recording usage: %w", err)
		}
	}
	if path != "" {
		if _, err := tx.ExecContext(ctx, `INSERT INTO usage_transcripts (path, read_to, state, updated_ms) VALUES (?, ?, ?, ?)
			ON CONFLICT (path) DO UPDATE SET read_to = excluded.read_to, state = excluded.state, updated_ms = excluded.updated_ms`,
			path, readTo, state, time.Now().UnixMilli()); err != nil {
			return err
		}
	}
	return tx.Commit()
}

const usageDay = `strftime('%Y-%m-%d', at_ms / 1000, 'unixepoch', 'localtime')`

const usageEventSums = `SELECT ` + usageDay + ` AS day, span_id, tool, model, subagent, compaction, estimated,
	COUNT(*) AS requests, SUM(cost_microusd IS NULL) AS unpriced, SUM(input_tokens) AS input_tokens, SUM(output_tokens) AS output_tokens,
	SUM(cache_read_tokens) AS cache_read_tokens, SUM(cache_write_tokens) AS cache_write_tokens, COALESCE(SUM(cost_microusd), 0) AS cost_microusd
	FROM usage_events `

// QueryUsage sums the usage of [from, to) by local day, span and model:
// events at their times, and the rollups of older days whose day begins in
// the range.
func (s *Store) QueryUsage(ctx context.Context, from, to time.Time) ([]UsageSum, error) {
	var sums []UsageSum
	err := s.db.SelectContext(ctx, &sums, usageEventSums+`WHERE at_ms >= ? AND at_ms < ? GROUP BY 1, 2, 3, 4, 5, 6, 7
		UNION ALL SELECT day, span_id, tool, model, subagent, compaction, estimated, requests, unpriced, input_tokens, output_tokens,
			cache_read_tokens, cache_write_tokens, cost_microusd FROM usage_rollups WHERE day >= ? AND day < ?`,
		from.UnixMilli(), to.UnixMilli(), from.Local().Format(time.DateOnly), to.Local().Format(time.DateOnly))
	return sums, err
}

// UsageSpans reads every usage span by its ID.
func (s *Store) UsageSpans(ctx context.Context) (map[int64]UsageSpan, error) {
	return s.usageSpans(ctx, "")
}

// UsageSpansOf reads the spans with one of ids in a column: run_id,
// root_run_id, loop_id, task_id or execution_id.
func (s *Store) UsageSpansOf(ctx context.Context, column string, ids []string) (map[int64]UsageSpan, error) {
	switch column {
	case "run_id", "root_run_id", "loop_id", "task_id", "execution_id":
	default:
		return nil, fmt.Errorf("usage spans have no column %q to find by", column)
	}
	if len(ids) == 0 {
		return map[int64]UsageSpan{}, nil
	}
	marks := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	return s.usageSpans(ctx, ` WHERE `+column+` IN (`+marks+`)`, args...)
}

func (s *Store) usageSpans(ctx context.Context, where string, args ...any) (map[int64]UsageSpan, error) {
	var rows []UsageSpan
	if err := s.db.SelectContext(ctx, &rows, `SELECT `+usageSpanColumns+` FROM usage_spans`+where, args...); err != nil {
		return nil, err
	}
	spans := make(map[int64]UsageSpan, len(rows))
	for _, row := range rows {
		row.StartedAt = time.UnixMilli(row.StartedMS).UTC()
		spans[row.ID] = row
	}
	return spans, nil
}

// UsageOfSpans sums the usage of these spans over all time.
func (s *Store) UsageOfSpans(ctx context.Context, ids []int64) ([]UsageSum, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	query, args, err := sqlx.In(usageEventSums+`WHERE span_id IN (?) GROUP BY 1, 2, 3, 4, 5, 6, 7
		UNION ALL SELECT day, span_id, tool, model, subagent, compaction, estimated, requests, unpriced, input_tokens, output_tokens,
			cache_read_tokens, cache_write_tokens, cost_microusd FROM usage_rollups WHERE span_id IN (?)`, ids, ids)
	if err != nil {
		return nil, err
	}
	var sums []UsageSum
	err = s.db.SelectContext(ctx, &sums, s.db.Rebind(query), args...)
	return sums, err
}

// PruneUsage sums the events before eventsBefore into daily rollups and
// deletes them, and the rollups of days before daysBefore. Both are rounded
// down to a local day, so a day is either events or a rollup.
func (s *Store) PruneUsage(ctx context.Context, eventsBefore, daysBefore time.Time) error {
	day := eventsBefore.Local()
	cutoff := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, time.Local).UnixMilli()
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO usage_rollups (day, span_id, tool, model, subagent, compaction, estimated, requests, unpriced,
			input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, cost_microusd)
		`+usageEventSums+`WHERE at_ms < ? GROUP BY 1, 2, 3, 4, 5, 6, 7
		ON CONFLICT (day, span_id, tool, model, subagent, compaction, estimated) DO UPDATE SET requests = requests + excluded.requests,
			unpriced = unpriced + excluded.unpriced, input_tokens = input_tokens + excluded.input_tokens, output_tokens = output_tokens + excluded.output_tokens,
			cache_read_tokens = cache_read_tokens + excluded.cache_read_tokens, cache_write_tokens = cache_write_tokens + excluded.cache_write_tokens,
			cost_microusd = cost_microusd + excluded.cost_microusd`, cutoff); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM usage_events WHERE at_ms < ?`, cutoff); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM usage_rollups WHERE day < ?`, daysBefore.Local().Format(time.DateOnly)); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO usage_pruned (id, before_ms) VALUES (1, ?)
		ON CONFLICT (id) DO UPDATE SET before_ms = MAX(before_ms, excluded.before_ms)`, cutoff); err != nil {
		return err
	}
	return tx.Commit()
}

// UsageTranscript is a transcript whose usage is read, and how far it was.
type UsageTranscript struct {
	Path   string `db:"path"`
	ReadTo int64  `db:"read_to"`
	State  string `db:"state"`
	// Runs are the executions it was live in, oldest first.
	Runs []UsageTranscriptRun `db:"-"`
}

// UsageTranscriptRun is one execution a transcript was live in, from when
// the execution started.
type UsageTranscriptRun struct {
	Path        string     `db:"path"`
	ExecutionID string     `db:"execution_id"`
	SeenMS      int64      `db:"seen_ms"`
	StartedAt   time.Time  `db:"started_at"`
	EndedAt     *time.Time `db:"ended_at"`
}

// AddUsageTranscript notes that a transcript is live in an execution, from
// its first report; a later one changes nothing.
func (s *Store) AddUsageTranscript(ctx context.Context, path, executionID string, at time.Time) error {
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO usage_transcripts (path, updated_ms) VALUES (?, ?)`, path, at.UnixMilli()); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO usage_transcript_runs (path, execution_id, seen_ms) VALUES (?, ?, ?)`, path, executionID, at.UnixMilli()); err != nil {
		return err
	}
	return tx.Commit()
}

// LiveUsageTranscripts lists the transcripts of executions that still run
// or ended at or after endedSince, with every execution they were live in.
func (s *Store) LiveUsageTranscripts(ctx context.Context, endedSince time.Time) ([]UsageTranscript, error) {
	var transcripts []UsageTranscript
	live := `SELECT r.path FROM usage_transcript_runs r JOIN executions e ON e.id = r.execution_id WHERE e.ended_at IS NULL OR e.ended_at >= ?`
	since := formatExecutionTime(endedSince)
	if err := s.db.SelectContext(ctx, &transcripts, `SELECT path, read_to, state FROM usage_transcripts WHERE path IN (`+live+`) ORDER BY path`, since); err != nil {
		return nil, err
	}
	var runs []UsageTranscriptRun
	if err := s.db.SelectContext(ctx, &runs, `SELECT r.path, r.execution_id, r.seen_ms, e.started_at, e.ended_at
		FROM usage_transcript_runs r JOIN executions e ON e.id = r.execution_id
		WHERE r.path IN (`+live+`) ORDER BY r.path, r.seen_ms`, since); err != nil {
		return nil, err
	}
	index := make(map[string]int, len(transcripts))
	for i := range transcripts {
		index[transcripts[i].Path] = i
	}
	for _, run := range runs {
		if i, ok := index[run.Path]; ok {
			transcripts[i].Runs = append(transcripts[i].Runs, run)
		}
	}
	return transcripts, nil
}

// UsageTranscriptsUnder lists how far the transcripts whose path begins with
// prefix were read: a session's subagents' files.
func (s *Store) UsageTranscriptsUnder(ctx context.Context, prefix string) (map[string]UsageTranscript, error) {
	var rows []UsageTranscript
	if err := s.db.SelectContext(ctx, &rows, `SELECT path, read_to, state FROM usage_transcripts WHERE substr(path, 1, ?) = ?`, len(prefix), prefix); err != nil {
		return nil, err
	}
	out := make(map[string]UsageTranscript, len(rows))
	for _, row := range rows {
		out[row.Path] = row
	}
	return out, nil
}
