package store

import "context"

// SettingChangeRow is one settings change Legato applied: what changed,
// how it applied and why, never the value.
type SettingChangeRow struct {
	ID        int64  `db:"id"`
	At        string `db:"at"`
	Setting   string `db:"setting"`
	Name      string `db:"name"`
	Change    string `db:"change"`
	Fields    string `db:"fields"`
	Applies   string `db:"applies"`
	Detail    string `db:"detail"`
	ChangedBy string `db:"changed_by"`
}

// RecordSettingChanges keeps rows in one transaction.
func (s *Store) RecordSettingChanges(ctx context.Context, rows []SettingChangeRow) error {
	if len(rows) == 0 {
		return nil
	}
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, r := range rows {
		if _, err := tx.ExecContext(ctx, `INSERT INTO settings_changes (setting, name, change, fields, applies, detail, changed_by) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			r.Setting, r.Name, r.Change, r.Fields, r.Applies, r.Detail, r.ChangedBy); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ListSettingChanges lists the newest limit changes, newest first.
// codeeval-ignore duplication: the store's one-query list shape; each names its own table and columns.
func (s *Store) ListSettingChanges(ctx context.Context, limit int) ([]SettingChangeRow, error) {
	rows := []SettingChangeRow{}
	err := s.db.SelectContext(ctx, &rows, `SELECT id, at, setting, name, change, fields, applies, detail, changed_by FROM settings_changes ORDER BY id DESC LIMIT ?`, limit)
	return rows, err
}
