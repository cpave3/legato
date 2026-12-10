package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/jmoiron/sqlx"
)

// ErrKnowledgeRoomMoved is an add to a room's log at a version that is no
// longer its head: another writer added first.
var ErrKnowledgeRoomMoved = errors.New("the room moved on")

// ErrKnowledgeRoomClosing is an edit to a room marked closing.
var ErrKnowledgeRoomClosing = errors.New("the room is closing")

// KnowledgeRoom is a knowledge page open for live editing (LEG-1048). Head
// is its text at Version. BaseText is the page's body as the file at
// BaseFileVersion holds it, and Pending the change set (CodeMirror JSON, ""
// for none) from BaseText to Head: what is not saved yet, since DirtySince.
// SavingVersion (-1 for none) and SavingText are a save under way. Times
// are zero when unset.
type KnowledgeRoom struct {
	ID, Root, Path, PathKey string
	Version                 int64
	Head                    string
	BaseText                string
	BaseFileVersion         string
	Pending                 string
	DirtySince              time.Time
	SavedVersion            int64
	SavedAt                 time.Time
	SavingVersion           int64
	SavingText              string
	SaveError               string
	// OutsideAt is when a change made outside the room was last taken in.
	OutsideAt       time.Time
	Closing         bool
	PairedTask      string
	PairedExecution string
	// Selection is the operator's last selection (JSON, "" for none).
	Selection  string
	CreatedAt  time.Time
	UpdatedAt       time.Time
	LastSeenAt      time.Time
}

// KnowledgeRoomUpdate is one change set in a room's log: CodeMirror's
// ChangeSet JSON, made by AuthorKind (operator, agent, outside) and Author
// (who, when known), from the client ClientID.
type KnowledgeRoomUpdate struct {
	RoomID     string
	Version    int64
	ClientID   string
	AuthorKind string
	Author     string
	Changes    string
	At         time.Time
}

// KnowledgeRoomAppend is an add to a room's log: at version From, leaving
// Head and Pending (with DirtySince, zero when Pending is ""). Base, when
// set, is a change made outside the room that the add takes in: the file's
// body and version now.
type KnowledgeRoomAppend struct {
	From       int64
	Head       string
	Pending    string
	DirtySince time.Time
	Base       *KnowledgeRoomBase
}

// KnowledgeRoomBase is what a page's file holds: its body, and its version.
type KnowledgeRoomBase struct {
	Text, FileVersion string
}

// KnowledgeRoomSave is what a save of a room wrote: the room's text at
// SavedVersion, now in the file at FileVersion, and what is still pending
// after it.
type KnowledgeRoomSave struct {
	SavedVersion int64
	BaseText     string
	FileVersion  string
	Pending      string
	DirtySince   time.Time
	At           time.Time
}

type knowledgeRoomRow struct {
	ID              string `db:"id"`
	Root            string `db:"root"`
	Path            string `db:"path"`
	PathKey         string `db:"path_key"`
	Version         int64  `db:"version"`
	Head            string `db:"head"`
	BaseText        string `db:"base_text"`
	BaseFileVersion string `db:"base_file_version"`
	Pending         string `db:"pending"`
	DirtySince      string `db:"dirty_since"`
	SavedVersion    int64  `db:"saved_version"`
	SavedAt         string `db:"saved_at"`
	SavingVersion   int64  `db:"saving_version"`
	SavingText      string `db:"saving_text"`
	SaveError       string `db:"save_error"`
	OutsideAt       string `db:"outside_at"`
	Closing         bool   `db:"closing"`
	PairedTask      string `db:"paired_task"`
	PairedExecution string `db:"paired_execution"`
	Selection       string `db:"selection"`
	CreatedAt       string `db:"created_at"`
	UpdatedAt       string `db:"updated_at"`
	LastSeenAt      string `db:"last_seen_at"`
}

func (r knowledgeRoomRow) room() KnowledgeRoom {
	return KnowledgeRoom{
		ID: r.ID, Root: r.Root, Path: r.Path, PathKey: r.PathKey, Version: r.Version, Head: r.Head,
		BaseText: r.BaseText, BaseFileVersion: r.BaseFileVersion, Pending: r.Pending, DirtySince: roomTime(r.DirtySince),
		SavedVersion: r.SavedVersion, SavedAt: roomTime(r.SavedAt), SavingVersion: r.SavingVersion, SavingText: r.SavingText,
		SaveError: r.SaveError, OutsideAt: roomTime(r.OutsideAt), Closing: r.Closing,
		PairedTask: r.PairedTask, PairedExecution: r.PairedExecution, Selection: r.Selection,
		CreatedAt: roomTime(r.CreatedAt), UpdatedAt: roomTime(r.UpdatedAt), LastSeenAt: roomTime(r.LastSeenAt),
	}
}

// roomStampLayout is fixed width, so stamps sort as text in time order.
const roomStampLayout = "2006-01-02T15:04:05.000000000Z"

func roomStamp(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(roomStampLayout)
}

func roomTime(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}
	}
	return t
}

const knowledgeRoomColumns = `id, root, path, path_key, version, head, base_text, base_file_version, pending, dirty_since,
	saved_version, saved_at, saving_version, saving_text, save_error, outside_at, closing,
	paired_task, paired_execution, selection, created_at, updated_at, last_seen_at`

// OpenKnowledgeRoom makes the room of a page (root and folded path), or
// gives the one already open, unchanged; created says which.
func (s *Store) OpenKnowledgeRoom(ctx context.Context, room KnowledgeRoom, now time.Time) (opened KnowledgeRoom, created bool, err error) {
	stamp := roomStamp(now)
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return KnowledgeRoom{}, false, err
	}
	defer func() { _ = tx.Rollback() }()
	result, err := tx.ExecContext(ctx, `
		INSERT INTO knowledge_rooms (id, root, path, path_key, version, head, base_text, base_file_version,
			paired_task, paired_execution, created_at, updated_at, last_seen_at)
		VALUES (?, ?, ?, ?, 0, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (root, path_key) DO NOTHING`,
		room.ID, room.Root, room.Path, room.PathKey, room.Head, room.BaseText, room.BaseFileVersion,
		room.PairedTask, room.PairedExecution, stamp, stamp, stamp)
	if err != nil {
		return KnowledgeRoom{}, false, fmt.Errorf("opening the room: %w", err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return KnowledgeRoom{}, false, err
	}
	var row knowledgeRoomRow
	if err := tx.GetContext(ctx, &row, `SELECT `+knowledgeRoomColumns+` FROM knowledge_rooms WHERE root = ? AND path_key = ?`, room.Root, room.PathKey); err != nil {
		return KnowledgeRoom{}, false, fmt.Errorf("reading the room: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return KnowledgeRoom{}, false, err
	}
	return row.room(), n == 1, nil
}

// GetKnowledgeRoom reads a room; ErrNotFound when there is none.
func (s *Store) GetKnowledgeRoom(ctx context.Context, id string) (KnowledgeRoom, error) {
	var row knowledgeRoomRow
	err := s.db.GetContext(ctx, &row, `SELECT `+knowledgeRoomColumns+` FROM knowledge_rooms WHERE id = ?`, id)
	if errors.Is(err, sql.ErrNoRows) {
		return KnowledgeRoom{}, ErrNotFound
	}
	if err != nil {
		return KnowledgeRoom{}, err
	}
	return row.room(), nil
}

// ListKnowledgeRooms lists the open rooms, the most recently changed first.
func (s *Store) ListKnowledgeRooms(ctx context.Context) ([]KnowledgeRoom, error) {
	var rows []knowledgeRoomRow
	if err := s.db.SelectContext(ctx, &rows, `SELECT `+knowledgeRoomColumns+` FROM knowledge_rooms ORDER BY updated_at DESC, id`); err != nil {
		return nil, err
	}
	rooms := make([]KnowledgeRoom, len(rows))
	for i, r := range rows {
		rooms[i] = r.room()
	}
	return rooms, nil
}

// AppendKnowledgeRoomUpdates adds updates to a room's log after version
// a.From, which must be its head (else ErrKnowledgeRoomMoved and nothing
// changes), and leaves the room at a.Head with a.Pending. It gives the
// room as it is then.
func (s *Store) AppendKnowledgeRoomUpdates(ctx context.Context, id string, a KnowledgeRoomAppend, updates []KnowledgeRoomUpdate, now time.Time) (KnowledgeRoom, error) {
	stamp := roomStamp(now)
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return KnowledgeRoom{}, err
	}
	defer func() { _ = tx.Rollback() }()
	to := a.From + int64(len(updates))
	query := `UPDATE knowledge_rooms SET version = ?, head = ?, pending = ?, dirty_since = ?, updated_at = ?`
	args := []any{to, a.Head, a.Pending, roomStamp(a.DirtySince), stamp}
	if a.Base != nil {
		query += `, base_text = ?, base_file_version = ?, outside_at = ?, saving_version = -1, saving_text = ''`
		args = append(args, a.Base.Text, a.Base.FileVersion, stamp)
	}
	where := ` WHERE id = ? AND version = ?`
	if a.Base == nil {
		// Only an outside change, taken in to be saved, joins a closing room.
		where += ` AND closing = 0`
	}
	result, err := tx.ExecContext(ctx, query+where, append(args, id, a.From)...)
	if err != nil {
		return KnowledgeRoom{}, fmt.Errorf("moving the room on: %w", err)
	}
	if n, err := result.RowsAffected(); err != nil {
		return KnowledgeRoom{}, err
	} else if n == 0 {
		return KnowledgeRoom{}, whyNotAppended(ctx, tx, id)
	}
	for i, u := range updates {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO knowledge_room_updates (room_id, version, client_id, author_kind, author, changes, at)
			VALUES (?, ?, ?, ?, ?, ?, ?)`, id, a.From+int64(i)+1, u.ClientID, u.AuthorKind, u.Author, u.Changes, stamp); err != nil {
			return KnowledgeRoom{}, fmt.Errorf("adding to the room's log: %w", err)
		}
	}
	var row knowledgeRoomRow
	if err := tx.GetContext(ctx, &row, `SELECT `+knowledgeRoomColumns+` FROM knowledge_rooms WHERE id = ?`, id); err != nil {
		return KnowledgeRoom{}, err
	}
	if err := tx.Commit(); err != nil {
		return KnowledgeRoom{}, err
	}
	return row.room(), nil
}

// whyNotAppended is why an add changed no room, read in the add's own
// transaction: no room, a closing one, or one that moved on.
func whyNotAppended(ctx context.Context, tx *sqlx.Tx, id string) error {
	var closing bool
	err := tx.GetContext(ctx, &closing, `SELECT closing FROM knowledge_rooms WHERE id = ?`, id)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return ErrNotFound
	case err != nil:
		return err
	case closing:
		return ErrKnowledgeRoomClosing
	}
	return ErrKnowledgeRoomMoved
}

// KnowledgeRoomUpdatesLimit is the most updates one read of a room's log
// gives; a reader that gets that many reads again from the last.
const KnowledgeRoomUpdatesLimit = 500

// KnowledgeRoomUpdatesSince lists a room's updates after version, oldest
// first, at most KnowledgeRoomUpdatesLimit of them.
func (s *Store) KnowledgeRoomUpdatesSince(ctx context.Context, id string, version int64) ([]KnowledgeRoomUpdate, error) {
	var rows []struct {
		RoomID     string `db:"room_id"`
		Version    int64  `db:"version"`
		ClientID   string `db:"client_id"`
		AuthorKind string `db:"author_kind"`
		Author     string `db:"author"`
		Changes    string `db:"changes"`
		At         string `db:"at"`
	}
	if err := s.db.SelectContext(ctx, &rows, `
		SELECT room_id, version, client_id, author_kind, author, changes, at FROM knowledge_room_updates
		WHERE room_id = ? AND version > ? ORDER BY version LIMIT ?`, id, version, KnowledgeRoomUpdatesLimit); err != nil {
		return nil, err
	}
	updates := make([]KnowledgeRoomUpdate, len(rows))
	for i, r := range rows {
		updates[i] = KnowledgeRoomUpdate{RoomID: r.RoomID, Version: r.Version, ClientID: r.ClientID, AuthorKind: r.AuthorKind, Author: r.Author, Changes: r.Changes, At: roomTime(r.At)}
	}
	return updates, nil
}

// BeginKnowledgeRoomSave records a save under way: the room's text at
// version, about to be written.
func (s *Store) BeginKnowledgeRoomSave(ctx context.Context, id string, version int64, text string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE knowledge_rooms SET saving_version = ?, saving_text = ? WHERE id = ?`, version, text, id)
	return err
}

// MarkKnowledgeRoomSaved records a save while the room is still at version
// expect (else ErrKnowledgeRoomMoved): the file now holds save.BaseText,
// and save.Pending is what the room has changed since.
func (s *Store) MarkKnowledgeRoomSaved(ctx context.Context, id string, expect int64, save KnowledgeRoomSave) error {
	return changedOr(ErrKnowledgeRoomMoved)(s.db.ExecContext(ctx, `
		UPDATE knowledge_rooms SET saved_version = ?, base_text = ?, base_file_version = ?, pending = ?, dirty_since = ?,
			saved_at = ?, save_error = '', saving_version = -1, saving_text = ''
		WHERE id = ? AND version = ?`,
		save.SavedVersion, save.BaseText, save.FileVersion, save.Pending, roomStamp(save.DirtySince), roomStamp(save.At), id, expect))
}

// SetKnowledgeRoomFileVersion records that the page's file changed in a
// way that left its body alone (a property edited in Obsidian), while it
// is still at from.
func (s *Store) SetKnowledgeRoomFileVersion(ctx context.Context, id, from, to string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE knowledge_rooms SET base_file_version = ? WHERE id = ? AND base_file_version = ?`, to, id, from)
	return err
}

// SetKnowledgeRoomClosing marks a room to be saved and closed.
func (s *Store) SetKnowledgeRoomClosing(ctx context.Context, id string) error {
	return changedOr(ErrNotFound)(s.db.ExecContext(ctx, `UPDATE knowledge_rooms SET closing = 1 WHERE id = ?`, id))
}

// SetKnowledgeRoomSaveError records why the last save failed.
func (s *Store) SetKnowledgeRoomSaveError(ctx context.Context, id, message string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE knowledge_rooms SET save_error = ? WHERE id = ?`, message, id)
	return err
}

// SeeKnowledgeRoom records that someone has the room open now.
func (s *Store) SeeKnowledgeRoom(ctx context.Context, id string, now time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE knowledge_rooms SET last_seen_at = ? WHERE id = ?`, roomStamp(now), id)
	return err
}

// CloseKnowledgeRoom deletes a room and its log, while it is still at
// version with nothing pending and, when seen is not zero, last seen then;
// a room that changed meanwhile is kept (ErrKnowledgeRoomMoved).
func (s *Store) CloseKnowledgeRoom(ctx context.Context, id string, version int64, seen time.Time) error {
	query := `DELETE FROM knowledge_rooms WHERE id = ? AND version = ? AND pending = ''`
	args := []any{id, version}
	if !seen.IsZero() {
		query += ` AND last_seen_at = ?`
		args = append(args, roomStamp(seen))
	}
	return changedOr(ErrKnowledgeRoomMoved)(s.db.ExecContext(ctx, query, args...))
}

// ClearKnowledgeRoomClosing takes back a close whose save cannot succeed,
// so the operator can mend the text.
func (s *Store) ClearKnowledgeRoomClosing(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE knowledge_rooms SET closing = 0 WHERE id = ?`, id)
	return err
}

// SetKnowledgeRoomSelection keeps the operator's selection in a room.
func (s *Store) SetKnowledgeRoomSelection(ctx context.Context, id, selection string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE knowledge_rooms SET selection = ? WHERE id = ?`, selection, id)
	return err
}

// KnowledgeWriteTask is the task of the Legato write that left a page of
// a root at a version, "" when no Legato write did.
func (s *Store) KnowledgeWriteTask(ctx context.Context, root, version string) (string, error) {
	var task string
	err := s.db.GetContext(ctx, &task, `SELECT task_id FROM knowledge_writes WHERE root = ? AND hash_after = ? ORDER BY id DESC LIMIT 1`, root, version)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return task, err
}

// SetKnowledgeRoomPair pairs a room with a task's agent at one of its
// executions; empty strings unpair it.
func (s *Store) SetKnowledgeRoomPair(ctx context.Context, id, task, execution string) error {
	return changedOr(ErrNotFound)(s.db.ExecContext(ctx, `UPDATE knowledge_rooms SET paired_task = ?, paired_execution = ? WHERE id = ?`, task, execution, id))
}

// KnowledgeRoomByPage gives the open room of a page (root and folded
// path); ErrNotFound when there is none.
func (s *Store) KnowledgeRoomByPage(ctx context.Context, root, pathKey string) (KnowledgeRoom, error) {
	var row knowledgeRoomRow
	err := s.db.GetContext(ctx, &row, `SELECT `+knowledgeRoomColumns+` FROM knowledge_rooms WHERE root = ? AND path_key = ?`, root, pathKey)
	if errors.Is(err, sql.ErrNoRows) {
		return KnowledgeRoom{}, ErrNotFound
	}
	if err != nil {
		return KnowledgeRoom{}, err
	}
	return row.room(), nil
}

// changedOr reads an exec's result: its error, else missing when it
// changed no row.
func changedOr(missing error) func(sql.Result, error) error {
	return func(result sql.Result, err error) error {
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return missing
		}
		return nil
	}
}
