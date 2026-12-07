package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// KnowledgeSyncRecord is the one knowledge_sync row: how Obsidian Sync,
// run by Legato, stands (LEG-848). PID is 0 when no ob runs. The process
// that supervises ob writes it; any process reads it and asks for a retry.
type KnowledgeSyncRecord struct {
	State            string
	Detail           string
	Since            *time.Time
	PID              int
	AuthFailingSince *time.Time
	LastSyncedAt     *time.Time
	RetryRequestedAt *time.Time
	// Duplicate is another sync of the vault the supervisor found (LEG-849),
	// or nil.
	Duplicate *KnowledgeSyncDuplicate
}

// KnowledgeSyncDuplicate is another sync of the vault, kept as JSON in
// knowledge_sync.duplicate: Kind is ob, native, flatpak, snap or
// unsupported; Path what was found there ("" for unsupported); DetectedAt
// when, to the second, in UTC.
type KnowledgeSyncDuplicate struct {
	Kind       string    `json:"kind"`
	Path       string    `json:"path"`
	DetectedAt time.Time `json:"detected_at"`
}

type knowledgeSyncRow struct {
	State            sql.NullString `db:"state"`
	Detail           sql.NullString `db:"detail"`
	Since            sql.NullString `db:"since"`
	PID              sql.NullInt64  `db:"pid"`
	AuthFailingSince sql.NullString `db:"auth_failing_since"`
	LastSyncedAt     sql.NullString `db:"last_synced_at"`
	RetryRequestedAt sql.NullString `db:"retry_requested_at"`
	Duplicate        sql.NullString `db:"duplicate"`
}

// KnowledgeSync reads the row; before any write it is the zero record.
func (s *Store) KnowledgeSync(ctx context.Context) (KnowledgeSyncRecord, error) {
	var row knowledgeSyncRow
	err := s.db.GetContext(ctx, &row, `SELECT state, detail, since, pid, auth_failing_since, last_synced_at, retry_requested_at, duplicate FROM knowledge_sync WHERE id = 1`)
	if errors.Is(err, sql.ErrNoRows) {
		return KnowledgeSyncRecord{}, nil
	}
	if err != nil {
		return KnowledgeSyncRecord{}, err
	}
	rec := KnowledgeSyncRecord{State: row.State.String, Detail: row.Detail.String, PID: int(row.PID.Int64)}
	for _, f := range []struct {
		name string
		in   sql.NullString
		out  **time.Time
	}{
		{"since", row.Since, &rec.Since},
		{"auth_failing_since", row.AuthFailingSince, &rec.AuthFailingSince},
		{"last_synced_at", row.LastSyncedAt, &rec.LastSyncedAt},
		{"retry_requested_at", row.RetryRequestedAt, &rec.RetryRequestedAt},
	} {
		if *f.out, err = parseKnowledgeStamp(f.in); err != nil {
			return KnowledgeSyncRecord{}, fmt.Errorf("knowledge_sync.%s: %w", f.name, err)
		}
	}
	if row.Duplicate.Valid && row.Duplicate.String != "" {
		var dup KnowledgeSyncDuplicate
		if err := json.Unmarshal([]byte(row.Duplicate.String), &dup); err != nil {
			return KnowledgeSyncRecord{}, fmt.Errorf("knowledge_sync.duplicate: %w", err)
		}
		rec.Duplicate = &dup
	}
	return rec, nil
}

// PutKnowledgeSync writes the state, its detail, since, the PID, the
// sign-in and synced times and the duplicate (LEG-849). It clears
// retry_requested_at only when it is still consumed, the request the
// writer acted on, so one asked for since is kept for the next tick.
func (s *Store) PutKnowledgeSync(ctx context.Context, rec KnowledgeSyncRecord, consumed *time.Time) error {
	var dup any
	if rec.Duplicate != nil {
		d := *rec.Duplicate
		d.DetectedAt = d.DetectedAt.UTC().Truncate(time.Second)
		b, err := json.Marshal(d)
		if err != nil {
			return err
		}
		dup = string(b)
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO knowledge_sync (id, state, detail, since, pid, auth_failing_since, last_synced_at, duplicate)
		VALUES (1, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET
			state = excluded.state, detail = excluded.detail, since = excluded.since, pid = excluded.pid,
			auth_failing_since = excluded.auth_failing_since, last_synced_at = excluded.last_synced_at,
			duplicate = excluded.duplicate,
			retry_requested_at = CASE WHEN knowledge_sync.retry_requested_at = ? THEN NULL ELSE knowledge_sync.retry_requested_at END`,
		rec.State, rec.Detail, syncStamp(rec.Since), nullPID(rec.PID), syncStamp(rec.AuthFailingSince), syncStamp(rec.LastSyncedAt),
		dup, syncStamp(consumed))
	return err
}

// RequestKnowledgeSyncRetry asks the supervising process to try ob again.
func (s *Store) RequestKnowledgeSyncRetry(ctx context.Context, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO knowledge_sync (id, retry_requested_at) VALUES (1, ?)
		ON CONFLICT (id) DO UPDATE SET retry_requested_at = excluded.retry_requested_at`,
		knowledgeScanStamp(at))
	return err
}

func syncStamp(t *time.Time) any {
	if t == nil {
		return nil
	}
	return knowledgeScanStamp(*t)
}

func nullPID(pid int) any {
	if pid == 0 {
		return nil
	}
	return pid
}
