package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"
)

var ErrWorkflowStateConflict = errors.New("workflow state conflict")

// Trial modes of a workflow run (WorkflowRun.TrialMode).
const (
	// TrialShadow: an extra run an eval starts beside a real one.
	TrialShadow = "shadow"
	// TrialPure: a run an eval starts on a case's fixture.
	TrialPure = "pure"
)

const workflowRunSelect = `SELECT id, workflow_name, workflow_title, definition_source,
	definition_digest, definition_json, inputs_json, status, current_step_id,
	COALESCE(task_id, '') AS task_id, error, created_at, started_at, completed_at,
	COALESCE(related_task_id, '') AS related_task_id,
	COALESCE(trigger_request_id, '') AS trigger_request_id,
	COALESCE(parent_run_id, '') AS parent_run_id, parent_step_path, COALESCE(parent_attempt, 0) AS parent_attempt,
	outputs_json, schema_version, trial_mode, variant_json,
	COALESCE((SELECT title FROM tasks WHERE tasks.id = workflow_runs.related_task_id), '') AS related_task_title,
	` + workflowWaitingAt + ` AS waiting_at
	FROM workflow_runs`

// workflowWaitingAt is at what a run of workflow_runs waits for someone to act
// (WorkflowWaitsAt…), "" for nothing.
const workflowWaitingAt = `COALESCE((SELECT CASE
		WHEN s.status = 'paused' THEN 'paused'
		WHEN s.status = 'waiting' AND s.executor_type = 'gate' THEN 'gate'
		WHEN s.status = 'waiting_manual' AND (NOT json_valid(s.definition_json)
			OR COALESCE(json_extract(s.definition_json, '$.start'), json_extract(s.definition_json, '$.trigger'), '') <> 'agent_ended') THEN 'manual'
		END FROM workflow_steps s WHERE s.run_id = workflow_runs.id AND s.path = workflow_runs.current_step_id), '')`

// At what a run waits for someone to act (WorkflowRun.WaitingAt).
const (
	WorkflowWaitsAtGate       = "gate"
	WorkflowWaitsAtManualStep = "manual"
	WorkflowWaitsPaused       = "paused"
)

// workflowStepColumns are the columns of a step as WorkflowStep reads them.
const workflowStepColumns = `run_id, path, parent_path, step_id, pass, step_order, title, executor_type,
	definition_json, resolved_json, outputs_json, status, latest_attempt, error, advance_due,
	loop_state_json, wait_signals, wait_task_id, wait_slot, wait_execution_id, wait_watermark,
	wait_session_id, deadline_at, COALESCE(child_run_id, '') AS child_run_id, started_at, completed_at`

const workflowAttemptColumns = `id, run_id, path, step_id, attempt_number, executor_type, agent_session_id,
	task_id, tmux_session, agent_kind, tier, working_dir, status, error, started_at, ended_at, outputs_json`

const workflowArtifactColumns = `id, run_id, path, step_id, attempt_id, task_id, output_key, managed_path,
	original_path, media_type, size_bytes, digest, created_at`

type WorkflowRun struct {
	ID               string `db:"id" json:"id"`
	WorkflowName     string `db:"workflow_name" json:"workflow_name"`
	WorkflowTitle    string `db:"workflow_title" json:"workflow_title"`
	DefinitionSource string `db:"definition_source" json:"definition_source"`
	DefinitionDigest string `db:"definition_digest" json:"definition_digest"`
	DefinitionJSON   string `db:"definition_json" json:"definition_json"`
	InputsJSON       string `db:"inputs_json" json:"inputs_json"`
	Status           string `db:"status" json:"status"`
	// CurrentStepID is the path of the step the run is at.
	CurrentStepID    string `db:"current_step_id" json:"current_step_id"`
	TaskID           string `db:"task_id" json:"task_id,omitempty"`
	RelatedTaskID    string `db:"related_task_id" json:"related_task_id,omitempty"`
	RelatedTaskTitle string `db:"related_task_title" json:"related_task_title,omitempty"`
	// RelatedTaskKey is the key a person knows the related task by: its
	// ticket's, else its ID. The service fills it (WorkflowService.ListRuns).
	RelatedTaskKey   string `db:"-" json:"related_task_key,omitempty"`
	TriggerRequestID string `db:"trigger_request_id" json:"trigger_request_id,omitempty"`
	// ParentRunID and ParentStepPath name the workflow.run step that
	// started this run as its child (LEG-489); empty for any other run.
	ParentRunID    string `db:"parent_run_id" json:"parent_run_id,omitempty"`
	ParentStepPath string `db:"parent_step_path" json:"parent_step_path,omitempty"`
	// ParentAttempt is the number of the step's attempt that started it:
	// the three are unique together (CreateChildWorkflowRun).
	ParentAttempt int `db:"parent_attempt" json:"parent_attempt,omitempty"`
	// OutputsJSON is the run's own outputs, computed when it succeeds.
	OutputsJSON string `db:"outputs_json" json:"outputs_json,omitempty"`
	// SchemaVersion is the schema version of the definition the run runs.
	SchemaVersion int `db:"schema_version" json:"schema_version"`
	// TrialMode is TrialShadow or TrialPure for a run an eval started (a
	// child run inherits its parent's), "" for any other run. In a trial
	// each step follows its executor's shadow mode (LEG-917).
	TrialMode string `db:"trial_mode" json:"trial_mode,omitempty"`
	// VariantJSON is the variant an eval bound to the run (the service's
	// RunVariant), "" for none: applied at spawn of the steps it lists
	// (LEG-918). A child run does not inherit it.
	VariantJSON     string  `db:"variant_json" json:"variant_json,omitempty"`
	Error           string  `db:"error" json:"error,omitempty"`
	CreatedAt       string  `db:"created_at" json:"created_at"`
	StartedAt       *string `db:"started_at" json:"started_at,omitempty"`
	CompletedAt     *string `db:"completed_at" json:"completed_at,omitempty"`
	NeedsAttention  bool    `db:"-" json:"needs_attention,omitempty"`
	AttentionReason string  `db:"-" json:"attention_reason,omitempty"`
	// AttentionLastKnown says it needed the operator when last known: what
	// says so rests on a source past its budget.
	AttentionLastKnown bool `db:"-" json:"attention_last_known,omitempty"`
	// WaitingAt is what the step the run is at waits at (WorkflowWaits...),
	// "" for none: the step's own status, which does not say whether the run
	// needs the operator.
	WaitingAt string `db:"waiting_at" json:"waiting_at,omitempty"`
	// OutputWarning says, quietly, that an agent step of the run finished
	// with no output (LEG-532); the service fills it.
	OutputWarning string `db:"-" json:"output_warning,omitempty"`
	// TrialRefusals counts what a trial run's agents were refused without
	// asking (LEG-921); the service fills it on a run it shows.
	TrialRefusals int `db:"-" json:"trial_refusals,omitempty"`
	// Steps is filled by ListWorkflowRuns with WithSteps only (the runs list
	// of the API): each step's place and state, so a list of runs can say how
	// far each one is.
	Steps []WorkflowStepSummary `db:"-" json:"steps,omitempty"`
}

// WorkflowStepSummary is one step of a run as the runs list shows it.
type WorkflowStepSummary struct {
	StepID  string `db:"step_id" json:"step_id"`
	Title   string `db:"title" json:"title"`
	Status  string `db:"status" json:"status"`
	Trigger string `db:"step_trigger" json:"trigger,omitempty"`
}

// WorkflowStep is one step instance of a run, created when the run reaches
// it. Path keys it within the run: a top-level step's ID, or its scope's
// path, a slash and its ID.
type WorkflowStep struct {
	RunID      string `db:"run_id" json:"run_id"`
	Path       string `db:"path" json:"path"`
	ParentPath string `db:"parent_path" json:"parent_path,omitempty"`
	StepID     string `db:"step_id" json:"step_id"`
	// Pass is the loop pass whose scope the step is in; nil outside loops.
	Pass               *int    `db:"pass" json:"pass,omitempty"`
	StepOrder          int     `db:"step_order" json:"step_order"`
	Title              string  `db:"title" json:"title"`
	ExecutorType       string  `db:"executor_type" json:"executor_type"`
	DefinitionJSON     string  `db:"definition_json" json:"definition_json"`
	ResolvedInputsJSON string  `db:"resolved_json" json:"resolved_inputs_json"`
	OutputsJSON        string  `db:"outputs_json" json:"outputs_json"`
	Status             string  `db:"status" json:"status"`
	LatestAttempt      int     `db:"latest_attempt" json:"latest_attempt"`
	Error              string  `db:"error" json:"error,omitempty"`
	AdvanceDue         bool    `db:"advance_due" json:"advance_due,omitempty"`
	LoopStateJSON      string  `db:"loop_state_json" json:"-"`
	WaitSignals        string  `db:"wait_signals" json:"-"`
	WaitTaskID         string  `db:"wait_task_id" json:"-"`
	WaitSlot           string  `db:"wait_slot" json:"-"`
	WaitExecutionID    string  `db:"wait_execution_id" json:"-"`
	WaitWatermark      int64   `db:"wait_watermark" json:"-"`
	WaitSessionID      *int    `db:"wait_session_id" json:"-"`
	DeadlineAt         *string `db:"deadline_at" json:"deadline_at,omitempty"`
	ChildRunID         string  `db:"child_run_id" json:"child_run_id,omitempty"`
	StartedAt          *string `db:"started_at" json:"started_at,omitempty"`
	CompletedAt        *string `db:"completed_at" json:"completed_at,omitempty"`
	// OutputWarning says that this agent step finished with no output and
	// what became of its agent (LEG-532); the service fills it.
	OutputWarning string `db:"-" json:"output_warning,omitempty"`
	// TrialRefusals say, one line each, what a trial run's agent of this
	// step was refused without asking (LEG-921), from the audit log; the
	// service fills it.
	TrialRefusals []string `db:"-" json:"trial_refusals,omitempty"`
	// ErrorCode and ErrorLink are what the error of a failed or paused
	// step carries beside its text (StepFailure), read from its outputs.
	ErrorCode string `db:"-" json:"error_code,omitempty"`
	ErrorLink string `db:"-" json:"error_link,omitempty"`
	// Moot says that a stopped step's pull request no longer needs it, so
	// it does not need the operator (LEG-733); the service fills it.
	Moot bool `db:"-" json:"moot,omitempty"`
	// Captured is what a trial's step would have sent and did not, beside
	// what the primary's same step did (LEG-923); the service fills it.
	Captured *CapturedStepEffect `db:"-" json:"captured,omitempty"`
}

// CapturedStepEffect is a trial step's captured effect as its run page shows
// it: the effect (the step type), its provider, what it would have sent
// (Payload, JSON) and when, and Primary, the same step of the run it
// shadows, nil when the run shadows none or that step never ran.
type CapturedStepEffect struct {
	Effect     string             `json:"effect"`
	Provider   string             `json:"provider,omitempty"`
	Payload    json.RawMessage    `json:"payload,omitempty"`
	CapturedAt string             `json:"captured_at"`
	Primary    *PrimaryStepEffect `json:"primary,omitempty"`
}

// PrimaryStepEffect is the step of a shadow's primary run at the same path:
// what it was given (its resolved inputs: a chat message's text, its
// buttons) and what it gave back (its outputs: the message's ID).
type PrimaryStepEffect struct {
	RunID              string `json:"run_id"`
	Status             string `json:"status"`
	ResolvedInputsJSON string `json:"resolved_inputs_json,omitempty"`
	OutputsJSON        string `json:"outputs_json,omitempty"`
}

// RunTrialLink ties a shadow run and the run it shadows, through their
// trial (LEG-923): its eval, variant and state, the reason a skipped or
// unscored one has, the primary run and the shadow's run ("" for one that
// never started).
type RunTrialLink struct {
	TrialID      string `json:"trial_id"`
	Eval         string `json:"eval"`
	Variant      string `json:"variant,omitempty"`
	Status       string `json:"status"`
	Reason       string `json:"reason,omitempty"`
	PrimaryRunID string `json:"primary_run_id"`
	RunID        string `json:"run_id,omitempty"`
}

type WorkflowStepAttempt struct {
	ID    string `db:"id" json:"id"`
	RunID string `db:"run_id" json:"run_id"`
	// Path is the step instance's; StepID its ID alone.
	Path           string  `db:"path" json:"path"`
	StepID         string  `db:"step_id" json:"step_id"`
	AttemptNumber  int     `db:"attempt_number" json:"attempt_number"`
	ExecutorType   string  `db:"executor_type" json:"executor_type"`
	AgentSessionID *int    `db:"agent_session_id" json:"agent_session_id,omitempty"`
	TaskID         string  `db:"task_id" json:"task_id,omitempty"`
	TmuxSession    string  `db:"tmux_session" json:"tmux_session,omitempty"`
	AgentKind      string  `db:"agent_kind" json:"agent_kind,omitempty"`
	Tier           string  `db:"tier" json:"tier,omitempty"`
	WorkingDir     string  `db:"working_dir" json:"working_dir,omitempty"`
	Status         string  `db:"status" json:"status"`
	Error          string  `db:"error" json:"error,omitempty"`
	StartedAt      string  `db:"started_at" json:"started_at"`
	EndedAt        *string `db:"ended_at" json:"ended_at,omitempty"`
	// OutputsJSON is this attempt's own outputs, written when it ended
	// (its completion, or its failure); its step shows the latest
	// attempt's. Nil for an attempt that has not ended, or ended before
	// attempts kept theirs (not captured).
	OutputsJSON   *string `db:"outputs_json" json:"outputs_json,omitempty"`
	AgentActivity string  `db:"-" json:"agent_activity,omitempty"`
	// AgentID is the agent its session is (the session's task, with a named
	// slot's suffix): an interview's attempt keeps the run's task, not the
	// borrowed agent's. The service fills it.
	AgentID string `db:"-" json:"agent_id,omitempty"`
	// Account is the Claude account its agent launched with, "default"
	// for the default login, empty for another tool (LEG-715). The service
	// fills it.
	Account         string `db:"-" json:"account,omitempty"`
	NeedsAttention  bool   `db:"-" json:"needs_attention,omitempty"`
	AttentionReason string `db:"-" json:"attention_reason,omitempty"`
	// Resumable says Resume continues the attempt: it is suspended, or an
	// earlier Legato failed it when its agent was interrupted and that
	// agent can still be resumed. The service fills it.
	Resumable bool `db:"-" json:"resumable,omitempty"`
	// AttentionActions are the actions a step waiting on its service
	// offers: a gate's options, or a review loop's (another_pass,
	// watch_again, message, end...), the first the primary.
	AttentionActions []string `db:"-" json:"attention_actions,omitempty"`
	// AttentionSignal is the Attention signal kind of a step waiting on
	// its service that needs the operator, "" for the producer's own;
	// AttentionSteward says its loop's steward watches, so End ends the
	// steward (outcome ended) rather than a stuck review.
	AttentionSignal  string `db:"-" json:"attention_signal,omitempty"`
	AttentionSteward bool   `db:"-" json:"attention_steward,omitempty"`
	// Held says its agent gave the step's signal, and the step waits for
	// the agent's managed stop hooks to let its turn end. The service
	// fills it.
	Held *WorkflowHeld `db:"-" json:"held,omitempty"`
}

// WorkflowHeld is a held step as a run shows it.
type WorkflowHeld struct {
	// Signal is complete or finished, given at Since.
	Signal string `json:"signal"`
	Since  string `json:"since"`
	// Checking is what checks the agent's work now ("checking codeeval");
	// "" while it works on.
	Checking string `json:"checking,omitempty"`
}

type WorkflowArtifact struct {
	ID           string `db:"id" json:"id"`
	RunID        string `db:"run_id" json:"run_id"`
	Path         string `db:"path" json:"path"`
	StepID       string `db:"step_id" json:"step_id"`
	AttemptID    string `db:"attempt_id" json:"attempt_id"`
	TaskID       string `db:"task_id" json:"task_id,omitempty"`
	OutputKey    string `db:"output_key" json:"output_key"`
	ManagedPath  string `db:"managed_path" json:"managed_path"`
	OriginalPath string `db:"original_path" json:"original_path"`
	MediaType    string `db:"media_type" json:"media_type"`
	SizeBytes    int64  `db:"size_bytes" json:"size_bytes"`
	Digest       string `db:"digest" json:"digest"`
	CreatedAt    string `db:"created_at" json:"created_at"`
}

type WorkflowRunView struct {
	Run       WorkflowRun           `json:"run"`
	Steps     []WorkflowStep        `json:"steps"`
	Attempts  []WorkflowStepAttempt `json:"attempts"`
	Artifacts []WorkflowArtifact    `json:"artifacts"`
	// Details are what a step's executor says of it, by step path, such as
	// where a review loop stands; the service fills them.
	Details map[string]any `json:"details,omitempty"`
	// TriggerKind is the kind of trigger that started the run, from its
	// trigger request; empty for a run started by hand. The service fills it.
	TriggerKind string `json:"trigger_kind"`
	// ResumeTaskID is the card whose agent Resume agent starts, or sends a
	// macro to: the waiting github.pr.wait step's task, else the run's
	// task input. ResumeAgentState is that card's agent: "" with none
	// running, "running", or "waiting" while it waits on the operator.
	// CanResumeAgent says whether Resume agent is offered now. The service
	// fills them (LEG-614).
	// OutputWarnings name each of a succeeded run's declared outputs that
	// could not be resolved (LEG-489); the service fills them.
	OutputWarnings   []string `json:"output_warnings,omitempty"`
	ResumeTaskID     string   `json:"resume_task_id,omitempty"`
	ResumeAgentState string   `json:"resume_agent_state,omitempty"`
	CanResumeAgent   bool     `json:"can_resume_agent,omitempty"`
	// ShadowOf is the run a shadow run shadows (a child of a shadow: the
	// primary's child at the same step), nil for any other run; Shadows
	// are a primary's shadow trials, started or skipped. The service fills
	// them (LEG-923).
	ShadowOf *RunTrialLink  `json:"shadow_of,omitempty"`
	Shadows  []RunTrialLink `json:"shadows,omitempty"`
}

// RetitleWorkflowRun gives a run, and its task when it has one, a new title:
// a step that learns what the run is about once it starts (a review loop
// that found a stack, say).
func (s *Store) RetitleWorkflowRun(ctx context.Context, runID, title string) error {
	return withTx(ctx, s.db, func(tx *sqlx.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE workflow_runs SET workflow_title = ? WHERE id = ?`, title, runID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE tasks SET title = ? WHERE id = (SELECT task_id FROM workflow_runs WHERE id = ?)`, title, runID)
		return err
	})
}

// CreateWorkflowRun records a run and the step instances it has reached
// at its start: its top-level steps.
func (s *Store) CreateWorkflowRun(ctx context.Context, run WorkflowRun, steps []WorkflowStep) error {
	return withTx(ctx, s.db, func(tx *sqlx.Tx) error {
		return insertWorkflowRun(ctx, tx, run, steps)
	})
}

func insertWorkflowRun(ctx context.Context, tx *sqlx.Tx, run WorkflowRun, steps []WorkflowStep) error {
	if run.SchemaVersion == 0 {
		run.SchemaVersion = 1
	}
	if run.OutputsJSON == "" {
		run.OutputsJSON = "{}"
	}
	// variant_json is named only when set: tests build runs on databases
	// from before its migration.
	variantColumn, variantValue := "", ""
	if run.VariantJSON != "" {
		variantColumn, variantValue = ", variant_json", ", :variant_json"
	}
	if _, err := tx.NamedExecContext(ctx, `INSERT INTO workflow_runs
		(id, workflow_name, workflow_title, definition_source, definition_digest, definition_json, inputs_json, status, current_step_id, task_id, related_task_id, trigger_request_id, parent_run_id, parent_step_path, parent_attempt, outputs_json, schema_version, trial_mode`+variantColumn+`, error, started_at)
		VALUES (:id, :workflow_name, :workflow_title, :definition_source, :definition_digest, :definition_json, :inputs_json, :status, :current_step_id, NULLIF(:task_id,''), NULLIF(:related_task_id,''), NULLIF(:trigger_request_id,''), NULLIF(:parent_run_id,''), :parent_step_path, NULLIF(:parent_attempt, 0), :outputs_json, :schema_version, :trial_mode`+variantValue+`, :error, datetime('now'))`, run); err != nil {
		return err
	}
	for _, step := range steps {
		if err := insertWorkflowStep(ctx, tx, step); err != nil {
			return err
		}
	}
	return nil
}

// CreateChildWorkflowRun records the child run of a workflow.run step's
// attempt (run.ParentRunID, ParentStepPath and ParentAttempt), with the
// steps it reaches at its start, and links the step to it (child_run_id),
// in one transaction. When the attempt has a child already (a crash
// between creating it and marking the step waiting) nothing is written:
// it returns that child's ID, and created is false.
func (s *Store) CreateChildWorkflowRun(ctx context.Context, run WorkflowRun, steps []WorkflowStep) (string, bool, error) {
	if run.ParentRunID == "" || run.ParentStepPath == "" || run.ParentAttempt < 1 {
		return "", false, fmt.Errorf("a child run needs its parent run, step and attempt")
	}
	id, created := run.ID, true
	err := withTx(ctx, s.db, func(tx *sqlx.Tx) error {
		var existing string
		err := tx.GetContext(ctx, &existing, `SELECT id FROM workflow_runs WHERE parent_run_id = ? AND parent_step_path = ? AND parent_attempt = ?`, run.ParentRunID, run.ParentStepPath, run.ParentAttempt)
		switch {
		case err == nil:
			id, created = existing, false
		case !errors.Is(err, sql.ErrNoRows):
			return err
		default:
			if err := insertWorkflowRun(ctx, tx, run, steps); err != nil {
				return err
			}
		}
		return execOne(ctx, tx, `UPDATE workflow_steps SET child_run_id = ? WHERE run_id = ? AND path = ?`, id, run.ParentRunID, run.ParentStepPath)
	})
	if err != nil {
		return "", false, err
	}
	return id, created, nil
}

// ListChildWorkflowRuns lists the child runs a run's workflow.run steps
// started, oldest first.
func (s *Store) ListChildWorkflowRuns(ctx context.Context, parentRunID string) ([]WorkflowRun, error) {
	runs := []WorkflowRun{}
	err := s.db.SelectContext(ctx, &runs, workflowRunSelect+` WHERE parent_run_id = ? ORDER BY created_at, rowid`, parentRunID)
	return runs, err
}

// ListUncancelledChildrenOfEndedWorkflowRuns lists the child runs that have
// not ended cancelled, stopped or succeeded whose parent has ended
// cancelled or stopped: children the parent's end did not reach (LEG-489).
func (s *Store) ListUncancelledChildrenOfEndedWorkflowRuns(ctx context.Context) ([]WorkflowRun, error) {
	runs := []WorkflowRun{}
	err := s.db.SelectContext(ctx, &runs, workflowRunSelect+` WHERE status IN ('running','waiting','suspended','failed')
		AND parent_run_id IN (SELECT id FROM workflow_runs WHERE status IN ('cancelled','stopped'))
		ORDER BY created_at, rowid`)
	return runs, err
}

// SetWorkflowRunOutputs keeps a succeeded run's own outputs.
func (s *Store) SetWorkflowRunOutputs(ctx context.Context, runID, outputsJSON string) error {
	return withTx(ctx, s.db, func(tx *sqlx.Tx) error {
		return execOne(ctx, tx, `UPDATE workflow_runs SET outputs_json = ? WHERE id = ? AND status = 'succeeded'`, outputsJSON, runID)
	})
}

// CreateWorkflowSteps records step instances a run has reached, such as
// a loop pass's (LEG-490). An instance that exists already is left as it is.
func (s *Store) CreateWorkflowSteps(ctx context.Context, steps []WorkflowStep) error {
	return withTx(ctx, s.db, func(tx *sqlx.Tx) error {
		for _, step := range steps {
			if err := insertWorkflowStep(ctx, tx, step); err != nil {
				return err
			}
		}
		return nil
	})
}

func insertWorkflowStep(ctx context.Context, tx *sqlx.Tx, step WorkflowStep) error {
	if step.Path == "" {
		step.Path = step.StepID
	}
	if step.ResolvedInputsJSON == "" {
		step.ResolvedInputsJSON = "{}"
	}
	if step.OutputsJSON == "" {
		step.OutputsJSON = "{}"
	}
	if step.DefinitionJSON == "" {
		step.DefinitionJSON = "{}"
	}
	_, err := tx.NamedExecContext(ctx, `INSERT INTO workflow_steps
		(run_id, path, parent_path, step_id, pass, step_order, title, executor_type, definition_json, resolved_json, outputs_json, status, latest_attempt, error)
		VALUES (:run_id, :path, :parent_path, :step_id, :pass, :step_order, :title, :executor_type, :definition_json, :resolved_json, :outputs_json, :status, :latest_attempt, :error)
		ON CONFLICT (run_id, path) DO NOTHING`, step)
	return err
}

func (s *Store) GetWorkflowRun(ctx context.Context, id string) (*WorkflowRunView, error) {
	view := WorkflowRunView{
		Steps: make([]WorkflowStep, 0), Attempts: make([]WorkflowStepAttempt, 0), Artifacts: make([]WorkflowArtifact, 0),
	}
	if err := s.db.GetContext(ctx, &view.Run, workflowRunSelect+" WHERE id = ?", id); err != nil {
		if err == sql.ErrNoRows {
			return nil, ErrNotFound
		}
		return nil, err
	}
	// Steps by scope: the run's own steps first, then each nested scope's
	// (a loop pass's), each in order.
	if err := s.db.SelectContext(ctx, &view.Steps, "SELECT "+workflowStepColumns+" FROM workflow_steps WHERE run_id = ? ORDER BY parent_path, step_order", id); err != nil {
		return nil, err
	}
	for i := range view.Steps {
		step := &view.Steps[i]
		if step.Status != "failed" && step.Status != WorkflowStepPaused {
			continue
		}
		var failure struct {
			Code string `json:"error_code"`
			Link string `json:"error_link"`
		}
		if json.Unmarshal([]byte(step.OutputsJSON), &failure) == nil {
			step.ErrorCode, step.ErrorLink = failure.Code, failure.Link
		}
	}
	if err := s.db.SelectContext(ctx, &view.Attempts, "SELECT "+workflowAttemptColumns+" FROM workflow_step_attempts WHERE run_id = ? ORDER BY path, attempt_number", id); err != nil {
		return nil, err
	}
	if err := s.db.SelectContext(ctx, &view.Artifacts, "SELECT "+workflowArtifactColumns+" FROM workflow_artifacts WHERE run_id = ? ORDER BY created_at, id", id); err != nil {
		return nil, err
	}
	return &view, nil
}

func (s *Store) WaitWorkflowStepManual(ctx context.Context, runID, path, resolvedInputsJSON string) error {
	return withTx(ctx, s.db, func(tx *sqlx.Tx) error {
		result, err := tx.ExecContext(ctx, `UPDATE workflow_steps SET status = 'waiting_manual', resolved_json = ?, error = '' WHERE run_id = ? AND path = ? AND status = 'pending'`, resolvedInputsJSON, runID, path)
		if err != nil {
			return err
		}
		rows, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if rows != 1 {
			return ErrWorkflowStateConflict
		}
		result, err = tx.ExecContext(ctx, `UPDATE workflow_runs SET status = 'waiting' WHERE id = ? AND current_step_id = ? AND status = 'running'`, runID, path)
		if err != nil {
			return err
		}
		rows, err = result.RowsAffected()
		if err != nil {
			return err
		}
		if rows != 1 {
			return ErrWorkflowStateConflict
		}
		return nil
	})
}

func (s *Store) TriggerWorkflowStep(ctx context.Context, runID, path string) error {
	return withTx(ctx, s.db, func(tx *sqlx.Tx) error {
		result, err := tx.ExecContext(ctx, `UPDATE workflow_steps SET status = 'pending', error = '' WHERE run_id = ? AND path = ? AND status = 'waiting_manual'`, runID, path)
		if err != nil {
			return err
		}
		rows, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if rows != 1 {
			return ErrWorkflowStateConflict
		}
		result, err = tx.ExecContext(ctx, `UPDATE workflow_runs SET status = 'running' WHERE id = ? AND current_step_id = ? AND status = 'waiting'`, runID, path)
		if err != nil {
			return err
		}
		rows, err = result.RowsAffected()
		if err != nil {
			return err
		}
		if rows != 1 {
			return ErrWorkflowStateConflict
		}
		return nil
	})
}

// RecordWorkflowAttemptAgent notes on a step attempt that waits on its
// service the agent session started for it (Resume agent on a waiting
// github.pr.wait), so the step stops that agent, and no other, when it
// ends. ErrWorkflowStateConflict when the attempt no longer waits.
func (s *Store) RecordWorkflowAttemptAgent(ctx context.Context, attemptID string, session AgentSession) error {
	result, err := s.db.ExecContext(ctx, `UPDATE workflow_step_attempts SET agent_session_id = ?, tmux_session = ?, agent_kind = ?,
		tier = `+attemptTierFromExecution+` WHERE id = ? AND status = 'waiting'`, session.ID, session.TmuxSession, session.AgentKind,
		session.ExecutionID, session.ExecutionID, session.ID, attemptID)
	if err != nil {
		return err
	}
	if rows, err := result.RowsAffected(); err != nil {
		return err
	} else if rows != 1 {
		return ErrWorkflowStateConflict
	}
	return nil
}

func (s *Store) ListActiveWorkflowAgentAttemptsByTask(ctx context.Context, taskID string) ([]WorkflowStepAttempt, error) {
	attempts := []WorkflowStepAttempt{}
	err := s.db.SelectContext(ctx, &attempts, "SELECT "+workflowAttemptColumns+` FROM workflow_step_attempts
		WHERE task_id = ? AND executor_type = 'agent.run' AND status = 'waiting_agent'
		ORDER BY started_at, id`, taskID)
	return attempts, err
}

// ListWaitingWorkflowAttemptsByAgentSession includes both owned agent.run
// sessions and borrowed agent.interview sessions, whose task IDs may differ.
func (s *Store) ListWaitingWorkflowAttemptsByAgentSession(ctx context.Context, sessionID int) ([]WorkflowStepAttempt, error) {
	attempts := []WorkflowStepAttempt{}
	err := s.db.SelectContext(ctx, &attempts, "SELECT "+workflowAttemptColumns+` FROM workflow_step_attempts
  WHERE agent_session_id = ? AND status = 'waiting_agent' ORDER BY started_at,id`, sessionID)
	return attempts, err
}

func (s *Store) StartWorkflowStepAttempt(ctx context.Context, attempt WorkflowStepAttempt, resolvedInputsJSON string) error {
	if attempt.Path == "" {
		attempt.Path = attempt.StepID
	}
	return withTx(ctx, s.db, func(tx *sqlx.Tx) error {
		loop, err := concurrentParent(ctx, tx, attempt.RunID, attempt.Path)
		if err != nil {
			return err
		}
		// A scheduler that read the step before a pause, retry or terminal
		// failure must not start it from its stale snapshot.
		if err := execOne(ctx, tx, `UPDATE workflow_steps
   SET status = 'running', resolved_json = ?, latest_attempt = ?, started_at = COALESCE(started_at, datetime('now')), error = ''
   WHERE run_id = ? AND path = ? AND status IN ('pending','failed','interrupted')
     AND (? = '' OR (status='pending' AND latest_attempt=? AND EXISTS (
       SELECT 1 FROM workflow_runs r JOIN workflow_steps l ON l.run_id=r.id AND l.path=r.current_step_id
       WHERE r.id=? AND r.status='running' AND l.path=? AND json_extract(l.loop_state_json,'$.draining') IS NULL)))`,
			resolvedInputsJSON, attempt.AttemptNumber, attempt.RunID, attempt.Path, loop, attempt.AttemptNumber-1, attempt.RunID, loop); err != nil {
			return err
		}
		_, err = tx.NamedExecContext(ctx, `INSERT INTO workflow_step_attempts
			(id, run_id, path, step_id, attempt_number, executor_type, agent_session_id, task_id, tmux_session, agent_kind, tier, working_dir, status, error)
			VALUES (:id, :run_id, :path, :step_id, :attempt_number, :executor_type, :agent_session_id, :task_id, :tmux_session, :agent_kind, :tier, :working_dir, :status, :error)`, attempt)
		return err
	})
}

// CompleteWorkflowStep records a step's success and moves the run to the
// step at nextPath, or ends it succeeded when nextPath is empty.
func (s *Store) CompleteWorkflowStep(ctx context.Context, runID, path, attemptID, outputsJSON, nextPath string) error {
	return s.completeWorkflowStep(ctx, runID, path, attemptID, outputsJSON, nextPath, false)
}

// RecordWorkflowStepCompletion is CompleteWorkflowStep for a completion an
// agent reported from its own pane: the step is also marked advance due,
// for a host process to finish (or keep) its agent and start the next step
// (ClaimWorkflowAdvances).
func (s *Store) RecordWorkflowStepCompletion(ctx context.Context, runID, path, attemptID, outputsJSON, nextPath string) error {
	return s.completeWorkflowStep(ctx, runID, path, attemptID, outputsJSON, nextPath, true)
}

func (s *Store) completeWorkflowStep(ctx context.Context, runID, path, attemptID, outputsJSON, nextPath string, advanceDue bool) error {
	return withTx(ctx, s.db, func(tx *sqlx.Tx) error {
		return completeWorkflowStepTx(ctx, tx, runID, path, attemptID, outputsJSON, nextPath, advanceDue)
	})
}

// concurrentParent returns the scheduler that owns a pass step. Its
// cursor stays on the loop while each pass moves through its own rows.
func concurrentParent(ctx context.Context, tx sqlx.QueryerContext, runID, path string) (string, error) {
	loop := passLoopPath(passLoopPath(path))
	if loop == "" {
		return "", nil
	}
	var concurrent bool
	err := sqlx.GetContext(ctx, tx, &concurrent, `SELECT COALESCE(json_extract(definition_json,'$.loop.concurrency'),1)>1 FROM workflow_steps WHERE run_id=? AND path=?`, runID, loop)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil || !concurrent {
		return "", err
	}
	return loop, nil
}

func completeWorkflowStepTx(ctx context.Context, tx *sqlx.Tx, runID, path, attemptID, outputsJSON, nextPath string, advanceDue bool) error {
	{
		result, err := tx.ExecContext(ctx, `UPDATE workflow_step_attempts SET status = 'succeeded', ended_at = datetime('now'), outputs_json = ?
			WHERE id = ? AND run_id = ? AND path = ? AND status IN ('running','waiting_agent','waiting')`, outputsJSON, attemptID, runID, path)
		if err != nil {
			return err
		}
		rows, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if rows != 1 {
			return ErrWorkflowStateConflict
		}
		if err := endAttemptUsage(ctx, tx, attemptID, time.Now()); err != nil {
			return err
		}
		result, err = tx.ExecContext(ctx, `UPDATE workflow_steps SET status = 'succeeded', outputs_json = ?, completed_at = datetime('now'), error = '',
			advance_due = ?, advance_claimed_at = NULL
			WHERE run_id = ? AND path = ? AND status IN ('running','waiting_agent','waiting')`, outputsJSON, advanceDue, runID, path)
		if err != nil {
			return err
		}
		rows, err = result.RowsAffected()
		if err != nil {
			return err
		}
		if rows != 1 {
			return ErrWorkflowStateConflict
		}
		if loop, err := concurrentParent(ctx, tx, runID, path); err != nil || loop != "" {
			return err
		}
		if nextPath == "" {
			result, err = tx.ExecContext(ctx, `UPDATE workflow_runs SET status = 'succeeded', current_step_id = '', completed_at = datetime('now'), error = '' WHERE id = ? AND current_step_id = ? AND status = 'running'`, runID, path)
		} else {
			result, err = tx.ExecContext(ctx, `UPDATE workflow_runs SET current_step_id = ?, error = '' WHERE id = ? AND current_step_id = ? AND status = 'running'`, nextPath, runID, path)
		}
		if err != nil {
			return err
		}
		rows, err = result.RowsAffected()
		if err != nil {
			return err
		}
		if rows != 1 {
			return ErrWorkflowStateConflict
		}
		if nextPath == "" {
			result, err = tx.ExecContext(ctx, `UPDATE tasks SET status = 'Done', archived_at = datetime('now'), updated_at = datetime('now') WHERE id = (SELECT task_id FROM workflow_runs WHERE id = ?)`, runID)
			if err != nil {
				return err
			}
			rows, err = result.RowsAffected()
			if err != nil {
				return err
			}
			if rows != 1 {
				return ErrWorkflowStateConflict
			}
		}
		return nil
	}
}

// attemptTierFromExecution is the tier an attempt's agent was launched at,
// read from its execution (named, else the newest of its agent session):
// a step that started the agent and one that reuses it alike. Its
// arguments are the execution ID twice, then the session ID. An execution
// from before launch tiers were recorded leaves the attempt's tier as it
// was.
const attemptTierFromExecution = `COALESCE((SELECT e.launch_tier FROM executions e
	WHERE e.id = NULLIF(?, '') OR (? = '' AND e.agent_session_id = ?) ORDER BY e.started_at DESC LIMIT 1), tier)`

// MarkWorkflowStepWaiting ties a running step to the agent it waits on.
// taskID, when not empty, is the task the agent works on, which replaces the
// run's task on the attempt: an agent.run step on a card's own agent
// (LEG-540), so the attempt's agent is found on that card. An empty
// workingDir is the session's: the folder it works in (a job clone), which
// the attempt keeps after the session ends and is deleted.
func (s *Store) MarkWorkflowStepWaiting(ctx context.Context, runID, path, attemptID string, session *AgentSession, workingDir, taskID string) error {
	var sessionID any
	var tmuxName, agentKind, executionID string
	if session != nil {
		sessionID, tmuxName, agentKind, executionID = session.ID, session.TmuxSession, session.AgentKind, session.ExecutionID
		if workingDir == "" {
			workingDir = session.WorkingDir
		}
	}
	return withTx(ctx, s.db, func(tx *sqlx.Tx) error {
		result, err := tx.ExecContext(ctx, `UPDATE workflow_step_attempts SET status = 'waiting_agent', agent_session_id = ?, tmux_session = ?, agent_kind = ?, working_dir = ?, task_id = COALESCE(NULLIF(?, ''), task_id),
			tier = `+attemptTierFromExecution+` WHERE id = ? AND run_id = ? AND path = ? AND status = 'running'`, sessionID, tmuxName, agentKind, workingDir, taskID, executionID, executionID, sessionID, attemptID, runID, path)
		if err != nil {
			return err
		}
		rows, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if rows != 1 {
			return ErrWorkflowStateConflict
		}
		result, err = tx.ExecContext(ctx, `UPDATE workflow_steps SET status = 'waiting_agent' WHERE run_id = ? AND path = ? AND status = 'running'`, runID, path)
		if err != nil {
			return err
		}
		rows, err = result.RowsAffected()
		if err != nil {
			return err
		}
		if rows != 1 {
			return ErrWorkflowStateConflict
		}
		return nil
	})
}

// WaitWorkflowStepOnService parks a running step until the service that owns
// its executor completes or fails it (CompleteWorkflowStep,
// FailWorkflowStep). No agent session is tied to it, so no agent's exit ends
// it, and a restart leaves it waiting.
func (s *Store) WaitWorkflowStepOnService(ctx context.Context, runID, path, attemptID string) error {
	return withTx(ctx, s.db, func(tx *sqlx.Tx) error {
		for _, update := range []struct {
			query string
			args  []any
		}{
			{`UPDATE workflow_step_attempts SET status = 'waiting' WHERE id = ? AND run_id = ? AND path = ? AND status = 'running'`, []any{attemptID, runID, path}},
			{`UPDATE workflow_steps SET status = 'waiting' WHERE run_id = ? AND path = ? AND status = 'running'`, []any{runID, path}},
		} {
			result, err := tx.ExecContext(ctx, update.query, update.args...)
			if err != nil {
				return err
			}
			rows, err := result.RowsAffected()
			if err != nil {
				return err
			}
			if rows != 1 {
				return ErrWorkflowStateConflict
			}
		}
		return nil
	})
}

// ListWorkflowAttemptsForRuns lists every attempt of runIDs, oldest first.
func (s *Store) ListWorkflowAttemptsForRuns(ctx context.Context, runIDs []string) ([]WorkflowStepAttempt, error) {
	attempts := []WorkflowStepAttempt{}
	if len(runIDs) == 0 {
		return attempts, nil
	}
	query, args, err := sqlx.In("SELECT "+workflowAttemptColumns+` FROM workflow_step_attempts
		WHERE run_id IN (?) ORDER BY started_at, id`, runIDs)
	if err != nil {
		return nil, err
	}
	err = s.db.SelectContext(ctx, &attempts, s.db.Rebind(query), args...)
	return attempts, err
}

// ListWaitingWorkflowAttemptsByExecutor lists the attempts of one executor
// type that wait on its service, oldest first.
func (s *Store) ListWaitingWorkflowAttemptsByExecutor(ctx context.Context, executorType string) ([]WorkflowStepAttempt, error) {
	return s.ListWorkflowAttemptsByExecutor(ctx, executorType, "waiting")
}

// ListWaitingWorkflowAttemptsByExecutors lists the attempts of any of the
// executor types that wait on their service, oldest first; of two started in
// the same second, the one written first.
func (s *Store) ListWaitingWorkflowAttemptsByExecutors(ctx context.Context, executorTypes []string) ([]WorkflowStepAttempt, error) {
	var attempts []WorkflowStepAttempt
	err := s.selectIn(ctx, &attempts, "SELECT "+workflowAttemptColumns+` FROM workflow_step_attempts
		WHERE executor_type IN (?) AND status = 'waiting' ORDER BY started_at, rowid`, executorTypes)
	return attempts, err
}

// ListWorkflowAttemptsByExecutor lists the attempts of one executor type
// in one status, oldest first.
func (s *Store) ListWorkflowAttemptsByExecutor(ctx context.Context, executorType, status string) ([]WorkflowStepAttempt, error) {
	attempts := []WorkflowStepAttempt{}
	err := s.db.SelectContext(ctx, &attempts, "SELECT "+workflowAttemptColumns+` FROM workflow_step_attempts
		WHERE executor_type = ? AND status = ? ORDER BY started_at, id`, executorType, status)
	return attempts, err
}

// WorkflowStepPaused is a step that failed under on_failure: pause: the
// run waits (status waiting) at a gate with Retry, Skip and Stop.
const WorkflowStepPaused = "paused"

// What a step's failure did (StepFailure, FailWorkflowStepWith).
const (
	FailureFailed    = "fail"
	FailureContinued = "continue"
	FailurePaused    = "pause"
	// FailurePassEnded is a loop pass's step's failure under the loop's
	// on_failure continue or fail: the pass ends there, and the run goes
	// back to its loop, which decides (LEG-490).
	FailurePassEnded = "pass"
)

// StepFailure is a step's failure: its text, and the code and link an
// executor's error may carry (such as review_loop_active, and the other
// loop's run). InProcess is set by a caller that moves the run on itself
// after a continued failure; otherwise a continued step is left due an
// advance, for a host to start the next step (ClaimWorkflowAdvances).
type StepFailure struct {
	Message   string
	Code      string
	Link      string
	InProcess bool
	// Retired is set for an attempt the operator retries (a suspended
	// step's): the step fails as on_failure: fail would, whatever it says,
	// since its retry resets it at once and a continue would move the run
	// past it.
	Retired bool
	// Final fails the step, and its run, as on_failure: fail would, whatever
	// the step or its loop says: an eval trial's infrastructure failure
	// (LEG-930), which ends the trial rather than letting its run go on.
	Final bool
	// Status is the status output, failed when empty: a workflow.run step
	// whose child was cancelled or stopped says so (LEG-489).
	Status string
	// Outputs are more outputs the failure has, such as the child run's
	// run_id; they never replace status, error or error_code.
	Outputs map[string]any
	// LoopState is a failing loop's state, written over the one read in
	// the failure's own transaction (LEG-490).
	LoopState *LoopStateWrite
}

// LoopStateWrite is a loop's state as read (Old) and as it is to be (New).
type LoopStateWrite struct {
	Old, New string
}

// FailureOutputs are the outputs a failed step has: status (failed unless
// the failure says), error, error_code and, when there is one, error_link,
// with any more the failure carries.
func FailureOutputs(failure StepFailure) map[string]any {
	outputs := make(map[string]any, len(failure.Outputs)+4)
	for key, value := range failure.Outputs {
		outputs[key] = value
	}
	status := failure.Status
	if status == "" {
		status = "failed"
	}
	outputs["status"], outputs["error"], outputs["error_code"] = status, failure.Message, failure.Code
	if failure.Link != "" {
		outputs["error_link"] = failure.Link
	}
	return outputs
}

// FailWorkflowStep fails a step's attempt with errorMessage, and does
// what the step's on_failure says (FailWorkflowStepWith).
func (s *Store) FailWorkflowStep(ctx context.Context, runID, path, attemptID, errorMessage string) error {
	_, err := s.FailWorkflowStepWith(ctx, runID, path, attemptID, StepFailure{Message: errorMessage})
	return err
}

// FailWorkflowStepWith fails a step's attempt, and with it the step, whose
// outputs become the failure: status failed, error, error_code and, when
// there is one, error_link. Then the step's on_failure (in the definition
// it keeps) decides, and the result says which it did: fail (the default)
// fails the run; continue moves the run to the next step in the step's
// scope (or ends it succeeded when there is none); pause leaves the step
// paused and the run waiting.
func (s *Store) FailWorkflowStepWith(ctx context.Context, runID, path, attemptID string, failure StepFailure) (string, error) {
	encoded, _ := json.Marshal(FailureOutputs(failure))
	mode := FailureFailed
	err := withTx(ctx, s.db, func(tx *sqlx.Tx) error {
		if write := failure.LoopState; write != nil {
			if err := setLoopState(ctx, tx, runID, path, write.Old, write.New); err != nil {
				return err
			}
		}
		var step struct {
			ParentPath     string `db:"parent_path"`
			StepOrder      int    `db:"step_order"`
			DefinitionJSON string `db:"definition_json"`
		}
		if err := tx.GetContext(ctx, &step, `SELECT parent_path, step_order, definition_json FROM workflow_steps WHERE run_id = ? AND path = ?`, runID, path); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrWorkflowStateConflict
			}
			return err
		}
		var definition struct {
			OnFailure string `json:"on_failure"`
		}
		_ = json.Unmarshal([]byte(step.DefinitionJSON), &definition)
		if !failure.Retired && !failure.Final && (definition.OnFailure == FailureContinued || definition.OnFailure == FailurePaused) {
			mode = definition.OnFailure
		}
		loopPath := passLoopPath(step.ParentPath)
		if loopPath != "" && mode == FailureFailed && !failure.Retired && !failure.Final {
			// A pass's step with no on_failure of its own (or fail) fails
			// its pass, which does what the loop's on_failure says. A
			// retired attempt does neither: its Retry resets the step at
			// once, so the run must stay at it.
			policy, err := loopFailurePolicy(ctx, tx, runID, loopPath)
			if err != nil {
				return err
			}
			mode = FailurePaused
			if policy == FailureContinued || policy == FailureFailed {
				mode = FailurePassEnded
			}
		}
		if err := execOne(ctx, tx, `UPDATE workflow_step_attempts SET status = 'failed', error = ?, ended_at = datetime('now'), outputs_json = ? WHERE id = ? AND run_id = ? AND path = ? AND status IN ('running','waiting_agent','waiting','suspended')`, failure.Message, string(encoded), attemptID, runID, path); err != nil {
			return err
		}
		if err := endAttemptUsage(ctx, tx, attemptID, time.Now()); err != nil {
			return err
		}
		stepStatus := "failed"
		if mode == FailurePaused {
			stepStatus = WorkflowStepPaused
		}
		advanceDue := (mode == FailureContinued || mode == FailurePassEnded) && !failure.InProcess
		if err := execOne(ctx, tx, `UPDATE workflow_steps SET status = ?, error = ?, outputs_json = ?, completed_at = datetime('now'), advance_due = ?, advance_claimed_at = NULL WHERE run_id = ? AND path = ? AND status IN ('running','waiting_agent','waiting','suspended')`, stepStatus, failure.Message, string(encoded), advanceDue, runID, path); err != nil {
			return err
		}
		if loop, err := concurrentParent(ctx, tx, runID, path); err != nil {
			return err
		} else if loop != "" {
			return concurrentFailure(ctx, tx, runID, path, loop, mode)
		}
		switch mode {
		case FailurePaused:
			return execOne(ctx, tx, `UPDATE workflow_runs SET status = 'waiting', error = '' WHERE id = ? AND current_step_id = ? AND status IN ('running','suspended')`, runID, path)
		case FailureContinued:
			next, err := nextStepPath(ctx, tx, runID, step.ParentPath, step.StepOrder)
			if err != nil {
				return err
			}
			return moveRunPast(ctx, tx, runID, path, next, "'running','suspended'")
		case FailurePassEnded:
			return moveRunPast(ctx, tx, runID, path, loopPath, "'running','suspended'")
		}
		return execOne(ctx, tx, `UPDATE workflow_runs SET status = 'failed', error = ? WHERE id = ? AND current_step_id = ? AND status IN ('running','suspended')`, failure.Message, runID, path)
	})
	return mode, err
}

// SkipWorkflowStep skips a step: one whose if: is false, which the run
// reached (pending), or one paused after a failure, which the operator
// skips. Its outputs are missing. The run moves to nextPath, or ends
// succeeded when it is empty.
func (s *Store) SkipWorkflowStep(ctx context.Context, runID, path, nextPath string) error {
	return withTx(ctx, s.db, func(tx *sqlx.Tx) error {
		if err := execOne(ctx, tx, `UPDATE workflow_steps SET status = 'skipped', outputs_json = '{}', completed_at = datetime('now') WHERE run_id = ? AND path = ? AND status IN ('pending', 'paused')`, runID, path); err != nil {
			return err
		}
		if loop, err := concurrentParent(ctx, tx, runID, path); err != nil {
			return err
		} else if loop != "" {
			return resumeConcurrent(ctx, tx, runID, path, loop, true)
		}
		return moveRunPast(ctx, tx, runID, path, nextPath, "'running','waiting'")
	})
}

// nextStepPath is the path of the step after the one at order in its
// scope; after a loop pass's last step (or a next: loop's query, at order
// -1, before its pass's other steps are made) its loop's; "" after the
// run's last.
func nextStepPath(ctx context.Context, tx *sqlx.Tx, runID, parent string, order int) (string, error) {
	var next string
	err := tx.GetContext(ctx, &next, `SELECT path FROM workflow_steps WHERE run_id = ? AND parent_path = ? AND step_order > ? ORDER BY step_order LIMIT 1`, runID, parent, order)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && order < 0) {
		return passLoopPath(parent), nil
	}
	return next, err
}

// passLoopPath is the loop whose pass a scope is (each/2 is each's), or
// "" for the run's own steps.
func passLoopPath(parent string) string {
	if i := strings.LastIndex(parent, "/"); i >= 0 {
		return parent[:i]
	}
	return ""
}

// loopFailurePolicy is what a loop's on_failure says, from the definition
// its step row keeps: pause when it says nothing.
func loopFailurePolicy(ctx context.Context, tx *sqlx.Tx, runID, loopPath string) (string, error) {
	var definitionJSON string
	if err := tx.GetContext(ctx, &definitionJSON, `SELECT definition_json FROM workflow_steps WHERE run_id = ? AND path = ?`, runID, loopPath); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", ErrWorkflowStateConflict
		}
		return "", err
	}
	var definition struct {
		Loop struct {
			OnFailure string `json:"on_failure"`
		} `json:"loop"`
	}
	_ = json.Unmarshal([]byte(definitionJSON), &definition)
	if definition.Loop.OnFailure == "" {
		return FailurePaused, nil
	}
	return definition.Loop.OnFailure, nil
}

// AdvanceWorkflowLoop moves a run at a running loop on, from the loop's
// state it read (oldState) to newState: it makes a pass's steps and moves
// the run to current, the pass's first. A host that read another state,
// or found the run elsewhere, gets ErrWorkflowStateConflict: another got
// there first (LEG-490).
func (s *Store) AdvanceWorkflowLoop(ctx context.Context, runID, loopPath, oldState, newState string, steps []WorkflowStep, current string) error {
	return withTx(ctx, s.db, func(tx *sqlx.Tx) error {
		if err := setLoopState(ctx, tx, runID, loopPath, oldState, newState); err != nil {
			return err
		}
		for _, step := range steps {
			if err := insertWorkflowStep(ctx, tx, step); err != nil {
				return err
			}
		}
		return execOne(ctx, tx, `UPDATE workflow_runs SET current_step_id = ?, error = '' WHERE id = ? AND current_step_id = ? AND status = 'running'`, current, runID, loopPath)
	})
}

// ListWorkflowRunsAtLoops lists the running runs that are at a running
// loop: between a pass's end and the loop's next move, which a host that
// died there left undone.
func (s *Store) ListWorkflowRunsAtLoops(ctx context.Context) ([]string, error) {
	var runs []string
	err := s.db.SelectContext(ctx, &runs, `SELECT DISTINCT r.id FROM workflow_runs r
		JOIN workflow_step_attempts a ON a.run_id = r.id AND a.path = r.current_step_id
		WHERE r.status = 'running' AND a.executor_type = 'loop' AND a.status = 'running' ORDER BY r.id`)
	return runs, err
}

// SetWorkflowLoopState writes a running loop's state over the one read.
func (s *Store) SetWorkflowLoopState(ctx context.Context, runID, loopPath, oldState, newState string) error {
	return withTx(ctx, s.db, func(tx *sqlx.Tx) error {
		return setLoopState(ctx, tx, runID, loopPath, oldState, newState)
	})
}

func setLoopState(ctx context.Context, tx *sqlx.Tx, runID, loopPath, oldState, newState string) error {
	return execOne(ctx, tx, `UPDATE workflow_steps SET loop_state_json = ? WHERE run_id = ? AND path = ? AND status = 'running' AND loop_state_json = ?`, newState, runID, loopPath, oldState)
}

// EndWorkflowLoop ends a loop the run is at: its state written over the
// one read, then its step completed with its outputs, and the run moved to
// nextPath (or ended, when it is "").
func (s *Store) EndWorkflowLoop(ctx context.Context, runID, loopPath, attemptID, oldState, newState, outputsJSON, nextPath string) error {
	return withTx(ctx, s.db, func(tx *sqlx.Tx) error {
		if err := setLoopState(ctx, tx, runID, loopPath, oldState, newState); err != nil {
			return err
		}
		return completeWorkflowStepTx(ctx, tx, runID, loopPath, attemptID, outputsJSON, nextPath, false)
	})
}

// moveRunPast moves a run at path, in one of statuses, on to nextPath, or
// ends it succeeded (its task done) when nextPath is empty.
func moveRunPast(ctx context.Context, tx *sqlx.Tx, runID, path, nextPath, statuses string) error {
	if nextPath != "" {
		return execOne(ctx, tx, `UPDATE workflow_runs SET status = 'running', current_step_id = ?, error = '' WHERE id = ? AND current_step_id = ? AND status IN (`+statuses+`)`, nextPath, runID, path)
	}
	if err := execOne(ctx, tx, `UPDATE workflow_runs SET status = 'succeeded', current_step_id = '', completed_at = datetime('now'), error = '' WHERE id = ? AND current_step_id = ? AND status IN (`+statuses+`)`, runID, path); err != nil {
		return err
	}
	return execOne(ctx, tx, `UPDATE tasks SET status = 'Done', archived_at = datetime('now'), updated_at = datetime('now') WHERE id = (SELECT task_id FROM workflow_runs WHERE id = ?)`, runID)
}

// execOne runs an update that must change exactly one row:
// ErrWorkflowStateConflict otherwise.
func execOne(ctx context.Context, tx *sqlx.Tx, query string, args ...any) error {
	result, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		return err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows != 1 {
		return ErrWorkflowStateConflict
	}
	return nil
}

func (s *Store) ResetWorkflowStepForRetry(ctx context.Context, runID, path string) error {
	return withTx(ctx, s.db, func(tx *sqlx.Tx) error {
		result, err := tx.ExecContext(ctx, `UPDATE workflow_steps SET status = 'pending', error = '', outputs_json = '{}', completed_at = NULL WHERE run_id = ? AND path = ? AND status IN ('failed','interrupted','paused')`, runID, path)
		if err != nil {
			return err
		}
		rows, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if rows != 1 {
			return ErrWorkflowStateConflict
		}
		if loop, err := concurrentParent(ctx, tx, runID, path); err != nil {
			return err
		} else if loop != "" {
			return resumeConcurrent(ctx, tx, runID, path, loop, false)
		}
		// A run failed at this step, or one waiting at it paused after a
		// failure: never an earlier step that failed and was continued,
		// which the run went on past.
		result, err = tx.ExecContext(ctx, `UPDATE workflow_runs SET status = 'running', error = '', completed_at = NULL WHERE id = ? AND status IN ('failed', 'waiting') AND current_step_id = ?`, runID, path)
		if err != nil {
			return err
		}
		rows, err = result.RowsAffected()
		if err != nil {
			return err
		}
		if rows != 1 {
			return ErrWorkflowStateConflict
		}
		return nil
	})
}

func (s *Store) GetWorkflowArtifactByAttemptOutput(ctx context.Context, attemptID, outputKey string) (*WorkflowArtifact, error) {
	var artifact WorkflowArtifact
	if err := s.db.GetContext(ctx, &artifact, "SELECT "+workflowArtifactColumns+" FROM workflow_artifacts WHERE attempt_id = ? AND output_key = ?", attemptID, outputKey); err != nil {
		if err == sql.ErrNoRows {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &artifact, nil
}

func (s *Store) GetWorkflowArtifact(ctx context.Context, id string) (*WorkflowArtifact, error) {
	var artifact WorkflowArtifact
	if err := s.db.GetContext(ctx, &artifact, "SELECT "+workflowArtifactColumns+" FROM workflow_artifacts WHERE id = ?", id); err != nil {
		if err == sql.ErrNoRows {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &artifact, nil
}

func (s *Store) DeleteWorkflowArtifactsByAttempt(ctx context.Context, attemptID string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM workflow_artifacts WHERE attempt_id = ?", attemptID)
	return err
}

func (s *Store) InsertWorkflowArtifact(ctx context.Context, artifact WorkflowArtifact) error {
	if artifact.Path == "" {
		artifact.Path = artifact.StepID
	}
	_, err := s.db.NamedExecContext(ctx, insertWorkflowArtifact, artifact)
	return err
}

const insertWorkflowArtifact = `INSERT INTO workflow_artifacts
	(id, run_id, path, step_id, attempt_id, task_id, output_key, managed_path, original_path, media_type, size_bytes, digest)
	VALUES (:id, :run_id, :path, :step_id, :attempt_id, :task_id, :output_key, :managed_path, :original_path, :media_type, :size_bytes, :digest)`

// ReplaceWorkflowArtifacts records artifacts in place of all an attempt
// has, in one transaction, and returns those it replaced.
func (s *Store) ReplaceWorkflowArtifacts(ctx context.Context, attemptID string, artifacts []*WorkflowArtifact) ([]*WorkflowArtifact, error) {
	var replaced []*WorkflowArtifact
	err := withTx(ctx, s.db, func(tx *sqlx.Tx) error {
		if err := tx.SelectContext(ctx, &replaced, "SELECT "+workflowArtifactColumns+" FROM workflow_artifacts WHERE attempt_id = ?", attemptID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM workflow_artifacts WHERE attempt_id = ?", attemptID); err != nil {
			return err
		}
		for _, artifact := range artifacts {
			if _, err := tx.NamedExecContext(ctx, insertWorkflowArtifact, artifact); err != nil {
				return err
			}
		}
		return nil
	})
	return replaced, err
}

// ListWorkflowRunsByID lists the runs of the given IDs, newest first.
func (s *Store) ListWorkflowRunsByID(ctx context.Context, ids []string) ([]WorkflowRun, error) {
	var runs []WorkflowRun
	err := s.selectIn(ctx, &runs, workflowRunSelect+` WHERE id IN (?) ORDER BY created_at DESC, id DESC`, ids)
	return runs, err
}

type WorkflowRunFilter struct {
	Status       string
	WorkflowName string
	Inputs       map[string]string
	Limit        int
	// WithSteps fills each run's Steps. The runs list asks for it; callers
	// that only count or scan runs do not.
	WithSteps bool
	// Trials says which runs an eval started (a trial mode) are listed:
	// RunTrialsAll (every run, the default), RunTrialsExclude or
	// RunTrialsOnly.
	Trials string
}

// Which eval trials a runs list keeps (WorkflowRunFilter.Trials).
const (
	RunTrialsAll     = ""
	RunTrialsExclude = "exclude"
	RunTrialsOnly    = "only"
)

func (s *Store) ListWorkflowRuns(ctx context.Context, filter WorkflowRunFilter) ([]WorkflowRun, error) {
	if filter.Limit <= 0 {
		filter.Limit = 100
	}
	var runs []WorkflowRun
	query := workflowRunSelect
	args := []any{}
	conditions := []string{}
	if filter.Status != "" {
		conditions = append(conditions, "status = ?")
		args = append(args, filter.Status)
	}
	if filter.WorkflowName != "" {
		conditions = append(conditions, "workflow_name = ?")
		args = append(args, filter.WorkflowName)
	}
	switch filter.Trials {
	case RunTrialsExclude:
		conditions = append(conditions, "trial_mode = ''")
	case RunTrialsOnly:
		conditions = append(conditions, "trial_mode != ''")
	}
	keys := make([]string, 0, len(filter.Inputs))
	for key := range filter.Inputs {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		conditions = append(conditions, `CASE json_type(inputs_json, ?)
			WHEN 'true' THEN 'true'
			WHEN 'false' THEN 'false'
			ELSE CAST(json_extract(inputs_json, ?) AS TEXT)
		END = ?`)
		path := "$." + key
		args = append(args, path, path, filter.Inputs[key])
	}
	if len(conditions) > 0 {
		query += " WHERE " + strings.Join(conditions, " AND ")
	}
	query += " ORDER BY created_at DESC, id DESC LIMIT ?"
	args = append(args, filter.Limit)
	if err := s.db.SelectContext(ctx, &runs, query, args...); err != nil {
		return nil, err
	}
	if filter.WithSteps {
		if err := s.attachStepSummaries(ctx, runs); err != nil {
			return nil, err
		}
	}
	return runs, nil
}

// WorkflowAttemptInUse reports whether an attempt still runs, or the agent
// it started still does (a step that kept its agent): what a sweep of its
// scratch folder must leave alone (LEG-530).
func (s *Store) WorkflowAttemptInUse(ctx context.Context, attemptID string) (bool, error) {
	var used bool
	err := s.db.GetContext(ctx, &used, `SELECT EXISTS (
		SELECT 1 FROM workflow_step_attempts a
		LEFT JOIN agent_sessions s ON s.id = a.agent_session_id
		WHERE a.id = ? AND (a.status IN ('running', 'waiting_agent', 'waiting') OR s.status = 'running'))`, attemptID)
	return used, err
}

// ListSucceededAgentStepsWithoutArtifacts returns the agent.run and
// agent.dispatch steps of runIDs that succeeded and kept no artifact, for
// the caller to check their outputs (LEG-532).
func (s *Store) ListSucceededAgentStepsWithoutArtifacts(ctx context.Context, runIDs []string) ([]WorkflowStep, error) {
	if len(runIDs) == 0 {
		return nil, nil
	}
	query, args, err := sqlx.In(`SELECT run_id, path, step_id, title, executor_type, resolved_json, outputs_json, status
		FROM workflow_steps s
		WHERE run_id IN (?) AND status = 'succeeded' AND executor_type IN ('agent.run', 'agent.dispatch')
			AND NOT EXISTS (SELECT 1 FROM workflow_artifacts a WHERE a.run_id = s.run_id AND a.path = s.path)
		ORDER BY run_id, step_order, path`, runIDs)
	if err != nil {
		return nil, err
	}
	var steps []WorkflowStep
	err = s.db.SelectContext(ctx, &steps, s.db.Rebind(query), args...)
	return steps, err
}

// AttachWorkflowStepSummaries fills each run's Steps, as ListWorkflowRuns
// does WithSteps, for runs read another way.
func (s *Store) AttachWorkflowStepSummaries(ctx context.Context, runs []WorkflowRun) error {
	return s.attachStepSummaries(ctx, runs)
}

func (s *Store) attachStepSummaries(ctx context.Context, runs []WorkflowRun) error {
	if len(runs) == 0 {
		return nil
	}
	ids := make([]string, len(runs))
	index := make(map[string]int, len(runs))
	for i, run := range runs {
		ids[i] = run.ID
		index[run.ID] = i
	}
	// The runs list shows each run's top-level steps. A step's definition
	// says start; one kept before schema version 2 says trigger.
	query, args, err := sqlx.In(`SELECT run_id, step_id, title, status,
		COALESCE(json_extract(definition_json, '$.start'), json_extract(definition_json, '$.trigger'), '') AS step_trigger
		FROM workflow_steps WHERE run_id IN (?) AND parent_path = '' ORDER BY run_id, step_order`, ids)
	if err != nil {
		return err
	}
	var rows []struct {
		RunID string `db:"run_id"`
		WorkflowStepSummary
	}
	if err := s.db.SelectContext(ctx, &rows, s.db.Rebind(query), args...); err != nil {
		return err
	}
	for _, row := range rows {
		i := index[row.RunID]
		runs[i].Steps = append(runs[i].Steps, row.WorkflowStepSummary)
	}
	return nil
}

// CancelWorkflowRun cancels a run that has not ended, or one that failed:
// a failed run keeps what it holds (a review loop and its claims) for
// Retry, and Cancel is how the operator gives it up. A failed step keeps
// its error; ErrWorkflowStateConflict for a run that succeeded, was
// stopped or was cancelled.
func (s *Store) CancelWorkflowRun(ctx context.Context, runID, reason string) error {
	return s.endWorkflowRun(ctx, runID, "cancelled", reason)
}

// StopWorkflowRun ends a running run as stopped, its unfinished steps and
// attempts cancelled, as CancelWorkflowRun does: what a gate's Stop does
// (LEG-486).
func (s *Store) StopWorkflowRun(ctx context.Context, runID, reason string) error {
	return s.endWorkflowRun(ctx, runID, "stopped", reason)
}

// endWorkflowRun ends a running, waiting or suspended run with status
// (cancelled or stopped), or a failed one with cancelled, and cancels its
// unfinished steps and attempts.
func (s *Store) endWorkflowRun(ctx context.Context, runID, status, reason string) error {
	return withTx(ctx, s.db, func(tx *sqlx.Tx) error {
		// Only Cancel gives up a failed run; Stop is a gate's, on a run
		// that has not ended.
		result, err := tx.ExecContext(ctx, `UPDATE workflow_runs SET status = ?, error = ?, completed_at = datetime('now') WHERE id = ? AND (status IN ('running','waiting','suspended') OR (? = 'cancelled' AND status = 'failed'))`, status, reason, runID, status)
		if err != nil {
			return err
		}
		rows, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if rows != 1 {
			return ErrWorkflowStateConflict
		}
		if _, err := tx.ExecContext(ctx, `UPDATE workflow_steps SET status = 'cancelled', error = ?, completed_at = datetime('now') WHERE run_id = ? AND status IN ('pending','running','waiting_agent','waiting_manual','waiting','suspended','paused')`, reason, runID); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE workflow_step_attempts SET status = 'cancelled', error = ?, ended_at = datetime('now') WHERE run_id = ? AND status IN ('running','waiting_agent','waiting','suspended')`, reason, runID)
		return err
	})
}

// WorkflowAdvance is a recorded step whose run a host process must move
// on: the step, and the attempt that completed it.
type WorkflowAdvance struct {
	Concurrent bool
	Step       WorkflowStep
	Attempt    WorkflowStepAttempt
}

// ClaimWorkflowAdvances claims the steps whose advance is due (or, with
// runID and path, that one step only): each one no other process holds,
// or whose claim is older than stale, which a crashed process left. A
// claimed step stays due until FinishWorkflowAdvance, so a claim lost to
// a crash is taken again.
func (s *Store) ClaimWorkflowAdvances(ctx context.Context, runID, path string, stale time.Duration) ([]WorkflowAdvance, error) {
	query := "SELECT " + workflowStepColumns + " FROM workflow_steps WHERE advance_due = 1"
	args := []any{}
	if runID != "" {
		query += " AND run_id = ? AND path = ?"
		args = append(args, runID, path)
	}
	var steps []WorkflowStep
	if err := s.db.SelectContext(ctx, &steps, query+" ORDER BY completed_at, run_id, path", args...); err != nil {
		return nil, err
	}
	// A fixed width, so the times compare as text.
	const claimTime = "2006-01-02T15:04:05.000000000Z"
	cutoff := time.Now().Add(-stale).UTC().Format(claimTime)
	now := time.Now().UTC().Format(claimTime)
	var claimed []WorkflowAdvance
	for _, step := range steps {
		result, err := s.db.ExecContext(ctx, `UPDATE workflow_steps SET advance_claimed_at = ?
			WHERE run_id = ? AND path = ? AND advance_due = 1 AND (advance_claimed_at IS NULL OR advance_claimed_at < ?)`,
			now, step.RunID, step.Path, cutoff)
		if err != nil {
			return claimed, err
		}
		if rows, _ := result.RowsAffected(); rows != 1 {
			continue
		}
		var attempt WorkflowStepAttempt
		if err := s.db.GetContext(ctx, &attempt, "SELECT "+workflowAttemptColumns+` FROM workflow_step_attempts
			WHERE run_id = ? AND path = ? AND attempt_number = ?`, step.RunID, step.Path, step.LatestAttempt); err != nil {
			return claimed, fmt.Errorf("workflow step %s/%s attempt %d: %w", step.RunID, step.Path, step.LatestAttempt, err)
		}
		loop, err := concurrentParent(ctx, s.db, step.RunID, step.Path)
		if err != nil {
			return claimed, err
		}
		claimed = append(claimed, WorkflowAdvance{Step: step, Attempt: attempt, Concurrent: loop != ""})
	}
	return claimed, nil
}

// FinishWorkflowAdvance clears a claimed step's advance: its run has moved on.
func (s *Store) FinishWorkflowAdvance(ctx context.Context, runID, path string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE workflow_steps SET advance_due = 0, advance_claimed_at = NULL WHERE run_id = ? AND path = ?`, runID, path)
	return err
}

func (s *Store) UpdateWorkflowAttemptStatus(ctx context.Context, attemptID, from, to, errorMessage string) error {
	result, err := s.db.ExecContext(ctx, `UPDATE workflow_step_attempts SET status = ?, error = ?, ended_at = CASE WHEN ? IN ('failed','interrupted','cancelled','succeeded') THEN datetime('now') ELSE ended_at END WHERE id = ? AND status = ?`, to, errorMessage, to, attemptID, from)
	if err != nil {
		return err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows != 1 {
		return ErrWorkflowStateConflict
	}
	return nil
}

func withTx(ctx context.Context, db *sqlx.DB, fn func(*sqlx.Tx) error) error {
	tx, err := db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit transaction: %w", err)
	}
	return nil
}

// TasksWithMetadataText lists the tasks whose metadata has text at path
// (dotted keys), newest first.
func (s *Store) TasksWithMetadataText(ctx context.Context, path []string, value string) ([]string, error) {
	ids := []string{}
	err := s.db.SelectContext(ctx, &ids, `SELECT id FROM tasks WHERE json_extract(metadata, ?) = ? ORDER BY updated_at DESC, id DESC`,
		"$."+strings.Join(path, "."), value)
	return ids, err
}

// In-flight siblings may still finish or pause. Keep the first pause
// selected until the operator has answered it.
func concurrentFailure(ctx context.Context, tx *sqlx.Tx, runID, path, loop, mode string) error {
	if mode == FailurePassEnded {
		// Record the stop in the same transaction as the failure. A host
		// scheduling from an older loop state now loses its comparison.
		_, err := tx.ExecContext(ctx, `UPDATE workflow_steps SET loop_state_json=json_set(loop_state_json,'$.draining',?)
 WHERE run_id=? AND path=? AND json_extract(definition_json,'$.loop.on_failure')='fail'
 AND json_extract(loop_state_json,'$.draining') IS NULL`, path+" failed", runID, loop)
		return err
	}
	if mode != FailurePaused {
		return nil
	}
	return execOne(ctx, tx, `UPDATE workflow_runs SET status='waiting',
 current_step_id=CASE WHEN status='waiting' THEN current_step_id ELSE ? END
 WHERE id=? AND ((status='running' AND current_step_id=?) OR status='waiting')`, path, runID, loop)
}

// A retry or skip releases the scheduler only after the last pause.
// A conditional skip while running leaves the cursor on the loop.
func resumeConcurrent(ctx context.Context, tx *sqlx.Tx, runID, path, loop string, skip bool) error {
	var next string
	err := tx.GetContext(ctx, &next, `SELECT path FROM workflow_steps WHERE run_id=? AND status='paused' ORDER BY pass,step_order LIMIT 1`, runID)
	status := "waiting"
	if errors.Is(err, sql.ErrNoRows) {
		status, next = "running", loop
	} else if err != nil {
		return err
	}
	return execOne(ctx, tx, `UPDATE workflow_runs SET status=?,current_step_id=? WHERE id=? AND
 ((status='waiting' AND current_step_id=?) OR (? AND status='running' AND current_step_id=?))`, status, next, runID, path, skip, loop)
}
