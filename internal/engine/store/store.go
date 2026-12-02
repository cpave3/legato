package store

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"
	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

const sqliteBusyTimeoutMS = 5000

var addColumnStatement = regexp.MustCompile(`(?im)^\s*ALTER\s+TABLE\s+(\w+)\s+ADD\s+COLUMN\s+(\w+)\s+([^;]+);\s*`)

// migrationFiles holds the migrations New runs, in migrations/; tests swap it
// for another build's.
var migrationFiles fs.FS = migrationsFS

var migrations = migrationNames(migrationFiles)

// timestampedName is how a migration is named since the cut-over (LEG-718):
// the UTC time it was made, then what it does.
var timestampedName = regexp.MustCompile(`^[0-9]{8}T[0-9]{6}_[a-z0-9_]+\.sql$`)

// timestampedMigration says whether name is a timestamped migration, which
// the ledger knows by name. Any other is one of the numbered migrations from
// before the cut-over, whose ledger row is its position.
func timestampedMigration(name string) bool {
	return timestampedName.MatchString(name)
}

// migrationNames lists the migrations in files in the order a new database
// applies them: the numbered ones, then the timestamped ones, each by name.
func migrationNames(files fs.FS) []string {
	entries, err := fs.ReadDir(files, "migrations")
	if err != nil {
		panic(fmt.Sprintf("reading embedded migrations: %v", err))
	}
	var numbered, timestamped []string
	for _, entry := range entries {
		switch name := entry.Name(); {
		case entry.IsDir() || !strings.HasSuffix(name, ".sql"):
		case timestampedMigration(name):
			timestamped = append(timestamped, name)
		default:
			numbered = append(numbered, name)
		}
	}
	return append(numbered, timestamped...)
}

// numberedCount is how many of the migrations are numbered.
func numberedCount() int {
	n := slices.IndexFunc(migrations, timestampedMigration)
	if n < 0 {
		return len(migrations)
	}
	return n
}

func readMigration(name string) (string, error) {
	data, err := fs.ReadFile(migrationFiles, "migrations/"+name)
	if err != nil {
		return "", fmt.Errorf("reading migration %s: %w", name, err)
	}
	return string(data), nil
}

type Store struct {
	db *sqlx.DB
}

type SchemaStatus struct {
	Current   int
	Supported int
}

// SupportedSchema is the newest schema revision this binary knows: the
// number of its migrations (SchemaStatus's Supported).
func SupportedSchema() int {
	return len(migrations)
}

// Newer says whether the database is at a schema newer than this binary
// knows: a newer Legato migrated it while this one ran.
func (s SchemaStatus) Newer() bool {
	return s.Current > s.Supported
}

func New(dbPath string) (*Store, error) {
	db, err := openChecked(dbPath)
	if err != nil {
		return nil, err
	}
	return migrateOpened(db)
}

// openChecked opens a SQLite database, creating its folder and file when
// missing, and refuses one this binary cannot migrate. It changes nothing.
func openChecked(dbPath string) (*sqlx.DB, error) {
	if err := os.MkdirAll(filepath.Dir(dbPath), 0700); err != nil {
		return nil, fmt.Errorf("creating db directory: %w", err)
	}

	db, err := sqlx.Open("sqlite", sqliteDSN(dbPath))
	if err != nil {
		return nil, fmt.Errorf("opening database: %w", err)
	}
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(4)

	if err := (&Store{db: db}).preflight(); err != nil {
		db.Close()
		return nil, fmt.Errorf("checking schema compatibility: %w", err)
	}
	return db, nil
}

// migrateOpened runs the pending migrations on a database openChecked
// opened and turns on WAL. The database is closed when it fails.
func migrateOpened(db *sqlx.DB) (*Store, error) {
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, fmt.Errorf("running migrations: %w", err)
	}
	if err := s.enableWAL(); err != nil {
		db.Close()
		return nil, err
	}

	return s, nil
}

func sqliteDSN(path string) string {
	query := url.Values{}
	query.Add("_pragma", "busy_timeout("+strconv.Itoa(sqliteBusyTimeoutMS)+")")
	query.Add("_pragma", "foreign_keys(ON)")
	query.Set("_txlock", "immediate")
	uri := url.URL{Scheme: "file", Path: path, RawQuery: query.Encode()}
	return uri.String()
}

func (s *Store) preflight() error {
	conn, err := s.db.Connx(context.Background())
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(context.Background(), "BEGIN"); err != nil {
		return err
	}
	defer conn.ExecContext(context.Background(), "ROLLBACK")
	var version int
	if err := sqlx.GetContext(context.Background(), conn, &version, "PRAGMA user_version"); err != nil {
		return err
	}
	if version > len(migrations) {
		return fmt.Errorf("database schema version %d is newer than this Legato binary supports (%d)", version, len(migrations))
	}
	var ledgerExists int
	if err := sqlx.GetContext(context.Background(), conn, &ledgerExists, `SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = 'schema_migrations'`); err != nil {
		return err
	}
	if ledgerExists == 0 {
		return checkLedgerless(version)
	}
	applied, err := validateMigrationLedger(connQueryer{conn: conn})
	ledgerVersion := len(applied)
	if err != nil {
		// A known released order is repaired by migrate; any other
		// mismatch is refused here.
		rows, readErr := readLedger(connQueryer{conn: conn})
		if _, known := matchLedgerReordering(rows); readErr != nil || !known {
			return err
		}
		ledgerVersion = len(rows)
	}
	if ledgerVersion != version {
		return fmt.Errorf("database schema markers disagree: migration ledger is %d but SQLite user_version is %d", ledgerVersion, version)
	}
	return nil
}

// checkLedgerless refuses a database with no ledger whose user_version counts
// timestamped migrations: they may be applied in any order, so a count does
// not say which.
func checkLedgerless(userVersion int) error {
	if n := numberedCount(); userVersion > n {
		return fmt.Errorf("the database has no migration ledger, and its schema version %d is past the numbered migrations (%d)", userVersion, n)
	}
	return nil
}

func (s *Store) enableWAL() error {
	var journalMode string
	if err := s.db.Get(&journalMode, "PRAGMA journal_mode"); err != nil {
		return fmt.Errorf("reading journal mode: %w", err)
	}
	if strings.EqualFold(journalMode, "wal") {
		return nil
	}
	deadline := time.Now().Add(time.Duration(sqliteBusyTimeoutMS) * time.Millisecond)
	for {
		if err := s.db.Get(&journalMode, "PRAGMA journal_mode=WAL"); err == nil {
			if !strings.EqualFold(journalMode, "wal") {
				return fmt.Errorf("enabling WAL returned journal mode %q", journalMode)
			}
			return nil
		} else if time.Now().After(deadline) || !strings.Contains(strings.ToLower(err.Error()), "locked") {
			return fmt.Errorf("enabling WAL: %w", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// closeWait bounds how long Close waits for connections still in use: a
// little longer than a statement may wait for a lock (the busy timeout).
var closeWait = 2 * time.Duration(sqliteBusyTimeoutMS) * time.Millisecond

// Close closes the database and returns once every connection is closed,
// waiting at most closeWait for connections still in use to be given back.
func (s *Store) Close() error {
	return closeDB(s.db)
}

// closeDB closes db's pool and waits until it has no open connection.
// database/sql's Close closes only the idle connections: one a goroutine
// still holds stays open until it is given back, and a statement it runs
// in the meantime makes SQLite create the -wal and -shm files again, which
// the idle connection's close had just deleted. Once the last connection
// closes they are gone, so the caller may remove the folder (LEG-654).
// It never waits past closeWait, so a connection never given back cannot
// hang shutdown.
func closeDB(db *sqlx.DB) error {
	err := db.Close()
	deadline := time.Now().Add(closeWait)
	for db.Stats().OpenConnections > 0 {
		if time.Now().After(deadline) {
			log.Printf("store: closed with %d connection(s) still in use after %v", db.Stats().OpenConnections, closeWait)
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	return err
}

// DB returns the underlying sqlx.DB for advanced queries.
func (s *Store) DB() *sqlx.DB {
	return s.db
}

func (s *Store) SchemaStatus(ctx context.Context) (SchemaStatus, error) {
	var current int
	if err := s.db.GetContext(ctx, &current, "SELECT COALESCE(MAX(version), 0) FROM schema_migrations"); err != nil {
		return SchemaStatus{}, err
	}
	return SchemaStatus{Current: current, Supported: len(migrations)}, nil
}

func (s *Store) migrate() error {
	tx, err := s.db.Beginx()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	applied, err := openLedger(tx)
	if err != nil {
		return err
	}
	version := len(applied)
	for _, name := range migrations {
		if slices.Contains(applied, name) {
			continue
		}
		version++
		if err := applyMigration(tx, name); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO schema_migrations(version, name) VALUES (?, ?)`, version, name); err != nil {
			return fmt.Errorf("recording migration %s: %w", name, err)
		}
		if _, err := tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", version)); err != nil {
			return err
		}
	}

	return tx.Commit()
}

// openLedger returns the migrations the database's ledger records, oldest
// first, in the caller's transaction. It repairs a known reordering, and
// makes the ledger of a database from before there was one.
func openLedger(tx migrationExecer) ([]string, error) {
	var ledgerExists int
	if err := tx.Get(&ledgerExists, `SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = 'schema_migrations'`); err != nil {
		return nil, err
	}
	if ledgerExists == 0 {
		return bootstrapLedger(tx)
	}
	if err := repairLedgerReordering(tx); err != nil {
		return nil, fmt.Errorf("repairing migration ledger: %w", err)
	}
	applied, err := validateMigrationLedger(tx)
	if err != nil {
		return nil, err
	}
	var userVersion int
	if err := tx.Get(&userVersion, "PRAGMA user_version"); err != nil {
		return nil, err
	}
	if userVersion != len(applied) {
		return nil, fmt.Errorf("database schema markers disagree: migration ledger is %d but SQLite user_version is %d", len(applied), userVersion)
	}
	return applied, nil
}

// bootstrapLedger makes the ledger of a database that has none: its
// user_version counts the numbered migrations it ran.
func bootstrapLedger(tx migrationExecer) ([]string, error) {
	var userVersion int
	if err := tx.Get(&userVersion, "PRAGMA user_version"); err != nil {
		return nil, err
	}
	if err := checkLedgerless(userVersion); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`CREATE TABLE schema_migrations (
		version INTEGER PRIMARY KEY,
		name TEXT NOT NULL,
		applied_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
	)`); err != nil {
		return nil, fmt.Errorf("creating migration ledger: %w", err)
	}
	applied := migrations[:userVersion]
	for i, name := range applied {
		if _, err := tx.Exec(`INSERT INTO schema_migrations(version, name) VALUES (?, ?)`, i+1, name); err != nil {
			return nil, fmt.Errorf("bootstrapping migration ledger: %w", err)
		}
	}
	return applied, nil
}

// applyMigration runs one migration in the caller's transaction. It records
// nothing in the ledger.
func applyMigration(tx migrationExecer, name string) error {
	data, err := readMigration(name)
	if err != nil {
		return err
	}
	sqlText, err := prepareMigration(tx, name, data)
	if err != nil {
		return fmt.Errorf("preparing migration %s: %w", name, err)
	}
	if _, err := tx.Exec(sqlText); err != nil {
		return fmt.Errorf("executing migration %s: %w", name, err)
	}
	if want, edits := triggerSchemaEdits[name]; edits {
		return refreshTriggerSchema(tx, name, want)
	}
	return nil
}

// refreshTriggerSchema makes the connection read the schema afresh after a
// migration that edits workflow_trigger_requests' text through
// writable_schema, and checks that the edit (want) is there.
func refreshTriggerSchema(tx migrationExecer, name, want string) error {
	var tableSQL string
	err := tx.Get(&tableSQL, `SELECT sql FROM sqlite_schema WHERE type = 'table' AND name = 'workflow_trigger_requests'`)
	if err != nil && err != sql.ErrNoRows {
		return fmt.Errorf("validating migration %s: %w", name, err)
	}
	if !strings.Contains(tableSQL, "CHECK (status IN") {
		return nil
	}
	if !strings.Contains(tableSQL, want) {
		return fmt.Errorf("migration %s did not update workflow trigger status constraint", name)
	}
	var schemaVersion int
	if err := tx.Get(&schemaVersion, `PRAGMA schema_version`); err != nil {
		return fmt.Errorf("reading schema version after migration %s: %w", name, err)
	}
	if _, err := tx.Exec(`PRAGMA schema_version = ` + fmt.Sprint(schemaVersion+1)); err != nil {
		return fmt.Errorf("refreshing schema after migration %s: %w", name, err)
	}
	return nil
}

// oldReviewTableMigrations made or changed handoff_review*, which the loop
// record replaced (LEG-606).
var oldReviewTableMigrations = map[string]bool{
	"090_handoff_reviews.sql": true, "091_handoff_review_items.sql": true, "092_handoff_review_polling.sql": true,
	"093_handoff_review_checks.sql": true, "127_handoff_review_pr_event.sql": true, "138_review_pr_checkout.sql": true,
	"143_review_pass_attempt.sql": true, "145_review_answer_marker.sql": true, "147_review_pass_post_attempts.sql": true,
}

type migrationQueryer interface {
	Select(dest any, query string, args ...any) error
	Get(dest any, query string, args ...any) error
}

type connQueryer struct {
	conn *sqlx.Conn
}

func (q connQueryer) Select(dest any, query string, args ...any) error {
	return sqlx.SelectContext(context.Background(), q.conn, dest, query, args...)
}

func (q connQueryer) Get(dest any, query string, args ...any) error {
	return sqlx.GetContext(context.Background(), q.conn, dest, query, args...)
}

// validateMigrationLedger returns the names the ledger records, oldest first,
// and refuses a ledger this binary's migrations cannot have written. A
// numbered migration's row is its position. The timestamped ones follow in
// the order they were applied, which is not always their name order (a branch
// merged late), so they are matched by name (LEG-718).
func validateMigrationLedger(queryer migrationQueryer) ([]string, error) {
	var rows []struct {
		Version int    `db:"version"`
		Name    string `db:"name"`
	}
	if err := queryer.Select(&rows, `SELECT version, name FROM schema_migrations ORDER BY version`); err != nil {
		return nil, err
	}
	numbered := numberedCount()
	applied := make([]string, 0, len(rows))
	for i, row := range rows {
		version := i + 1
		if version > len(migrations) {
			return nil, fmt.Errorf("migration ledger version %d is newer than this Legato binary supports (%d)", row.Version, len(migrations))
		}
		if row.Version != version {
			return nil, fmt.Errorf("migration ledger entry %d is invalid: got version %d name %q, want version %d", version, row.Version, row.Name, version)
		}
		if i < numbered {
			if row.Name != migrations[i] {
				return nil, fmt.Errorf("migration ledger entry %d is invalid: got version %d name %q, want version %d name %q", version, row.Version, row.Name, version, migrations[i])
			}
		} else if !slices.Contains(migrations[numbered:], row.Name) {
			return nil, fmt.Errorf("migration ledger entry %d is %q, which this Legato binary does not know: the database was migrated by a newer Legato, or by one built from another branch", version, row.Name)
		} else if slices.Contains(applied, row.Name) {
			return nil, fmt.Errorf("migration ledger entry %d is invalid: it records %q again", version, row.Name)
		}
		applied = append(applied, row.Name)
	}
	return applied, nil
}

// agentSessionMigrations alter agent_sessions, which a legacy database built
// in part may lack.
var agentSessionMigrations = []string{
	"075_agent_session_sandboxed.sql",
	"097_agent_native_off.sql",
	"110_agent_background_jobs.sql",
	"112_chimera_subagents.sql",
	"117_agent_docker_host_network.sql",
	"121_agent_background_shells.sql",
	"175_agent_sessions_hook_gate.sql",
	"178_agent_sessions_turn_ended.sql",
	"20261130T130942_agent_session_progress.sql",
}

func prepareMigration(queryer migrationQueryer, name, migrationSQL string) (string, error) {
	if oldReviewTableMigrations[name] {
		// Replayed after the old review tables were dropped (migration
		// _review_loop_old_tables.sql), a migration that made or changed
		// them leaves them gone.
		var dropped int
		if err := queryer.Get(&dropped, `SELECT (SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'review_loops')
			- (SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'handoff_reviews')`); err != nil {
			return "", err
		}
		if dropped == 1 {
			var kept []string
			for _, statement := range strings.SplitAfter(migrationSQL, ";\n") {
				if !strings.Contains(statement, "handoff_review") {
					kept = append(kept, statement)
				}
			}
			return strings.Join(kept, ""), nil
		}
	}
	if name == "035_review_passes.sql" {
		migrationSQL = strings.Replace(migrationSQL, "CREATE TABLE review_passes (", "CREATE TABLE IF NOT EXISTS review_passes (", 1)
		migrationSQL = strings.Replace(migrationSQL, "CREATE TABLE review_pass_plans (", "CREATE TABLE IF NOT EXISTS review_pass_plans (", 1)
		migrationSQL = strings.Replace(migrationSQL, "INSERT INTO review_passes ", "INSERT OR IGNORE INTO review_passes ", 1)
		migrationSQL = strings.Replace(migrationSQL, "DROP INDEX idx_review_steps_commit;", "DROP INDEX IF EXISTS idx_review_steps_commit;", 1)
		migrationSQL = strings.ReplaceAll(migrationSQL, "CREATE INDEX idx_review_", "CREATE INDEX IF NOT EXISTS idx_review_")
	}
	if name == "170_review_brief_questions.sql" {
		// A legacy database built in part may lack review_transcript (its
		// tours came before it): the brief question's column goes with the
		// table, and the rest still runs.
		var has int
		if err := queryer.Get(&has, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'review_transcript'`); err != nil {
			return "", err
		}
		if has == 0 {
			migrationSQL = strings.Replace(migrationSQL, "ALTER TABLE review_transcript ADD COLUMN brief_item_id TEXT NOT NULL DEFAULT '';", "", 1)
		}
	}
	if name == "091_handoff_review_items.sql" {
		// A legacy database rebuilt from parts may hold the column already.
		var has int
		if err := queryer.Get(&has, `SELECT COUNT(*) FROM pragma_table_info('handoff_reviews') WHERE name = 'delivered_pass'`); err != nil {
			return "", err
		}
		if has > 0 {
			migrationSQL = strings.Replace(migrationSQL, "ALTER TABLE handoff_reviews ADD COLUMN delivered_pass INTEGER NOT NULL DEFAULT 0;", "", 1)
		}
	}
	if name == "125_workflow_trigger_events.sql" {
		// A legacy database built in part may lack the table, or hold some
		// of the columns: each statement runs where it still applies.
		var tables int
		if err := queryer.Get(&tables, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'workflow_trigger_requests'`); err != nil {
			return "", err
		}
		var statements []string
		for _, statement := range strings.SplitAfter(migrationSQL, ";\n") {
			if tables == 0 && strings.Contains(statement, "workflow_trigger_requests") {
				continue
			}
			if column, ok := strings.CutPrefix(strings.TrimSpace(lastLine(statement)), "ALTER TABLE workflow_trigger_requests ADD COLUMN "); ok {
				var has int
				if err := queryer.Get(&has, `SELECT COUNT(*) FROM pragma_table_info('workflow_trigger_requests') WHERE name = ?`, strings.Fields(column)[0]); err != nil {
					return "", err
				}
				if has > 0 {
					continue
				}
			}
			statements = append(statements, statement)
		}
		migrationSQL = strings.Join(statements, "")
	}
	if name == "089_agent_slots.sql" {
		// A legacy database built in part has some of these tables or
		// columns only: each statement runs where its source exists.
		exists := func(query string, args ...any) (bool, error) {
			var n int
			err := queryer.Get(&n, query, args...)
			return n > 0, err
		}
		table := func(name string) (bool, error) {
			return exists(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, name)
		}
		var statements []string
		for _, statement := range strings.SplitAfter(migrationSQL, ";\n") {
			var need bool
			var err error
			switch {
			case strings.Contains(statement, "ALTER TABLE agent_sessions"):
				need, err = table("agent_sessions")
			case func() bool { has, _ := table("tasks"); return !has }():
				// Without tasks there is no resume record to key.
				need = false
			case strings.Contains(statement, "chimera_session_id"):
				need, err = exists(`SELECT COUNT(*) FROM pragma_table_info('tasks') WHERE name = 'chimera_session_id'`)
			case strings.Contains(statement, "FROM task_native_sessions") || strings.Contains(statement, "DROP TABLE task_native_sessions"):
				need, err = table("task_native_sessions")
			default:
				need = true
			}
			if err != nil {
				return "", err
			}
			if need {
				statements = append(statements, statement)
			}
		}
		migrationSQL = strings.Join(statements, "")
	}
	if name == "133_agent_conversation_workspace.sql" {
		// A legacy database built in part may have no tasks to read the
		// workspace from; the column is still added.
		var n int
		if err := queryer.Get(&n, `SELECT COUNT(*) FROM pragma_table_info('tasks') WHERE name = 'workspace_id'`); err != nil {
			return "", err
		}
		if n == 0 {
			migrationSQL, _, _ = strings.Cut(migrationSQL, "UPDATE agent_conversations SET workspace_id")
		}
	}
	if name == "131_agent_conversations.sql" {
		// A legacy database built in part may lack what the backfill reads;
		// without it there is nothing to backfill.
		for _, column := range [][2]string{
			{"tasks", "ephemeral"}, {"tasks", "kind"}, {"task_native_sessions", "slot"},
			{"executions", "working_dir"}, {"job_clones", "removed_at"}, {"agent_sessions", "status"},
		} {
			var n int
			if err := queryer.Get(&n, `SELECT COUNT(*) FROM pragma_table_info(?) WHERE name = ?`, column[0], column[1]); err != nil {
				return "", err
			}
			if n == 0 {
				migrationSQL, _, _ = strings.Cut(migrationSQL, "-- Backfill:")
				break
			}
		}
	}
	if strings.HasSuffix(name, "_plan_kinds_critic_comments.sql") {
		// A legacy database built in part may have no plans: nothing to
		// change.
		var tables int
		if err := queryer.Get(&tables, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name IN ('plans', 'plan_comments')`); err != nil {
			return "", err
		}
		if tables != 2 {
			return "", nil
		}
	}
	if name == "060_review_hunk_note_metadata.sql" {
		var tables int
		if err := queryer.Get(&tables, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'review_hunk_notes'`); err != nil {
			return "", err
		}
		if tables == 0 {
			return "", nil
		}
	}
	if name == "103_reeve_peers.sql" {
		var n int
		if err := queryer.Get(&n, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'integration_tokens'`); err != nil {
			return "", err
		}
		if n == 0 {
			migrationSQL = strings.Replace(migrationSQL, `UPDATE integration_tokens SET scopes = '["handoff","reeve"]' WHERE kind = 'main' AND scopes = '["handoff"]';`, "", 1)
		}
	}
	if name == "101_reeve.sql" {
		var n int
		if err := queryer.Get(&n, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'tasks'`); err != nil {
			return "", err
		}
		if n == 0 {
			migrationSQL = strings.Replace(migrationSQL, "ALTER TABLE tasks ADD COLUMN kind TEXT NOT NULL DEFAULT '';", "", 1)
		}
	}
	if name == "100_approval_verified.sql" {
		// A legacy database built in part may lack either table.
		var kept []string
		for _, statement := range strings.SplitAfter(migrationSQL, ";\n") {
			table := ""
			if strings.Contains(statement, "ALTER TABLE approval_requests") {
				table = "approval_requests"
			} else if strings.Contains(statement, "ALTER TABLE credential_audit") {
				table = "credential_audit"
			}
			if table != "" {
				var n int
				if err := queryer.Get(&n, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, table); err != nil {
					return "", err
				}
				if n == 0 {
					continue
				}
			}
			kept = append(kept, statement)
		}
		migrationSQL = strings.Join(kept, "")
	}
	if name == "098_settings.sql" {
		// A legacy database built in part may have no instance values to
		// move: the table is made, and nothing is copied.
		var tables int
		if err := queryer.Get(&tables, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'instance_values'`); err != nil {
			return "", err
		}
		if tables == 0 {
			migrationSQL = migrationSQL[:strings.Index(migrationSQL, "-- The tint, the update mode")]
		}
	}
	if slices.Contains(agentSessionMigrations, name) {
		var tables int
		if err := queryer.Get(&tables, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'agent_sessions'`); err != nil {
			return "", err
		}
		if tables == 0 {
			return "", nil
		}
	}
	if strings.HasSuffix(name, "_review_items_per_loop.sql") {
		// A legacy database built in part may have no tasks or review
		// tables: rebuilding the review tables there would fail on their
		// foreign keys, and there is nothing to move.
		var tables int
		if err := queryer.Get(&tables, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name IN ('tasks', 'handoffs', 'handoff_reviews', 'handoff_review_passes', 'handoff_review_findings', 'handoff_review_items')`); err != nil {
			return "", err
		}
		if tables != 6 {
			return "", nil
		}
	}
	if strings.HasSuffix(name, "_review_loop_conversion.sql") {
		// A legacy database built in part may lack what the conversion
		// reads: the record's new columns are still added, and nothing is
		// converted.
		var tables int
		if err := queryer.Get(&tables, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name IN ('tasks', 'handoffs', 'handoff_reviews',
			'handoff_review_passes', 'handoff_review_prs', 'handoff_review_findings', 'handoff_review_items', 'handoff_review_poll_pages',
			'workflow_runs', 'workflow_steps')`); err != nil {
			return "", err
		}
		if tables != 10 {
			migrationSQL, _, _ = strings.Cut(migrationSQL, "-- The conversion.")
		}
	}
	if strings.HasSuffix(name, "_review_loop_old_tables.sql") {
		// A legacy database built in part may have no tasks: the tables
		// still go, and there is no metadata to clear.
		var tables int
		if err := queryer.Get(&tables, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'tasks'`); err != nil {
			return "", err
		}
		if tables == 0 {
			migrationSQL, _, _ = strings.Cut(migrationSQL, "-- The run caller's record")
		}
	}
	migrationSQL, err := withoutMissingWorkflowTables(queryer, name, migrationSQL)
	if err != nil {
		return "", err
	}
	if name == "135_workflow_steps.sql" {
		// A legacy database built in part may have no workflow tables to
		// move.
		var tables int
		if err := queryer.Get(&tables, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name IN ('workflow_runs', 'workflow_step_runs', 'workflow_step_attempts', 'workflow_artifacts')`); err != nil {
			return "", err
		}
		if tables != 4 {
			return "", nil
		}
	}
	if name == "065_document_images.sql" {
		// One statement for each table, and a database from before plans or
		// reviews has none of them to change.
		var kept []string
		for _, statement := range strings.Split(migrationSQL, "\n") {
			fields := strings.Fields(statement)
			if len(fields) < 3 {
				continue
			}
			var tables int
			if err := queryer.Get(&tables, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, fields[2]); err != nil {
				return "", err
			}
			if tables > 0 {
				kept = append(kept, statement)
			}
		}
		migrationSQL = strings.Join(kept, "\n")
	}
	if name == "059_attention_signal_kind.sql" {
		var attentionTables int
		if err := queryer.Get(&attentionTables, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'attention_items'`); err != nil {
			return "", err
		}
		if attentionTables == 0 {
			return "", nil
		}
	}
	if name == "057_remote_description.sql" {
		var taskTables, descriptionColumns int
		if err := queryer.Get(&taskTables, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'tasks'`); err != nil {
			return "", err
		}
		if taskTables == 0 {
			return "", nil
		}
		if err := queryer.Get(&descriptionColumns, `SELECT COUNT(*) FROM pragma_table_info('tasks') WHERE name IN ('description', 'description_md')`); err != nil {
			return "", err
		}
		if descriptionColumns != 2 {
			migrationSQL = strings.Replace(migrationSQL, `UPDATE tasks
SET remote_description_md = description_md,
    description = '',
    description_md = ''
WHERE provider IS NOT NULL;`, "", 1)
		}
	}
	var checkErr error
	filtered := addColumnStatement.ReplaceAllStringFunc(migrationSQL, func(statement string) string {
		matches := addColumnStatement.FindStringSubmatch(statement)
		if len(matches) != 4 {
			return statement
		}
		compatible, err := existingColumnMatches(queryer, name, matches[1], matches[2], matches[3])
		if err != nil {
			checkErr = err
			return statement
		}
		if compatible {
			return ""
		}
		return statement
	})
	return filtered, checkErr
}

// withoutMissingWorkflowTables is a migration without what changes the
// workflow tables, for a legacy database built in part that has none.
func withoutMissingWorkflowTables(queryer migrationQueryer, name, migrationSQL string) (string, error) {
	tables := []string{"workflow_runs"}
	// What of the migration is kept without them.
	kept := ""
	switch {
	case strings.HasSuffix(name, "_workflow_child_runs.sql"), strings.HasSuffix(name, "_workflow_runs_by_name.sql"):
	case strings.HasSuffix(name, "_work_links.sql"):
		tables = append(tables, "workflow_step_attempts", "executions")
		kept, _, _ = strings.Cut(migrationSQL, "-- Which runs name a task")
	default:
		return migrationSQL, nil
	}
	for _, table := range tables {
		var found int
		if err := queryer.Get(&found, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, table); err != nil {
			return "", err
		}
		if found == 0 {
			return kept, nil
		}
	}
	return migrationSQL, nil
}

func existingColumnMatches(queryer migrationQueryer, migration, table, column, definition string) (bool, error) {
	var columns []struct {
		Name       string  `db:"name"`
		Type       string  `db:"type"`
		NotNull    int     `db:"notnull"`
		DefaultVal *string `db:"dflt_value"`
	}
	if err := queryer.Select(&columns, fmt.Sprintf(`SELECT name, type, "notnull", dflt_value FROM pragma_table_info(%q) WHERE name = ?`, table), column); err != nil {
		return false, err
	}
	if len(columns) == 0 {
		return false, nil
	}
	upper := strings.ToUpper(strings.Join(strings.Fields(definition), " "))
	wantType := strings.Fields(upper)[0]
	wantNotNull := strings.Contains(upper, " NOT NULL")
	wantDefault := ""
	if index := strings.Index(upper, " DEFAULT "); index >= 0 {
		wantDefault = strings.Fields(upper[index+len(" DEFAULT "):])[0]
	}
	gotDefault := ""
	if columns[0].DefaultVal != nil {
		gotDefault = strings.ToUpper(*columns[0].DefaultVal)
	}
	compatible := strings.EqualFold(columns[0].Type, wantType) && (columns[0].NotNull != 0) == wantNotNull && gotDefault == wantDefault
	if migration == "048_workflow_trigger_definition.sql" && table == "workflow_trigger_requests" && column == "definition_json" {
		compatible = strings.EqualFold(columns[0].Type, "TEXT") && columns[0].NotNull != 0 && (gotDefault == "" || gotDefault == wantDefault)
	}
	if !compatible {
		return false, fmt.Errorf("existing column %s.%s is incompatible with migration definition %q", table, column, definition)
	}
	return true, nil
}

// Task CRUD

func (s *Store) CreateTask(ctx context.Context, t Task) error {
	_, err := s.db.NamedExecContext(ctx, `
		INSERT INTO tasks (id, title, description, description_md, remote_description_md, status,
			priority, sort_order, provider, remote_id, remote_meta, metadata,
			workspace_id, ephemeral, swarm_working_dir, task_group, created_at, updated_at)
		VALUES (:id, :title, :description, :description_md, :remote_description_md, :status,
			:priority, :sort_order, :provider, :remote_id, :remote_meta, :metadata,
			:workspace_id, :ephemeral, :swarm_working_dir, :task_group, :created_at, :updated_at)`, t)
	return err
}

// SetTaskChimeraSessionID records the main slot's Chimera session, the one
// the task resumes.
func (s *Store) SetTaskChimeraSessionID(ctx context.Context, taskID, sessionID string) error {
	return s.SetChimeraResumeInSlot(ctx, taskID, SlotMain, sessionID)
}

func (s *Store) GetTask(ctx context.Context, id string) (*Task, error) {
	var t Task
	err := s.db.GetContext(ctx, &t, "SELECT * FROM tasks WHERE id = ?", id)
	if err == sql.ErrNoRows {
		return nil, ErrNotFound
	}
	return &t, err
}

// ErrNotFound is returned when a record is not found.
var ErrNotFound = fmt.Errorf("not found")

// ErrConflict is returned when persisted state no longer matches a requested mutation.
var ErrConflict = fmt.Errorf("state conflict")

func (s *Store) ListTasksByStatus(ctx context.Context, status string) ([]Task, error) {
	var tasks []Task
	err := s.db.SelectContext(ctx, &tasks,
		"SELECT * FROM tasks WHERE status = ? AND archived_at IS NULL AND ephemeral = 0 ORDER BY "+boardOrder, status)
	return tasks, err
}

// UpdateTaskFromProvider updates only provider-owned and synchronized fields so
// concurrent edits to Legato-owned task details cannot be overwritten.
func (s *Store) UpdateTaskFromProvider(ctx context.Context, t Task) error {
	_, err := s.db.NamedExecContext(ctx, `
		UPDATE tasks SET title = :title, remote_description_md = :remote_description_md,
			status = :status, priority = :priority, remote_meta = :remote_meta,
			updated_at = :updated_at
		WHERE id = :id`, t)
	return err
}

// UpdateTaskRemoteMeta updates provider synchronization metadata without
// rewriting locally owned task fields.
func (s *Store) UpdateTaskRemoteMeta(ctx context.Context, taskID string, remoteMeta *string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE tasks SET remote_meta = ?, updated_at = datetime('now') WHERE id = ?`, remoteMeta, taskID)
	return err
}

// UpdateTask writes a task's fields back. It leaves sort_order alone: a card's place in its column is written only by
// the moves (RecordTaskTransition) and PlaceTask, so an edit made from a copy
// read before the card was placed does not put it back.
func (s *Store) UpdateTask(ctx context.Context, t Task) error {
	_, err := s.db.NamedExecContext(ctx, `
		UPDATE tasks SET
			title = :title, description = :description, description_md = :description_md,
			remote_description_md = :remote_description_md,
			status = :status, priority = :priority,
			provider = :provider, remote_id = :remote_id, remote_meta = :remote_meta,
			metadata = COALESCE(:metadata, tasks.metadata), workspace_id = :workspace_id, swarm_working_dir = :swarm_working_dir,
			task_group = :task_group, updated_at = :updated_at
		WHERE id = :id`, t)
	return err
}

// SetTaskSwarmWorkingDir sets the working directory associated with a swarm
// rooted at this task. Use nil to clear.
// SetTaskWorktree atomically replaces the durable worktree metadata for a task.
// A nil worktree clears all fields.
func (s *Store) SetTaskWorktree(ctx context.Context, taskID string, worktree *TaskWorktree) error {
	var primaryDir, path, branch, baseBranch any
	if worktree != nil {
		primaryDir = worktree.PrimaryDir
		path = worktree.Path
		branch = worktree.Branch
		baseBranch = worktree.BaseBranch
	}
	result, err := s.db.ExecContext(ctx, `
		UPDATE tasks SET worktree_primary_dir = ?, worktree_path = ?,
			worktree_branch = ?, worktree_base_branch = ?, updated_at = datetime('now')
		WHERE id = ?`, primaryDir, path, branch, baseBranch, taskID)
	if err != nil {
		return err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) SetTaskSwarmWorkingDir(ctx context.Context, taskID string, workingDir *string) error {
	result, err := s.db.ExecContext(ctx,
		"UPDATE tasks SET swarm_working_dir = ?, updated_at = datetime('now') WHERE id = ?",
		workingDir, taskID)
	if err != nil {
		return err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		return ErrNotFound
	}
	return nil
}

// lastLine is a statement's last non-empty line: comments come before it.
func lastLine(statement string) string {
	lines := strings.Split(strings.TrimSpace(statement), "\n")
	return lines[len(lines)-1]
}

// triggerSchemaEdits are the migrations that edit workflow_trigger_requests'
// text, each with what the edited text must hold.
var triggerSchemaEdits = map[string]string{
	"058_workflow_trigger_confirmation.sql": "'waiting_confirmation'",
	"124_workflow_trigger_held.sql":         "'held'",
}

func (s *Store) DeleteTask(ctx context.Context, id string) error {
	return withTx(ctx, s.db, func(tx *sqlx.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE workflow_runs SET related_task_id = NULL WHERE related_task_id = ?`, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE workflow_runs SET trigger_request_id = NULL
			WHERE trigger_request_id IN (
				SELECT r.id
				FROM workflow_trigger_requests r
				JOIN task_transitions t ON t.id = r.transition_id
				WHERE t.task_id = ?
			)`, id); err != nil {
			return err
		}
		// Agent UI items are keyed by the agent's own task identity, which is
		// a sub-task ID for a swarm worker, so no foreign key removes them.
		if _, err := tx.ExecContext(ctx, `
			DELETE FROM agent_ui_items WHERE task_id = ?
				OR task_id IN (SELECT id FROM swarm_subtasks WHERE parent_task_id = ?)`, id, id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "DELETE FROM tasks WHERE id = ?", id)
		return err
	})
}

// UpsertTask inserts a task or updates it if it already exists.
func (s *Store) UpsertTask(ctx context.Context, t Task) error {
	_, err := s.db.NamedExecContext(ctx, `
		INSERT INTO tasks (id, title, description, description_md, remote_description_md, status,
			priority, sort_order, provider, remote_id, remote_meta, metadata,
			workspace_id, ephemeral, swarm_working_dir, created_at, updated_at)
		VALUES (:id, :title, :description, :description_md, :remote_description_md, :status,
			:priority, :sort_order, :provider, :remote_id, :remote_meta, :metadata,
			:workspace_id, :ephemeral, :swarm_working_dir, :created_at, :updated_at)
		ON CONFLICT(id) DO UPDATE SET
			title = :title, description = :description, description_md = :description_md,
			remote_description_md = :remote_description_md,
			status = :status, priority = :priority, sort_order = :sort_order,
			provider = :provider, remote_id = :remote_id, remote_meta = :remote_meta,
			metadata = COALESCE(:metadata, tasks.metadata), workspace_id = :workspace_id,
			swarm_working_dir = :swarm_working_dir,
			updated_at = :updated_at`, t)
	return err
}

// ListAllTasks returns all tasks in the store.
func (s *Store) ListAllTasks(ctx context.Context) ([]Task, error) {
	var tasks []Task
	err := s.db.SelectContext(ctx, &tasks, "SELECT * FROM tasks ORDER BY id")
	return tasks, err
}

// ListTaskIDs returns all task IDs in the store.
func (s *Store) ListTaskIDs(ctx context.Context) ([]string, error) {
	var ids []string
	err := s.db.SelectContext(ctx, &ids, "SELECT id FROM tasks ORDER BY id")
	return ids, err
}

// WorkspaceView represents a workspace filter for task queries.
type WorkspaceView struct {
	Kind        WorkspaceViewKind
	WorkspaceID int // only used when Kind == ViewWorkspace
}

type WorkspaceViewKind int

const (
	ViewAll WorkspaceViewKind = iota
	ViewUnassigned
	ViewWorkspace
)

const WorkflowWorkspaceName = "Workflows"

// ListTasksByStatusAndWorkspace returns tasks filtered by status and workspace view.
func (s *Store) ListTasksByStatusAndWorkspace(ctx context.Context, status string, view WorkspaceView) ([]Task, error) {
	var tasks []Task
	switch view.Kind {
	case ViewAll:
		err := s.db.SelectContext(ctx, &tasks, `
			SELECT tasks.* FROM tasks
			LEFT JOIN workspaces ON workspaces.id = tasks.workspace_id
			WHERE tasks.status = ? AND tasks.archived_at IS NULL AND tasks.ephemeral = 0
				AND (workspaces.name IS NULL OR workspaces.name <> ?)
			ORDER BY `+boardOrder, status, WorkflowWorkspaceName)
		return tasks, err
	case ViewUnassigned:
		err := s.db.SelectContext(ctx, &tasks,
			"SELECT * FROM tasks WHERE status = ? AND workspace_id IS NULL AND archived_at IS NULL AND ephemeral = 0 ORDER BY "+boardOrder, status)
		return tasks, err
	case ViewWorkspace:
		err := s.db.SelectContext(ctx, &tasks,
			"SELECT * FROM tasks WHERE status = ? AND workspace_id = ? AND archived_at IS NULL AND ephemeral = 0 ORDER BY "+boardOrder, status, view.WorkspaceID)
		return tasks, err
	default:
		return s.ListTasksByStatus(ctx, status)
	}
}

// UpdateTaskWorkspace sets the workspace_id for a task.
func (s *Store) UpdateTaskWorkspace(ctx context.Context, taskID string, workspaceID *int) error {
	_, err := s.db.ExecContext(ctx,
		"UPDATE tasks SET workspace_id = ?, updated_at = datetime('now') WHERE id = ?",
		workspaceID, taskID)
	return err
}

// CreateEphemeralTask creates a lightweight ephemeral task row for backing an agent session.
// It generates an 8-char ID, sets ephemeral=1, and uses the first column as status.
func (s *Store) CreateEphemeralTask(ctx context.Context, title string) (string, error) {
	// Get first column for default status
	var status string
	mappings, err := s.ListColumnMappings(ctx)
	if err != nil || len(mappings) == 0 {
		status = "Backlog" // fallback
	} else {
		status = mappings[0].ColumnName
	}

	id := GenerateTaskID()
	now := "datetime('now')"
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO tasks (id, title, description, description_md, remote_description_md, status,
			priority, sort_order, ephemeral, created_at, updated_at)
		VALUES (?, ?, '', '', '', ?, '', 0, 1, `+now+`, `+now+`)`,
		id, title, status)
	if err != nil {
		return "", fmt.Errorf("creating ephemeral task: %w", err)
	}
	return id, nil
}

// Workspace CRUD

func (s *Store) CreateWorkspace(ctx context.Context, w Workspace) (int, error) {
	result, err := s.db.NamedExecContext(ctx, `
		INSERT INTO workspaces (name, color, sort_order)
		VALUES (:name, :color, :sort_order)`, w)
	if err != nil {
		return 0, err
	}
	id, err := result.LastInsertId()
	return int(id), err
}

func (s *Store) GetWorkspace(ctx context.Context, id int) (*Workspace, error) {
	var w Workspace
	err := s.db.GetContext(ctx, &w, "SELECT * FROM workspaces WHERE id = ?", id)
	if err == sql.ErrNoRows {
		return nil, ErrNotFound
	}
	return &w, err
}

func (s *Store) ListWorkspaces(ctx context.Context) ([]Workspace, error) {
	var workspaces []Workspace
	err := s.db.SelectContext(ctx, &workspaces,
		"SELECT * FROM workspaces ORDER BY sort_order ASC, name ASC")
	return workspaces, err
}

// EnsureWorkspace inserts a workspace if it doesn't exist by name, or updates color/sort_order if it does.
func (s *Store) EnsureWorkspace(ctx context.Context, w Workspace) (int, error) {
	_, err := s.db.NamedExecContext(ctx, `
		INSERT INTO workspaces (name, color, sort_order)
		VALUES (:name, :color, :sort_order)
		ON CONFLICT(name) DO UPDATE SET
			color = :color, sort_order = :sort_order`, w)
	if err != nil {
		return 0, err
	}
	var id int
	if err := s.db.GetContext(ctx, &id, `SELECT id FROM workspaces WHERE name = ?`, w.Name); err != nil {
		return 0, err
	}
	return id, nil
}

// Column Mapping CRUD

func (s *Store) CreateColumnMapping(ctx context.Context, m ColumnMapping) error {
	_, err := s.db.NamedExecContext(ctx, `
		INSERT INTO column_mappings (column_name, remote_statuses, remote_transition, sort_order)
		VALUES (:column_name, :remote_statuses, :remote_transition, :sort_order)`, m)
	return err
}

func (s *Store) ListColumnMappings(ctx context.Context) ([]ColumnMapping, error) {
	var mappings []ColumnMapping
	err := s.db.SelectContext(ctx, &mappings,
		"SELECT * FROM column_mappings ORDER BY sort_order ASC")
	return mappings, err
}

func (s *Store) UpdateColumnMapping(ctx context.Context, m ColumnMapping) error {
	_, err := s.db.NamedExecContext(ctx, `
		UPDATE column_mappings SET
			column_name = :column_name, remote_statuses = :remote_statuses,
			remote_transition = :remote_transition, sort_order = :sort_order
		WHERE id = :id`, m)
	return err
}

func (s *Store) DeleteColumnMapping(ctx context.Context, id int) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM column_mappings WHERE id = ?", id)
	return err
}

// Sync Log

func (s *Store) InsertSyncLog(ctx context.Context, entry SyncLogEntry) error {
	_, err := s.db.NamedExecContext(ctx, `
		INSERT INTO sync_log (task_id, action, detail)
		VALUES (:task_id, :action, :detail)`, entry)
	return err
}

func (s *Store) ListSyncLogs(ctx context.Context, taskID string) ([]SyncLogEntry, error) {
	var entries []SyncLogEntry
	err := s.db.SelectContext(ctx, &entries,
		"SELECT * FROM sync_log WHERE task_id = ? ORDER BY created_at DESC, id DESC", taskID)
	return entries, err
}

// ArchiveTask sets archived_at for a single task.
func (s *Store) ArchiveTask(ctx context.Context, id string) error {
	result, err := s.db.ExecContext(ctx,
		"UPDATE tasks SET archived_at = datetime('now') WHERE id = ? AND archived_at IS NULL", id)
	if err != nil {
		return err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		// Check if task exists at all
		if _, err := s.GetTask(ctx, id); err != nil {
			return err
		}
		// Task exists but already archived — no-op
	}
	return nil
}

func (s *Store) ListArchivedTasks(ctx context.Context) ([]Task, error) {
	var tasks []Task
	err := s.db.SelectContext(ctx, &tasks, "SELECT * FROM tasks WHERE archived_at IS NOT NULL ORDER BY archived_at DESC, id")
	return tasks, err
}

func (s *Store) RestoreTask(ctx context.Context, id, status string) error {
	result, err := s.db.ExecContext(ctx,
		"UPDATE tasks SET archived_at = NULL, status = ?, updated_at = datetime('now') WHERE id = ? AND archived_at IS NOT NULL", status, id)
	if err != nil {
		return err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		return ErrNotFound
	}
	return nil
}

// SetCodeContext atomically replaces the durable repository context for a task.
func (s *Store) SetCodeContext(ctx context.Context, taskID string, codeContext *CodeContext) error {
	raw, err := MarshalCodeContext(codeContext)
	if err != nil {
		return err
	}
	result, err := s.db.ExecContext(ctx,
		"UPDATE tasks SET code_context = ?, updated_at = datetime('now') WHERE id = ?", raw, taskID)
	if err != nil {
		return err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		return ErrNotFound
	}
	return nil
}

// UpdatePRMeta sets the pr_meta JSON field for a task.
func (s *Store) UpdatePRMeta(ctx context.Context, taskID string, prMeta *string) error {
	result, err := s.db.ExecContext(ctx,
		"UPDATE tasks SET pr_meta = ?, updated_at = datetime('now') WHERE id = ?",
		prMeta, taskID)
	if err != nil {
		return err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		return ErrNotFound
	}
	return nil
}

// ListPRSyncCandidates returns tasks eligible for background GitHub synchronization.
func (s *Store) ListPRSyncCandidates(ctx context.Context) ([]Task, error) {
	var tasks []Task
	err := s.db.SelectContext(ctx, &tasks,
		"SELECT * FROM tasks WHERE archived_at IS NULL AND ephemeral = 0 ORDER BY id")
	return tasks, err
}

// ArchiveTasksByStatus archives all non-archived tasks with the given status,
// except those away on a worker.
func (s *Store) ArchiveTasksByStatus(ctx context.Context, status string) (int64, error) {
	result, err := s.db.ExecContext(ctx,
		`UPDATE tasks SET archived_at = datetime('now') WHERE status = ? AND archived_at IS NULL
			AND id NOT IN (SELECT task_id FROM away_tasks WHERE state = 'away' AND closed_at IS NULL)
			AND id NOT IN (SELECT task_id FROM handoffs WHERE closed_at IS NULL)`, status)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}
