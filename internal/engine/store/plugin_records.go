package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// PluginRecord is what one call of a plugin's store tool kept for a task
// (LEG-1042). Input is the call's JSON, each file it named replaced by the
// file's ID; Truncated is a JSON list of the pointers of strings that were
// cut.
type PluginRecord struct {
	Seq         int64  `db:"seq"`
	ID          string `db:"id"`
	Plugin      string `db:"plugin"`
	TaskID      string `db:"task_id"`
	Tool        string `db:"tool"`
	Input       string `db:"input"`
	AgentID     string `db:"agent_id"`
	ExecutionID string `db:"execution_id"`
	Branch      string `db:"branch"`
	Head        string `db:"head"`
	Truncated   string `db:"truncated"`
	CreatedAt   string `db:"created_at"`
	// Files are the files the call named, filled in when read.
	Files []PluginFile `db:"-"`
}

// PluginFile is a file a store tool's call named, copied for the task. Its
// bytes are kept outside the database, by ID.
type PluginFile struct {
	ID        string `db:"id"`
	RecordID  string `db:"record_id"`
	Plugin    string `db:"plugin"`
	TaskID    string `db:"task_id"`
	Name      string `db:"name"`
	Size      int64  `db:"size"`
	MediaType string `db:"media_type"`
	SHA256    string `db:"sha256"`
	CreatedAt string `db:"created_at"`
}

// PluginRecordLimits is what a plugin may keep for a task: records, and
// the bytes of their files.
type PluginRecordLimits struct {
	Records   int
	FileBytes int64
}

// AddPluginRecord keeps a record with its files, unless the plugin would
// then keep more than limits allow for the task (ErrPluginStoreFull). The
// record's insert takes the write lock first, so two calls cannot pass the
// checks together.
func (s *Store) AddPluginRecord(ctx context.Context, record PluginRecord, files []PluginFile, limits PluginRecordLimits) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	result, err := tx.ExecContext(ctx, `
		INSERT INTO plugin_records (id, plugin, task_id, tool, input, agent_id, execution_id, branch, head, truncated, created_at)
		SELECT ?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11
		WHERE (SELECT COUNT(*) FROM plugin_records WHERE plugin = ?2 AND task_id = ?3) < ?12`,
		record.ID, record.Plugin, record.TaskID, record.Tool, record.Input, record.AgentID, record.ExecutionID, record.Branch, record.Head,
		record.Truncated, now, limits.Records)
	if err != nil {
		return fmt.Errorf("keeping the plugin's record: %w", err)
	}
	if n, err := result.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return ErrPluginStoreFull
	}
	var adding int64
	for _, f := range files {
		adding += f.Size
	}
	var kept int64
	if err := tx.GetContext(ctx, &kept, `SELECT COALESCE(SUM(size), 0) FROM plugin_files WHERE plugin = ? AND task_id = ?`, record.Plugin, record.TaskID); err != nil {
		return err
	}
	if kept+adding > limits.FileBytes {
		return ErrPluginStoreFull
	}
	for _, f := range files {
		if _, err := tx.ExecContext(ctx, `INSERT INTO plugin_files (id, record_id, plugin, task_id, name, size, media_type, sha256, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, f.ID, record.ID, record.Plugin, record.TaskID, f.Name, f.Size, f.MediaType, f.SHA256, now); err != nil {
			return fmt.Errorf("keeping the plugin's file: %w", err)
		}
	}
	return tx.Commit()
}

const pluginRecordColumns = `seq, id, plugin, task_id, tool, input, agent_id, execution_id, branch, head, truncated, created_at`

// PluginRecords lists a plugin's records for a task, newest first, at most
// limit of them; with sinceID, only those kept after that record
// (ErrNotFound when the task has no such record).
func (s *Store) PluginRecords(ctx context.Context, plugin, taskID, sinceID string, limit int) ([]PluginRecord, error) {
	var since int64
	if sinceID != "" {
		err := s.db.GetContext(ctx, &since, `SELECT seq FROM plugin_records WHERE plugin = ? AND task_id = ? AND id = ?`, plugin, taskID, sinceID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		if err != nil {
			return nil, err
		}
	}
	records := []PluginRecord{}
	if err := s.db.SelectContext(ctx, &records, `SELECT `+pluginRecordColumns+` FROM plugin_records
		WHERE plugin = ? AND task_id = ? AND seq > ? ORDER BY seq DESC LIMIT ?`, plugin, taskID, since, limit); err != nil {
		return nil, err
	}
	return records, s.fillPluginFiles(ctx, plugin, taskID, records)
}

// PluginRecord reads one record; ErrNotFound when the task has none of
// that ID for the plugin.
func (s *Store) PluginRecord(ctx context.Context, plugin, taskID, id string) (*PluginRecord, error) {
	records := []PluginRecord{}
	if err := s.db.SelectContext(ctx, &records, `SELECT `+pluginRecordColumns+` FROM plugin_records
		WHERE plugin = ? AND task_id = ? AND id = ?`, plugin, taskID, id); err != nil {
		return nil, err
	}
	if len(records) == 0 {
		return nil, ErrNotFound
	}
	return &records[0], s.fillPluginFiles(ctx, plugin, taskID, records)
}

func (s *Store) fillPluginFiles(ctx context.Context, plugin, taskID string, records []PluginRecord) error {
	if len(records) == 0 {
		return nil
	}
	files := []PluginFile{}
	if err := s.db.SelectContext(ctx, &files, `SELECT id, record_id, plugin, task_id, name, size, media_type, sha256, created_at FROM plugin_files
		WHERE plugin = ? AND task_id = ? ORDER BY rowid`, plugin, taskID); err != nil {
		return err
	}
	byRecord := map[string][]PluginFile{}
	for _, f := range files {
		byRecord[f.RecordID] = append(byRecord[f.RecordID], f)
	}
	for i := range records {
		records[i].Files = byRecord[records[i].ID]
		if records[i].Files == nil {
			records[i].Files = []PluginFile{}
		}
	}
	return nil
}

// PluginRecordCounts counts a plugin's records for a task, by tool.
func (s *Store) PluginRecordCounts(ctx context.Context, plugin, taskID string) (map[string]int, error) {
	rows := []struct {
		Tool  string `db:"tool"`
		Count int    `db:"n"`
	}{}
	if err := s.db.SelectContext(ctx, &rows, `SELECT tool, COUNT(*) AS n FROM plugin_records WHERE plugin = ? AND task_id = ? GROUP BY tool`, plugin, taskID); err != nil {
		return nil, err
	}
	counts := map[string]int{}
	for _, r := range rows {
		counts[r.Tool] = r.Count
	}
	return counts, nil
}

// PluginFile reads a file's row; ErrNotFound when the task has none of that
// ID for the plugin.
func (s *Store) PluginFile(ctx context.Context, plugin, taskID, id string) (*PluginFile, error) {
	var f PluginFile
	err := s.db.GetContext(ctx, &f, `SELECT id, record_id, plugin, task_id, name, size, media_type, sha256, created_at FROM plugin_files
		WHERE plugin = ? AND task_id = ? AND id = ?`, plugin, taskID, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &f, nil
}

// PluginFileIDs are the IDs of every file kept, for removing the bytes of
// those that went with their task.
func (s *Store) PluginFileIDs(ctx context.Context) (map[string]bool, error) {
	ids := []string{}
	if err := s.db.SelectContext(ctx, &ids, `SELECT id FROM plugin_files`); err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(ids))
	for _, id := range ids {
		out[id] = true
	}
	return out, nil
}
