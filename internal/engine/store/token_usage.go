package store

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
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
	// Chain is every run from the outermost to the span's own, each with
	// the step of it the work was under (JSON; Calls reads it).
	Chain string `db:"chain"`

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
	// Hook says a managed hook's own session made it: it is the hook
	// role's, at the step its agent was at.
	Hook bool
}

// UsageSum is the usage of one local day, span, model and subscription.
type UsageSum struct {
	Day    string `db:"day"`
	SpanID int64  `db:"span_id"`
	Tool   string `db:"tool"`
	Model  string `db:"model"`
	// Subscription served it: a usage reader's ID, manticore:<upstream>, or
	// "" when it is not known.
	Subscription     string `db:"subscription"`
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
	run_id, attempt_id, workflow, digest, step_path, root_run_id, root_workflow, root_digest, root_step_path, chain, loop_id, pass`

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
	var last UsageSpan
	lastErr := tx.GetContext(ctx, &last, `SELECT `+usageSpanColumns+` FROM usage_spans WHERE execution_id = ? AND role <> 'hook' ORDER BY started_ms DESC, id DESC LIMIT 1`, span.ExecutionID)
	if lastErr != nil && !errors.Is(lastErr, sql.ErrNoRows) {
		return 0, lastErr
	}
	// What is the execution's whatever it works on.
	for to, from := range map[*string]string{&span.Repo: last.Repo, &span.Profile: last.Profile, &span.Slot: last.Slot} {
		if *to == "" {
			*to = from
		}
	}
	if err := fillUsageSpan(ctx, tx, &span); err != nil {
		return 0, err
	}
	if lastErr == nil {
		same := span
		same.ID, same.StartedAt, same.StartedMS = last.ID, last.StartedAt, last.StartedMS
		if same == last {
			return last.ID, nil
		}
	}
	return insertUsageSpan(ctx, tx, span)
}

func insertUsageSpan(ctx context.Context, tx *sqlx.Tx, span UsageSpan) (int64, error) {
	result, err := tx.NamedExecContext(ctx, `INSERT INTO usage_spans (execution_id, started_ms, task_id, task_key, task_title, agent_task_id, slot, role, tool, repo,
		account, profile, run_id, attempt_id, workflow, digest, step_path, root_run_id, root_workflow, root_digest, root_step_path, chain, loop_id, pass)
		VALUES (:execution_id, :started_ms, :task_id, :task_key, :task_title, :agent_task_id, :slot, :role, :tool, :repo,
		:account, :profile, :run_id, :attempt_id, :workflow, :digest, :step_path, :root_run_id, :root_workflow, :root_digest, :root_step_path, :chain, :loop_id, :pass)`, span)
	if err != nil {
		return 0, fmt.Errorf("recording a usage span: %w", err)
	}
	return result.LastInsertId()
}

// usageExecutionRow is what an execution says of its usage.
type usageExecutionRow struct {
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
	// AttemptEnded says the workflow step attempt that started the
	// execution has ended: its later requests are not the step's.
	AttemptEnded bool `db:"attempt_ended"`
}

func noRows(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	return err
}

// fillUsageSpan completes a span from what the store knows.
func fillUsageSpan(ctx context.Context, tx *sqlx.Tx, span *UsageSpan) error {
	var e usageExecutionRow
	if err := noRows(tx.GetContext(ctx, &e, `SELECT COALESCE(e.task_id, '') AS task_id, COALESCE(e.execution_task_id, '') AS agent_task_id, e.task_title,
			COALESCE(e.workflow_run_id, '') AS run_id, COALESCE(e.workflow_attempt_id, '') AS attempt_id, e.agent_kind AS tool, e.role, e.working_dir,
			COALESCE((SELECT a.slot FROM agent_sessions a WHERE a.id = e.agent_session_id), '') AS slot,
			COALESCE((SELECT json_extract(x.identity_json, '$.account') FROM execution_accounts x WHERE x.execution_id = e.id), '') AS account,
			EXISTS (SELECT 1 FROM workflow_step_attempts w WHERE w.id = e.workflow_attempt_id AND w.ended_at IS NOT NULL) AS attempt_ended
		FROM executions e WHERE e.id = ?`, span.ExecutionID)); err != nil {
		return err
	}
	span.TaskID = cmp.Or(span.TaskID, e.TaskID)
	span.AgentTaskID = cmp.Or(span.AgentTaskID, e.AgentTaskID)
	span.Tool = cmp.Or(span.Tool, e.Tool)
	span.Slot = cmp.Or(span.Slot, e.Slot, SlotMain)
	span.Account = cmp.Or(span.Account, e.Account)
	if span.RunID == "" && span.AttemptID == "" && span.LoopID == "" && !e.AttemptEnded {
		span.RunID, span.AttemptID = e.RunID, e.AttemptID
	}
	if err := fillUsagePass(ctx, tx, span); err != nil {
		return err
	}
	if err := fillUsageTask(ctx, tx, span, e); err != nil {
		return err
	}
	if err := fillUsageRepo(ctx, tx, span, e.WorkingDir); err != nil {
		return err
	}
	return fillUsageWorkflow(ctx, tx, span)
}

// fillUsageRepo names a span's repository, its job clone's when not known.
func fillUsageRepo(ctx context.Context, tx *sqlx.Tx, span *UsageSpan, workingDir string) error {
	if span.Repo == "" && workingDir != "" {
		if err := tx.GetContext(ctx, &span.Repo, `SELECT COALESCE(MAX(repo), '') FROM job_clones WHERE path = ?`, workingDir); err != nil {
			return err
		}
	}
	span.Repo = strings.TrimPrefix(span.Repo, "github.com/")
	return nil
}

// fillUsagePass names a reviewer's pass, for an execution whose spawn
// recorded no span.
func fillUsagePass(ctx context.Context, tx *sqlx.Tx, span *UsageSpan) error {
	if span.LoopID != "" || span.RunID != "" || span.Slot != "reviewer" {
		return nil
	}
	var pass struct {
		LoopID   string `db:"loop_id"`
		Pass     int    `db:"pass"`
		RunID    string `db:"run_id"`
		TaskID   string `db:"task_id"`
		StepPath string `db:"step_path"`
	}
	if err := noRows(tx.GetContext(ctx, &pass, `SELECT p.loop_id, p.pass, l.run_id, p.step_path,
		COALESCE(NULLIF(l.linked_task, ''), NULLIF(l.author_task, ''), '') AS task_id
		FROM review_loop_passes p JOIN review_loops l ON l.id = p.loop_id WHERE p.execution_id = ? ORDER BY p.pass DESC LIMIT 1`, span.ExecutionID)); err != nil {
		return err
	}
	if pass.LoopID == "" {
		return nil
	}
	span.LoopID, span.Pass, span.RunID, span.StepPath = pass.LoopID, pass.Pass, pass.RunID, pass.StepPath
	span.TaskID = cmp.Or(pass.TaskID, span.TaskID)
	return nil
}

// fillUsageTask names a span's task, and the role that goes with it.
func fillUsageTask(ctx context.Context, tx *sqlx.Tx, span *UsageSpan, e usageExecutionRow) error {
	var task struct {
		Title string `db:"title"`
		Key   string `db:"key"`
		Kind  string `db:"kind"`
	}
	if err := noRows(tx.GetContext(ctx, &task, `SELECT title, COALESCE(NULLIF(remote_id, ''), id) AS key, COALESCE(kind, '') AS kind FROM tasks WHERE id = ?`, span.TaskID)); err != nil {
		return err
	}
	span.TaskTitle = cmp.Or(span.TaskTitle, task.Title, e.TaskTitle)
	span.TaskKey = cmp.Or(span.TaskKey, task.Key, span.TaskID)
	span.Role = cmp.Or(span.Role, UsageRole(span.Slot, task.Kind, e.Role))
	return nil
}

// usageRunRow is a workflow run as a span names it.
type usageRunRow struct {
	ID       string `db:"id"`
	Workflow string `db:"workflow_name"`
	Digest   string `db:"definition_digest"`
	Parent   string `db:"parent_run_id"`
	Path     string `db:"parent_step_path"`
}

func usageRun(ctx context.Context, tx *sqlx.Tx, id string) (usageRunRow, error) {
	var run usageRunRow
	err := tx.GetContext(ctx, &run, `SELECT id, workflow_name, definition_digest, COALESCE(parent_run_id, '') AS parent_run_id, parent_step_path FROM workflow_runs WHERE id = ?`, id)
	return run, err
}

// fillUsageWorkflow names a span's workflow step and the run it is nested in.
func fillUsageWorkflow(ctx context.Context, tx *sqlx.Tx, span *UsageSpan) error {
	if span.AttemptID != "" {
		var attempt struct {
			RunID string `db:"run_id"`
			Path  string `db:"path"`
		}
		if err := noRows(tx.GetContext(ctx, &attempt, `SELECT run_id, path FROM workflow_step_attempts WHERE id = ?`, span.AttemptID)); err != nil {
			return err
		}
		span.RunID = cmp.Or(attempt.RunID, span.RunID)
		span.StepPath = cmp.Or(span.StepPath, attempt.Path)
	}
	if span.RunID == "" {
		return nil
	}
	run, err := usageRun(ctx, tx, span.RunID)
	if err != nil {
		return noRows(err)
	}
	span.Workflow, span.Digest = run.Workflow, run.Digest
	calls := usageCalls(ctx, tx, run, span.StepPath)
	root := calls[0]
	span.RootRunID, span.RootStepPath, span.RootWorkflow, span.RootDigest = root.RunID, root.StepPath, root.Workflow, root.Digest
	chain, err := json.Marshal(calls)
	span.Chain = string(chain)
	return err
}

// UsageCall is one run of a span's chain: the step of it the work was under,
// which called the next run or, in the last, is the span's own step.
type UsageCall struct {
	RunID    string `json:"run"`
	Workflow string `json:"workflow"`
	Digest   string `json:"digest"`
	StepPath string `json:"step"`
}

// Calls are the runs a span is under, the outermost first; none outside
// workflows.
func (s UsageSpan) Calls() []UsageCall {
	var calls []UsageCall
	if s.Chain != "" && json.Unmarshal([]byte(s.Chain), &calls) == nil && len(calls) > 0 {
		return calls
	}
	if s.RootRunID != "" && s.RootRunID != s.RunID {
		calls = append(calls, UsageCall{RunID: s.RootRunID, Workflow: s.RootWorkflow, Digest: s.RootDigest, StepPath: s.RootStepPath})
	}
	if s.RunID != "" {
		calls = append(calls, UsageCall{RunID: s.RunID, Workflow: s.Workflow, Digest: s.Digest, StepPath: s.StepPath})
	}
	return calls
}

// usageCalls is the chain of runs that called a run, the outermost first and
// the run itself, with the step path of it, last. Calls are a few deep
// (workflow.run is bounded); the count only guards against a loop in the
// data.
func usageCalls(ctx context.Context, tx *sqlx.Tx, run usageRunRow, path string) []UsageCall {
	var calls []UsageCall
	for range 20 {
		calls = append(calls, UsageCall{RunID: run.ID, Workflow: run.Workflow, Digest: run.Digest, StepPath: path})
		if run.Parent == "" {
			break
		}
		parent, err := usageRun(ctx, tx, run.Parent)
		if err != nil {
			break
		}
		run, path = parent, run.Path
	}
	slices.Reverse(calls)
	return calls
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
	err := tx.GetContext(ctx, &id, `SELECT id FROM usage_spans WHERE execution_id = ? AND role <> 'hook'
		ORDER BY started_ms <= ? DESC, CASE WHEN started_ms <= ? THEN -started_ms ELSE started_ms END, id DESC LIMIT 1`, executionID, atMS, atMS)
	if errors.Is(err, sql.ErrNoRows) {
		return addUsageSpan(ctx, tx, UsageSpan{ExecutionID: executionID, StartedAt: time.UnixMilli(atMS)})
	}
	return id, err
}

// hookUsageSpan is the span of what managed hooks ran beside a span: the
// same attribution, with the hook's role.
func hookUsageSpan(ctx context.Context, tx *sqlx.Tx, base int64) (int64, error) {
	var span UsageSpan
	if err := tx.GetContext(ctx, &span, `SELECT `+usageSpanColumns+` FROM usage_spans WHERE id = ?`, base); err != nil {
		return 0, err
	}
	var id int64
	err := tx.GetContext(ctx, &id, `SELECT id FROM usage_spans WHERE execution_id = ? AND role = 'hook' AND started_ms = ? LIMIT 1`, span.ExecutionID, span.StartedMS)
	if err == nil || !errors.Is(err, sql.ErrNoRows) {
		return id, err
	}
	span.Role = UsageRoleHook
	return insertUsageSpan(ctx, tx, span)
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
		if err := recordUsageEvent(ctx, tx, event, floor); err != nil {
			return err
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

// recordUsageEvent keeps one model request, unless it is from before floor.
func recordUsageEvent(ctx context.Context, tx *sqlx.Tx, event UsageEvent, floor int64) error {
	if event.ExecutionID == "" || event.RequestID == "" || event.Tool == "" {
		return errors.New("a usage event needs an execution, a tool and a request ID")
	}
	at := event.At.UnixMilli()
	if at < floor {
		return nil
	}
	span, err := usageSpanAt(ctx, tx, event.ExecutionID, at)
	if err == nil && event.Hook {
		span, err = hookUsageSpan(ctx, tx, span)
	}
	if err != nil {
		return err
	}
	var account string
	if err := tx.GetContext(ctx, &account, `SELECT account FROM usage_spans WHERE id = ?`, span); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO usage_events (execution_id, span_id, at_ms, tool, model, subscription, request_id, input_tokens, output_tokens,
			cache_read_tokens, cache_write_tokens, cost_microusd, subagent, compaction, estimated)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (tool, request_id) DO UPDATE SET model = excluded.model, input_tokens = excluded.input_tokens, output_tokens = excluded.output_tokens,
			cache_read_tokens = excluded.cache_read_tokens, cache_write_tokens = excluded.cache_write_tokens, cost_microusd = excluded.cost_microusd
		WHERE excluded.input_tokens + excluded.output_tokens + excluded.cache_read_tokens + excluded.cache_write_tokens >
			usage_events.input_tokens + usage_events.output_tokens + usage_events.cache_read_tokens + usage_events.cache_write_tokens`,
		event.ExecutionID, span, at, event.Tool, event.Model, usageSubscription(event.Tool, account, event.Model), event.RequestID, event.InputTokens, event.OutputTokens,
		event.CacheReadTokens, event.CacheWriteTokens, event.CostMicroUSD, event.Subagent, event.Compaction, event.Estimated); err != nil {
		return fmt.Errorf("recording usage: %w", err)
	}
	return nil
}

const usageDay = `strftime('%Y-%m-%d', at_ms / 1000, 'unixepoch', 'localtime')`

const usageEventSums = `SELECT ` + usageDay + ` AS day, span_id, tool, model, subscription, subagent, compaction, estimated,
	COUNT(*) AS requests, SUM(cost_microusd IS NULL) AS unpriced, SUM(input_tokens) AS input_tokens, SUM(output_tokens) AS output_tokens,
	SUM(cache_read_tokens) AS cache_read_tokens, SUM(cache_write_tokens) AS cache_write_tokens, COALESCE(SUM(cost_microusd), 0) AS cost_microusd
	FROM usage_events `

// QueryUsage sums the usage of [from, to) by local day, span and model:
// events at their times, and the rollups of older days whose day begins in
// the range.
func (s *Store) QueryUsage(ctx context.Context, from, to time.Time) ([]UsageSum, error) {
	var sums []UsageSum
	err := s.db.SelectContext(ctx, &sums, usageEventSums+`WHERE at_ms >= ? AND at_ms < ? GROUP BY 1, 2, 3, 4, 5, 6, 7, 8
		UNION ALL SELECT day, span_id, tool, model, subscription, subagent, compaction, estimated, requests, unpriced, input_tokens, output_tokens,
			cache_read_tokens, cache_write_tokens, cost_microusd FROM usage_rollups WHERE day >= ? AND day < ?`,
		from.UnixMilli(), to.UnixMilli(), from.Local().Format(time.DateOnly), to.Local().Format(time.DateOnly))
	return sums, err
}

// UsageSpans reads every usage span by its ID.
func (s *Store) UsageSpans(ctx context.Context) (map[int64]UsageSpan, error) {
	var rows []UsageSpan
	if err := s.db.SelectContext(ctx, &rows, `SELECT `+usageSpanColumns+` FROM usage_spans`); err != nil {
		return nil, err
	}
	spans := make(map[int64]UsageSpan, len(rows))
	for _, row := range rows {
		row.StartedAt = time.UnixMilli(row.StartedMS).UTC()
		spans[row.ID] = row
	}
	return spans, nil
}

// QueryUsageOfSpans is QueryUsage of these spans only: what a run, a loop or
// an agent used, found by its spans however much else is kept.
func (s *Store) QueryUsageOfSpans(ctx context.Context, ids []int64, from, to time.Time) ([]UsageSum, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	query, args, err := sqlx.In(usageEventSums+`WHERE span_id IN (?) AND at_ms >= ? AND at_ms < ? GROUP BY 1, 2, 3, 4, 5, 6, 7, 8
		UNION ALL SELECT day, span_id, tool, model, subscription, subagent, compaction, estimated, requests, unpriced, input_tokens, output_tokens,
			cache_read_tokens, cache_write_tokens, cost_microusd FROM usage_rollups WHERE span_id IN (?) AND day >= ? AND day < ?`,
		ids, from.UnixMilli(), to.UnixMilli(), ids, from.Local().Format(time.DateOnly), to.Local().Format(time.DateOnly))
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
	if _, err := tx.ExecContext(ctx, `INSERT INTO usage_rollups (day, span_id, tool, model, subscription, subagent, compaction, estimated, requests, unpriced,
			input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, cost_microusd)
		`+usageEventSums+`WHERE at_ms < ? GROUP BY 1, 2, 3, 4, 5, 6, 7, 8
		ON CONFLICT (day, span_id, tool, model, subscription, subagent, compaction, estimated) DO UPDATE SET requests = requests + excluded.requests,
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
	// Spans nothing counts on any more, and the transcripts of executions
	// that ended before what is kept (a transcript read again gives nothing
	// new: its requests are before the prune).
	if _, err := tx.ExecContext(ctx, `DELETE FROM usage_spans WHERE started_ms < ? AND id NOT IN (SELECT span_id FROM usage_events)
		AND id NOT IN (SELECT span_id FROM usage_rollups)
		AND execution_id NOT IN (SELECT id FROM executions WHERE ended_at IS NULL)`, cutoff); err != nil {
		return err
	}
	// A move that reaches into what was pruned can no longer be divided.
	if _, err := tx.ExecContext(ctx, `DELETE FROM usage_meter_moves WHERE from_ms < ?`, cutoff); err != nil {
		return err
	}
	ended := formatExecutionTime(time.UnixMilli(cutoff))
	if _, err := tx.ExecContext(ctx, `DELETE FROM usage_transcript_runs WHERE execution_id NOT IN (SELECT id FROM executions WHERE ended_at IS NULL OR ended_at >= ?)`, ended); err != nil {
		return err
	}
	// A subagent's file has no run of its own: it goes once unread for as long.
	if _, err := tx.ExecContext(ctx, `DELETE FROM usage_transcripts WHERE updated_ms < ? AND path NOT IN (SELECT path FROM usage_transcript_runs)`, cutoff); err != nil {
		return err
	}
	// An agent's tool calls follow the same retention (LEG-906).
	if err := pruneToolCalls(ctx, tx, cutoff); err != nil {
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
	Path        string `db:"path"`
	ExecutionID string `db:"execution_id"`
	SeenMS      int64  `db:"seen_ms"`
	// Hook names the managed hook whose own session it is, "" for the
	// agent's.
	Hook      string     `db:"hook"`
	StartedAt time.Time  `db:"started_at"`
	EndedAt   *time.Time `db:"ended_at"`
}

// AddUsageTranscript notes that a transcript is live in an execution, from
// its first report; a later one changes nothing (and writes nothing: every
// hook of a session reports it). hook names the managed hook whose own
// session it is.
func (s *Store) AddUsageTranscript(ctx context.Context, path, executionID, hook string, at time.Time) error {
	var known int
	if err := s.db.GetContext(ctx, &known, `SELECT COUNT(*) FROM usage_transcript_runs WHERE path = ? AND execution_id = ?`, path, executionID); err != nil || known > 0 {
		return err
	}
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO usage_transcripts (path, updated_ms) VALUES (?, ?)`, path, at.UnixMilli()); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO usage_transcript_runs (path, execution_id, seen_ms, hook) VALUES (?, ?, ?, ?)`, path, executionID, at.UnixMilli(), hook); err != nil {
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
	if err := s.db.SelectContext(ctx, &runs, `SELECT r.path, r.execution_id, r.seen_ms, r.hook, e.started_at, e.ended_at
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

// UsageVersion is a workflow's definition, and when it was first used.
type UsageVersion struct {
	Workflow string `db:"workflow"`
	Digest   string `db:"digest"`
	FirstMS  int64  `db:"first_ms"`
}

// UsageVersions lists the workflow definitions usage was recorded under,
// oldest first.
func (s *Store) UsageVersions(ctx context.Context) ([]UsageVersion, error) {
	var versions []UsageVersion
	err := s.db.SelectContext(ctx, &versions, `SELECT workflow, digest, MIN(first_ms) AS first_ms FROM (
			SELECT workflow, digest, started_ms AS first_ms FROM usage_spans WHERE digest <> ''
			UNION ALL SELECT root_workflow, root_digest, started_ms FROM usage_spans WHERE root_digest <> '')
		GROUP BY workflow, digest ORDER BY first_ms, digest`)
	return versions, err
}

// UsageMergedPR is a merged pull request of a task.
type UsageMergedPR struct {
	TaskID string `db:"task_id"`
	Repo   string `db:"repo"`
	Number int    `db:"number"`
}

// UsageMergedPRs lists tasks' pull requests that merged in [from, to): each
// task's branches', and the one a task without branches is linked to. One
// whose merge time is not known (it merged before that was kept) is none.
func (s *Store) UsageMergedPRs(ctx context.Context, from, to time.Time) ([]UsageMergedPR, error) {
	var prs []UsageMergedPR
	err := s.db.SelectContext(ctx, &prs, `SELECT DISTINCT task_id, repo, COALESCE(json_extract(meta, '$.pr_number'), 0) AS number FROM (
			SELECT task_id, repo, pr AS meta FROM task_branches WHERE pr IS NOT NULL
			UNION ALL SELECT id, COALESCE(json_extract(pr_meta, '$.repo'), ''), pr_meta FROM tasks
				WHERE pr_meta IS NOT NULL AND id NOT IN (SELECT task_id FROM task_branches WHERE pr IS NOT NULL))
		WHERE json_extract(meta, '$.state') = 'MERGED' AND number > 0
			AND datetime(json_extract(meta, '$.merged_at')) >= datetime(?) AND datetime(json_extract(meta, '$.merged_at')) < datetime(?)`,
		from.UTC().Format(time.RFC3339), to.UTC().Format(time.RFC3339))
	return prs, err
}

// UsagePrunedBefore is the day before which only daily sums are kept; zero
// when every request is.
func (s *Store) UsagePrunedBefore(ctx context.Context) (time.Time, error) {
	var ms int64
	if err := s.db.GetContext(ctx, &ms, `SELECT COALESCE(MAX(before_ms), 0) FROM usage_pruned`); err != nil || ms == 0 {
		return time.Time{}, err
	}
	return time.UnixMilli(ms), nil
}

// UsageRates are a model's prices in US dollars per million tokens, which is
// millionths of a dollar per token.
type UsageRates struct {
	Input, Output, CacheRead, CacheWrite float64
	LongOver                             int64
	LongFactor                           float64
}

// UnpricedUsageModels lists the models of requests with no price.
func (s *Store) UnpricedUsageModels(ctx context.Context) ([]string, error) {
	var models []string
	err := s.db.SelectContext(ctx, &models, `SELECT DISTINCT model FROM usage_events WHERE cost_microusd IS NULL ORDER BY model`)
	return models, err
}

// PriceUsage prices a model's requests that have no price. Daily sums keep
// what they were summed with.
func (s *Store) PriceUsage(ctx context.Context, model string, r UsageRates) error {
	factor := r.LongFactor
	if r.LongOver <= 0 {
		factor = 1
	}
	_, err := s.db.ExecContext(ctx, `UPDATE usage_events SET cost_microusd = CAST(ROUND(
			(input_tokens * ? + output_tokens * ? + cache_read_tokens * ? + cache_write_tokens * ?)
			* CASE WHEN ? > 0 AND input_tokens + cache_read_tokens + cache_write_tokens > ? THEN ? ELSE 1 END) AS INTEGER)
		WHERE cost_microusd IS NULL AND model = ?`, r.Input, r.Output, r.CacheRead, r.CacheWrite, r.LongOver, r.LongOver, factor, model)
	return err
}

// UsageEventTimes lists when an execution's requests were made, oldest first.
func (s *Store) UsageEventTimes(ctx context.Context, executionID string) ([]time.Time, error) {
	var ms []int64
	if err := s.db.SelectContext(ctx, &ms, `SELECT at_ms FROM usage_events WHERE execution_id = ? ORDER BY at_ms`, executionID); err != nil {
		return nil, err
	}
	times := make([]time.Time, len(ms))
	for i, at := range ms {
		times[i] = time.UnixMilli(at).UTC()
	}
	return times, nil
}

// ResumedUsageSpan is the last attribution of a slot's agent while the work
// it was for goes on: its workflow run has not ended, or its review loop is
// open. ErrNotFound otherwise.
func (s *Store) ResumedUsageSpan(ctx context.Context, agentTaskID, slot string) (*UsageSpan, error) {
	var span UsageSpan
	err := s.db.GetContext(ctx, &span, `SELECT `+usageSpanColumns+` FROM usage_spans WHERE agent_task_id = ? AND slot = ? AND role <> 'hook' ORDER BY id DESC LIMIT 1`, agentTaskID, slot)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	var open int
	if err := s.db.GetContext(ctx, &open, `SELECT (SELECT COUNT(*) FROM workflow_runs WHERE id = ? AND status NOT IN ('succeeded', 'failed', 'cancelled'))
		+ (SELECT COUNT(*) FROM review_loops WHERE id = ? AND state = 'open')`, span.RunID, span.LoopID); err != nil {
		return nil, err
	}
	if open == 0 {
		return nil, ErrNotFound
	}
	// What the new execution is, is its own.
	span.ID, span.ExecutionID, span.StartedMS, span.Tool, span.Account, span.Profile = 0, "", 0, "", "", ""
	return &span, nil
}

// EndUsageLoop puts an execution whose last attribution is a review loop's
// back on what it was for before.
func (s *Store) EndUsageLoop(ctx context.Context, executionID, loopID string, at time.Time) error {
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var spans []UsageSpan
	if err := tx.SelectContext(ctx, &spans, `SELECT `+usageSpanColumns+` FROM usage_spans WHERE execution_id = ? AND role <> 'hook' ORDER BY started_ms DESC, id DESC`, executionID); err != nil {
		return err
	}
	if len(spans) == 0 || spans[0].LoopID != loopID {
		return nil
	}
	before := UsageSpan{ExecutionID: executionID, Profile: spans[0].Profile, Repo: spans[0].Repo}
	for _, span := range spans {
		if span.LoopID == "" {
			before = span
			break
		}
	}
	before.StartedAt = at
	if _, err := addUsageSpan(ctx, tx, before); err != nil {
		return err
	}
	return tx.Commit()
}

// PlaceUsageSpan gives an execution's last attribution its workflow step,
// when it was begun before the step was: a reviewer starts in the tick that
// ends its loop's wait, and the run's pass step begins right after.
func (s *Store) PlaceUsageSpan(ctx context.Context, executionID, attemptID string) error {
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var span UsageSpan
	err = tx.GetContext(ctx, &span, `SELECT `+usageSpanColumns+` FROM usage_spans WHERE execution_id = ? AND role <> 'hook' ORDER BY started_ms DESC, id DESC LIMIT 1`, executionID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if span.AttemptID != "" || span.StepPath != "" {
		return nil
	}
	span.AttemptID = attemptID
	if err := fillUsageWorkflow(ctx, tx, &span); err != nil {
		return err
	}
	if _, err := tx.NamedExecContext(ctx, `UPDATE usage_spans SET run_id = :run_id, attempt_id = :attempt_id, workflow = :workflow, digest = :digest, step_path = :step_path,
		root_run_id = :root_run_id, root_workflow = :root_workflow, root_digest = :root_digest, root_step_path = :root_step_path, chain = :chain WHERE id = :id`, span); err != nil {
		return err
	}
	return tx.Commit()
}

// endAttemptUsage ends the usage spans of a step attempt that ends: each
// execution whose newest span is the attempt's (a kept agent, a reused
// one) goes on in a span with the same task, place and loop but no run,
// attempt or step, so its later requests are not charged to the step
// (LEG-908). It begins at now and is written as it is, never filled from
// its execution, which would name the attempt that started it again.
func endAttemptUsage(ctx context.Context, tx *sqlx.Tx, attemptID string, now time.Time) error {
	var spans []UsageSpan
	if err := tx.SelectContext(ctx, &spans, `SELECT `+usageSpanColumns+` FROM usage_spans s
		WHERE s.attempt_id = ? AND s.role <> 'hook' AND s.id = (SELECT n.id FROM usage_spans n
			WHERE n.execution_id = s.execution_id AND n.role <> 'hook' ORDER BY n.started_ms DESC, n.id DESC LIMIT 1)`, attemptID); err != nil {
		return err
	}
	for _, span := range spans {
		span.StartedMS = max(now.UnixMilli(), span.StartedMS)
		span.RunID, span.AttemptID, span.Workflow, span.Digest, span.StepPath = "", "", "", "", ""
		span.RootRunID, span.RootWorkflow, span.RootDigest, span.RootStepPath, span.Chain = "", "", "", "", ""
		if _, err := insertUsageSpan(ctx, tx, span); err != nil {
			return err
		}
	}
	return nil
}
