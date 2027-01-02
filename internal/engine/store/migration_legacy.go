package store

import (
	"slices"
	"strings"
)

// A legacyFix adapts one migration to the database it meets: replayed after
// later migrations, or on a legacy database built in part. fix returns the
// migration to run; with done, it runs as it is, and nothing after it (not
// even the skip of columns already there) applies.
type legacyFix struct {
	applies func(name string) bool
	fix     func(q migrationQueryer, name, migrationSQL string) (out string, done bool, err error)
}

// legacyFixes are applied in this order, each to the migrations it names.
var legacyFixes = []legacyFix{
	{func(name string) bool { return oldReviewTableMigrations[name] }, withoutDroppedReviewTables},
	{named("035_review_passes.sql"), reviewPassesIfNotExists},
	{named("170_review_brief_questions.sql"), briefQuestionsWithoutTranscript},
	{named("091_handoff_review_items.sql"), handoffReviewItemsWithoutDeliveredPass},
	{named("125_workflow_trigger_events.sql"), triggerEventsWhereTheyApply},
	{named("089_agent_slots.sql"), agentSlotsWhereSourcesExist},
	{named("133_agent_conversation_workspace.sql"), conversationWorkspaceWithoutTasks},
	{named("131_agent_conversations.sql"), conversationsWithoutBackfillSources},
	{suffixed("_antigravity_agent_kind.sql"), agentKindsWhereTablesAreShaped},
	{suffixed("_pi_agent_kind.sql"), agentKindsWhereTablesAreShaped},
	{suffixed("_quaver_agent_kind.sql"), agentKindsWhereTablesAreShaped},
	{suffixed("_plan_kinds_critic_comments.sql"), onlyWithTables("plans", "plan_comments")},
	// A legacy database built in part may lack a table a trial's facts
	// add a column to (LEG-908).
	{suffixed("_trial_facts.sql"), withoutStatementUnlessTable("workflow_step_attempts", "ALTER TABLE workflow_step_attempts ADD COLUMN outputs_json TEXT;")},
	{suffixed("_trial_facts.sql"), withoutStatementUnlessTable("plans", "ALTER TABLE plans ADD COLUMN execution_id TEXT;")},
	{suffixed("_trial_facts.sql"), withoutStatementUnlessTable("plan_revisions", "ALTER TABLE plan_revisions ADD COLUMN execution_id TEXT;")},
	{suffixed("_trial_facts.sql"), withoutStatementUnlessTable("executions", "ALTER TABLE executions ADD COLUMN launch_tier TEXT;\nALTER TABLE executions ADD COLUMN tool_version TEXT;")},
	// Nor executions, or the sessions an execution's slot is read from
	// (LEG-1052).
	{suffixed("_execution_slot.sql"), onlyWithTables("executions")},
	{suffixed("_execution_slot.sql"), beforeUnlessTables("-- The backfill.", "agent_sessions")},
	// Nor the attempts a spawn under a run's variant is recorded on
	// (LEG-924).
	{suffixed("_attempt_spawn.sql"), onlyWithTables("workflow_step_attempts")},
	{named("060_review_hunk_note_metadata.sql"), onlyWithTables("review_hunk_notes")},
	{named("103_reeve_peers.sql"), withoutStatementUnlessTable("integration_tokens",
		`UPDATE integration_tokens SET scopes = '["handoff","reeve"]' WHERE kind = 'main' AND scopes = '["handoff"]';`)},
	{named("101_reeve.sql"), withoutStatementUnlessTable("tasks", "ALTER TABLE tasks ADD COLUMN kind TEXT NOT NULL DEFAULT '';")},
	{named("100_approval_verified.sql"), approvalVerifiedWhereTablesExist},
	{named("098_settings.sql"), settingsWithoutInstanceValues},
	{func(name string) bool { return slices.Contains(agentSessionMigrations, name) }, onlyWithTables("agent_sessions")},
	// Without tasks or the review tables, rebuilding the review tables
	// would fail on their foreign keys, and there is nothing to move.
	{suffixed("_review_items_per_loop.sql"), onlyWithTables("tasks", "handoffs", "handoff_reviews", "handoff_review_passes", "handoff_review_findings", "handoff_review_items")},
	// Without what the conversion reads, the record's new columns are still
	// added, and nothing is converted.
	{suffixed("_review_loop_conversion.sql"), beforeUnlessTables("-- The conversion.", "tasks", "handoffs", "handoff_reviews",
		"handoff_review_passes", "handoff_review_prs", "handoff_review_findings", "handoff_review_items", "handoff_review_poll_pages",
		"workflow_runs", "workflow_steps")},
	// Without tasks, the tables still go, and there is no metadata to clear.
	{suffixed("_review_loop_old_tables.sql"), beforeUnlessTables("-- The run caller's record", "tasks")},
	{func(string) bool { return true }, func(q migrationQueryer, name, migrationSQL string) (string, bool, error) {
		out, err := withoutMissingWorkflowTables(q, name, migrationSQL)
		return out, false, err
	}},
	{named("135_workflow_steps.sql"), onlyWithTables("workflow_runs", "workflow_step_runs", "workflow_step_attempts", "workflow_artifacts")},
	{named("065_document_images.sql"), documentImagesWhereTablesExist},
	{named("059_attention_signal_kind.sql"), onlyWithTables("attention_items")},
	// A legacy database built in part may lack workspaces entirely.
	{suffixed("_workspace_name_key.sql"), onlyWithTables("workspaces")},
	{named("057_remote_description.sql"), remoteDescriptionWhereColumnsExist},
}

func named(migration string) func(string) bool {
	return func(name string) bool { return name == migration }
}

func suffixed(suffix string) func(string) bool {
	return func(name string) bool { return strings.HasSuffix(name, suffix) }
}

// countTables is how many of tables the database has.
func countTables(q migrationQueryer, tables ...string) (int, error) {
	args := make([]any, len(tables))
	for i, table := range tables {
		args[i] = table
	}
	var n int
	err := q.Get(&n, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name IN (?`+strings.Repeat(", ?", len(tables)-1)+`)`, args...)
	return n, err
}

func hasTable(q migrationQueryer, table string) (bool, error) {
	n, err := countTables(q, table)
	return n > 0, err
}

func hasColumn(q migrationQueryer, table, column string) (bool, error) {
	var n int
	err := q.Get(&n, `SELECT COUNT(*) FROM pragma_table_info(?) WHERE name = ?`, table, column)
	return n > 0, err
}

// onlyWithTables runs a migration only on a database with every one of
// tables, and nothing otherwise.
func onlyWithTables(tables ...string) func(migrationQueryer, string, string) (string, bool, error) {
	return func(q migrationQueryer, _, migrationSQL string) (string, bool, error) {
		n, err := countTables(q, tables...)
		if err != nil {
			return "", false, err
		}
		if n != len(tables) {
			return "", true, nil
		}
		return migrationSQL, false, nil
	}
}

// beforeUnlessTables keeps a migration up to marker on a database without
// every one of tables.
func beforeUnlessTables(marker string, tables ...string) func(migrationQueryer, string, string) (string, bool, error) {
	return func(q migrationQueryer, _, migrationSQL string) (string, bool, error) {
		n, err := countTables(q, tables...)
		if err != nil {
			return "", false, err
		}
		if n != len(tables) {
			migrationSQL, _, _ = strings.Cut(migrationSQL, marker)
		}
		return migrationSQL, false, nil
	}
}

// withoutStatementUnlessTable drops statement from a migration on a
// database without table.
func withoutStatementUnlessTable(table, statement string) func(migrationQueryer, string, string) (string, bool, error) {
	return func(q migrationQueryer, _, migrationSQL string) (string, bool, error) {
		has, err := hasTable(q, table)
		if err != nil {
			return "", false, err
		}
		if !has {
			migrationSQL = strings.Replace(migrationSQL, statement, "", 1)
		}
		return migrationSQL, false, nil
	}
}

// withoutDroppedReviewTables: replayed after the old review tables were
// dropped (migration _review_loop_old_tables.sql), a migration that made or
// changed them leaves them gone.
func withoutDroppedReviewTables(q migrationQueryer, _, migrationSQL string) (string, bool, error) {
	var dropped int
	if err := q.Get(&dropped, `SELECT (SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'review_loops')
			- (SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'handoff_reviews')`); err != nil {
		return "", false, err
	}
	if dropped != 1 {
		return migrationSQL, false, nil
	}
	var kept []string
	for _, statement := range strings.SplitAfter(migrationSQL, ";\n") {
		if !strings.Contains(statement, "handoff_review") {
			kept = append(kept, statement)
		}
	}
	return strings.Join(kept, ""), true, nil
}

func reviewPassesIfNotExists(_ migrationQueryer, _, migrationSQL string) (string, bool, error) {
	migrationSQL = strings.Replace(migrationSQL, "CREATE TABLE review_passes (", "CREATE TABLE IF NOT EXISTS review_passes (", 1)
	migrationSQL = strings.Replace(migrationSQL, "CREATE TABLE review_pass_plans (", "CREATE TABLE IF NOT EXISTS review_pass_plans (", 1)
	migrationSQL = strings.Replace(migrationSQL, "INSERT INTO review_passes ", "INSERT OR IGNORE INTO review_passes ", 1)
	migrationSQL = strings.Replace(migrationSQL, "DROP INDEX idx_review_steps_commit;", "DROP INDEX IF EXISTS idx_review_steps_commit;", 1)
	migrationSQL = strings.ReplaceAll(migrationSQL, "CREATE INDEX idx_review_", "CREATE INDEX IF NOT EXISTS idx_review_")
	return migrationSQL, false, nil
}

// briefQuestionsWithoutTranscript: a legacy database built in part may lack
// review_transcript (its tours came before it): the brief question's column
// goes with the table, and the rest still runs.
func briefQuestionsWithoutTranscript(q migrationQueryer, name, migrationSQL string) (string, bool, error) {
	return withoutStatementUnlessTable("review_transcript", "ALTER TABLE review_transcript ADD COLUMN brief_item_id TEXT NOT NULL DEFAULT '';")(q, name, migrationSQL)
}

// handoffReviewItemsWithoutDeliveredPass: a legacy database rebuilt from
// parts may hold the column already.
func handoffReviewItemsWithoutDeliveredPass(q migrationQueryer, _, migrationSQL string) (string, bool, error) {
	has, err := hasColumn(q, "handoff_reviews", "delivered_pass")
	if err != nil {
		return "", false, err
	}
	if has {
		migrationSQL = strings.Replace(migrationSQL, "ALTER TABLE handoff_reviews ADD COLUMN delivered_pass INTEGER NOT NULL DEFAULT 0;", "", 1)
	}
	return migrationSQL, false, nil
}

// triggerEventsWhereTheyApply: a legacy database built in part may lack the
// table, or hold some of the columns: each statement runs where it still
// applies.
func triggerEventsWhereTheyApply(q migrationQueryer, _, migrationSQL string) (string, bool, error) {
	tableThere, err := hasTable(q, "workflow_trigger_requests")
	if err != nil {
		return "", false, err
	}
	var statements []string
	for _, statement := range strings.SplitAfter(migrationSQL, ";\n") {
		if !tableThere && strings.Contains(statement, "workflow_trigger_requests") {
			continue
		}
		if column, ok := strings.CutPrefix(strings.TrimSpace(lastLine(statement)), "ALTER TABLE workflow_trigger_requests ADD COLUMN "); ok {
			has, err := hasColumn(q, "workflow_trigger_requests", strings.Fields(column)[0])
			if err != nil {
				return "", false, err
			}
			if has {
				continue
			}
		}
		statements = append(statements, statement)
	}
	return strings.Join(statements, ""), false, nil
}

// agentSlotsWhereSourcesExist: a legacy database built in part has some of
// these tables or columns only: each statement runs where its source exists.
func agentSlotsWhereSourcesExist(q migrationQueryer, _, migrationSQL string) (string, bool, error) {
	var statements []string
	for _, statement := range strings.SplitAfter(migrationSQL, ";\n") {
		need, err := agentSlotsStatementNeeded(q, statement)
		if err != nil {
			return "", false, err
		}
		if need {
			statements = append(statements, statement)
		}
	}
	return strings.Join(statements, ""), false, nil
}

func agentSlotsStatementNeeded(q migrationQueryer, statement string) (bool, error) {
	if strings.Contains(statement, "ALTER TABLE agent_sessions") {
		return hasTable(q, "agent_sessions")
	}
	if tasks, _ := hasTable(q, "tasks"); !tasks {
		// Without tasks there is no resume record to key.
		return false, nil
	}
	switch {
	case strings.Contains(statement, "chimera_session_id"):
		return hasColumn(q, "tasks", "chimera_session_id")
	case strings.Contains(statement, "FROM task_native_sessions") || strings.Contains(statement, "DROP TABLE task_native_sessions"):
		return hasTable(q, "task_native_sessions")
	}
	return true, nil
}

// conversationWorkspaceWithoutTasks: a legacy database built in part may
// have no tasks to read the workspace from; the column is still added.
func conversationWorkspaceWithoutTasks(q migrationQueryer, _, migrationSQL string) (string, bool, error) {
	has, err := hasColumn(q, "tasks", "workspace_id")
	if err != nil {
		return "", false, err
	}
	if !has {
		migrationSQL, _, _ = strings.Cut(migrationSQL, "UPDATE agent_conversations SET workspace_id")
	}
	return migrationSQL, false, nil
}

// conversationsWithoutBackfillSources: a legacy database built in part may
// lack what the backfill reads; without it there is nothing to backfill.
func conversationsWithoutBackfillSources(q migrationQueryer, _, migrationSQL string) (string, bool, error) {
	for _, column := range [][2]string{
		{"tasks", "ephemeral"}, {"tasks", "kind"}, {"task_native_sessions", "slot"},
		{"executions", "working_dir"}, {"job_clones", "removed_at"}, {"agent_sessions", "status"},
	} {
		has, err := hasColumn(q, column[0], column[1])
		if err != nil {
			return "", false, err
		}
		if !has {
			migrationSQL, _, _ = strings.Cut(migrationSQL, "-- Backfill:")
			break
		}
	}
	return migrationSQL, false, nil
}

// approvalVerifiedWhereTablesExist: a legacy database built in part may lack
// either table.
func approvalVerifiedWhereTablesExist(q migrationQueryer, _, migrationSQL string) (string, bool, error) {
	var kept []string
	for _, statement := range strings.SplitAfter(migrationSQL, ";\n") {
		table := ""
		if strings.Contains(statement, "ALTER TABLE approval_requests") {
			table = "approval_requests"
		} else if strings.Contains(statement, "ALTER TABLE credential_audit") {
			table = "credential_audit"
		}
		if table != "" {
			has, err := hasTable(q, table)
			if err != nil {
				return "", false, err
			}
			if !has {
				continue
			}
		}
		kept = append(kept, statement)
	}
	return strings.Join(kept, ""), false, nil
}

// settingsWithoutInstanceValues: a legacy database built in part may have no
// instance values to move: the table is made, and nothing is copied.
func settingsWithoutInstanceValues(q migrationQueryer, _, migrationSQL string) (string, bool, error) {
	has, err := hasTable(q, "instance_values")
	if err != nil {
		return "", false, err
	}
	if !has {
		migrationSQL = migrationSQL[:strings.Index(migrationSQL, "-- The tint, the update mode")]
	}
	return migrationSQL, false, nil
}

// documentImagesWhereTablesExist: one statement for each table, and a
// database from before plans or reviews has none of them to change.
func documentImagesWhereTablesExist(q migrationQueryer, _, migrationSQL string) (string, bool, error) {
	var kept []string
	for _, statement := range strings.Split(migrationSQL, "\n") {
		fields := strings.Fields(statement)
		if len(fields) < 3 {
			continue
		}
		has, err := hasTable(q, fields[2])
		if err != nil {
			return "", false, err
		}
		if has {
			kept = append(kept, statement)
		}
	}
	return strings.Join(kept, "\n"), false, nil
}

// remoteDescriptionWhereColumnsExist runs on a database with tasks only, and
// moves descriptions only where both columns are there.
func remoteDescriptionWhereColumnsExist(q migrationQueryer, _, migrationSQL string) (string, bool, error) {
	tasks, err := hasTable(q, "tasks")
	if err != nil {
		return "", false, err
	}
	if !tasks {
		return "", true, nil
	}
	var descriptionColumns int
	if err := q.Get(&descriptionColumns, `SELECT COUNT(*) FROM pragma_table_info('tasks') WHERE name IN ('description', 'description_md')`); err != nil {
		return "", false, err
	}
	if descriptionColumns != 2 {
		migrationSQL = strings.Replace(migrationSQL, `UPDATE tasks
SET remote_description_md = description_md,
    description = '',
    description_md = ''
WHERE provider IS NOT NULL;`, "", 1)
	}
	return migrationSQL, false, nil
}

// agentKindsWhereTablesAreShaped makes again only the tables a legacy
// database built in part has in the shape the migration copies: the resume
// records with their slot (089), the session history with its workspace and
// its runs' sandbox (131 to 133).
func agentKindsWhereTablesAreShaped(q migrationQueryer, _, migrationSQL string) (string, bool, error) {
	head, history, found := strings.Cut(migrationSQL, "-- The session history.")
	if !found {
		return migrationSQL, false, nil
	}
	preamble, records, _ := strings.Cut(head, "-- The resume records.")
	out := preamble
	slot, err := hasColumn(q, "task_native_sessions", "slot")
	if err != nil {
		return "", false, err
	}
	if slot {
		out += records
	}
	workspace, err := hasColumn(q, "agent_conversations", "workspace_id")
	if err != nil {
		return "", false, err
	}
	sandboxed, err := hasColumn(q, "agent_conversation_runs", "sandboxed")
	if err != nil {
		return "", false, err
	}
	if workspace && sandboxed {
		out += history
	}
	return out, false, nil
}
