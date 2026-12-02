package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// PluginStates is the enabled state the operator set for each plugin, by
// folder name. A plugin missing from it was never set.
func (s *Store) PluginStates(ctx context.Context) (map[string]bool, error) {
	return s.enabledStates(ctx, `SELECT name, enabled FROM plugin_states`)
}

// SetPluginEnabled turns a plugin on or off, by folder name.
func (s *Store) SetPluginEnabled(ctx context.Context, name string, enabled bool) error {
	return s.setEnabled(ctx, `INSERT INTO plugin_states (name, enabled) VALUES (?, ?)
		ON CONFLICT(name) DO UPDATE SET enabled = excluded.enabled, updated_at = strftime('%Y-%m-%dT%H:%M:%fZ', 'now')`, name, enabled)
}

// PluginValue is something a plugin's page keeps for a task: JSON.
type PluginValue struct {
	Key       string `db:"key"`
	Value     string `db:"value"`
	UpdatedAt string `db:"updated_at"`
}

// ErrPluginStoreFull is a value that would take a plugin past what it may
// keep for a task.
var ErrPluginStoreFull = errors.New("the plugin keeps too much for this task")

// PluginValues lists what a plugin keeps for a task, by key, without the
// values.
func (s *Store) PluginValues(ctx context.Context, plugin, taskID string) ([]PluginValue, error) {
	values := []PluginValue{}
	err := s.db.SelectContext(ctx, &values, `SELECT key, '' AS value, updated_at FROM plugin_values
		WHERE plugin = ? AND task_id = ? ORDER BY key`, plugin, taskID)
	return values, err
}

// PluginValue reads one value; ErrNotFound when there is none.
func (s *Store) PluginValue(ctx context.Context, plugin, taskID, key string) (*PluginValue, error) {
	var value PluginValue
	err := s.db.GetContext(ctx, &value, `SELECT key, value, updated_at FROM plugin_values
		WHERE plugin = ? AND task_id = ? AND key = ?`, plugin, taskID, key)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &value, nil
}

// PutPluginValue keeps a value, unless the plugin would then keep more than
// maxKeys values or maxBytes of them for the task (ErrPluginStoreFull). The
// check and the write are one statement, so two pages cannot pass it
// together.
func (s *Store) PutPluginValue(ctx context.Context, plugin, taskID, key, value string, maxKeys, maxBytes int) (*PluginValue, error) {
	now := time.Now().UTC().Format(time.RFC3339)
	result, err := s.db.ExecContext(ctx, `
		INSERT INTO plugin_values (plugin, task_id, key, value, updated_at)
		SELECT ?1, ?2, ?3, ?4, ?5
		WHERE (SELECT COUNT(*) FROM plugin_values WHERE plugin = ?1 AND task_id = ?2 AND key != ?3) < ?6
			AND (SELECT COALESCE(SUM(LENGTH(CAST(value AS BLOB))), 0) FROM plugin_values WHERE plugin = ?1 AND task_id = ?2 AND key != ?3) + LENGTH(CAST(?4 AS BLOB)) <= ?7
		ON CONFLICT(plugin, task_id, key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		plugin, taskID, key, value, now, maxKeys, maxBytes)
	if err != nil {
		return nil, fmt.Errorf("keeping the plugin's value: %w", err)
	}
	if n, err := result.RowsAffected(); err != nil {
		return nil, err
	} else if n == 0 {
		return nil, ErrPluginStoreFull
	}
	return &PluginValue{Key: key, Value: value, UpdatedAt: now}, nil
}

// DeletePluginValue drops a value; one that is not there is no error.
func (s *Store) DeletePluginValue(ctx context.Context, plugin, taskID, key string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM plugin_values WHERE plugin = ? AND task_id = ? AND key = ?`, plugin, taskID, key)
	return err
}
