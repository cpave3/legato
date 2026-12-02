package store

import (
	"context"
	"database/sql"
)

// Design is a named canvas of frames an agent submitted to a task
// (LEG-768). Its revisions are immutable; status follows the same states as
// a plan's: proposed, changes_requested, approved, rejected, completed.
type Design struct {
	ID               string  `db:"id" json:"id"`
	TaskID           string  `db:"task_id" json:"task_id"`
	Name             string  `db:"name" json:"name"`
	Title            string  `db:"title" json:"title"`
	Summary          string  `db:"summary" json:"summary"`
	Status           string  `db:"status" json:"status"`
	LatestRevision   int     `db:"latest_revision" json:"latest_revision"`
	AuthorTaskID     string  `db:"author_task_id" json:"author_task_id"`
	AuthorSlot       string  `db:"author_slot" json:"author_slot"`
	SourceBundlePath string  `db:"source_bundle_path" json:"source_bundle_path"`
	ApprovedAt       *string `db:"approved_at" json:"approved_at,omitempty"`
	RejectedAt       *string `db:"rejected_at" json:"rejected_at,omitempty"`
	CompletedAt      *string `db:"completed_at" json:"completed_at,omitempty"`
	CreatedAt        string  `db:"created_at" json:"created_at"`
	UpdatedAt        string  `db:"updated_at" json:"updated_at"`
}

// DesignRevision is one submission of a design: its manifest as Legato
// normalised it, and the total size of its files.
type DesignRevision struct {
	ID           string `db:"id" json:"id"`
	DesignID     string `db:"design_id" json:"design_id"`
	Revision     int    `db:"revision" json:"revision"`
	ManifestJSON string `db:"manifest_json" json:"-"`
	Bytes        int64  `db:"bytes" json:"bytes"`
	CreatedAt    string `db:"created_at" json:"created_at"`
}

// DesignFile is a file of a revision, by its path in the bundle and the
// hash of its content.
type DesignFile struct {
	RevisionID  string `db:"revision_id" json:"-"`
	Path        string `db:"path" json:"path"`
	SHA256      string `db:"sha256" json:"sha256"`
	Size        int64  `db:"size" json:"size"`
	ContentType string `db:"content_type" json:"content_type"`
}

// DesignComment is a pin on a frame (FrameID with X and Y, fractions of the
// frame) or a general comment (no frame), made on one revision. The hint is
// what the frame's own code said was under the pin: untrusted text.
type DesignComment struct {
	ID           string   `db:"id" json:"id"`
	DesignID     string   `db:"design_id" json:"design_id"`
	RevisionID   string   `db:"revision_id" json:"revision_id"`
	Revision     int      `db:"revision" json:"revision"`
	FrameID      string   `db:"frame_id" json:"frame_id,omitempty"`
	X            *float64 `db:"x" json:"x,omitempty"`
	Y            *float64 `db:"y" json:"y,omitempty"`
	ViewportW    int      `db:"viewport_w" json:"viewport_w,omitempty"`
	ViewportH    int      `db:"viewport_h" json:"viewport_h,omitempty"`
	HintSelector string   `db:"hint_selector" json:"hint_selector,omitempty"`
	HintText     string   `db:"hint_text" json:"hint_text,omitempty"`
	Body         string   `db:"body" json:"body"`
	SubmittedAt  *string  `db:"submitted_at" json:"submitted_at,omitempty"`
	ResolvedAt   *string  `db:"resolved_at" json:"resolved_at,omitempty"`
	CreatedAt    string   `db:"created_at" json:"created_at"`
	UpdatedAt    string   `db:"updated_at" json:"updated_at"`
}

func (s *Store) GetDesign(ctx context.Context, id string) (*Design, error) {
	var d Design
	if err := s.db.GetContext(ctx, &d, "SELECT * FROM designs WHERE id = ?", id); err != nil {
		return nil, notFound(err)
	}
	return &d, nil
}

func (s *Store) GetDesignByTaskName(ctx context.Context, taskID, name string) (*Design, error) {
	var d Design
	if err := s.db.GetContext(ctx, &d, "SELECT * FROM designs WHERE task_id = ? AND name = ?", taskID, name); err != nil {
		return nil, notFound(err)
	}
	return &d, nil
}

// ListDesignsByTask lists a task's designs, newest first.
func (s *Store) ListDesignsByTask(ctx context.Context, taskID string) ([]Design, error) {
	out := []Design{}
	err := s.db.SelectContext(ctx, &out, "SELECT * FROM designs WHERE task_id = ? ORDER BY updated_at DESC, rowid DESC", taskID)
	return out, err
}

// ListDesigns lists every design, newest first.
func (s *Store) ListDesigns(ctx context.Context) ([]Design, error) {
	out := []Design{}
	err := s.db.SelectContext(ctx, &out, "SELECT * FROM designs ORDER BY updated_at DESC, id")
	return out, err
}

// InsertDesignRevision writes a revision and its files, and makes it the
// design's latest, which puts the design back to proposed. The design row
// is made on the first revision.
func (s *Store) InsertDesignRevision(ctx context.Context, design Design, revision DesignRevision, files []DesignFile) error {
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.NamedExecContext(ctx, `
		INSERT INTO designs (id, task_id, name, title, summary, status, latest_revision, author_task_id, author_slot, source_bundle_path)
		VALUES (:id, :task_id, :name, :title, :summary, :status, :latest_revision, :author_task_id, :author_slot, :source_bundle_path)
		ON CONFLICT(task_id, name) DO UPDATE SET title = excluded.title, summary = excluded.summary,
			status = excluded.status, latest_revision = excluded.latest_revision,
			author_task_id = excluded.author_task_id, author_slot = excluded.author_slot,
			source_bundle_path = excluded.source_bundle_path,
			approved_at = NULL, rejected_at = NULL, completed_at = NULL, updated_at = datetime('now')`, design); err != nil {
		return err
	}
	if _, err := tx.NamedExecContext(ctx, `
		INSERT INTO design_revisions (id, design_id, revision, manifest_json, bytes)
		VALUES (:id, :design_id, :revision, :manifest_json, :bytes)`, revision); err != nil {
		return err
	}
	for _, f := range files {
		f.RevisionID = revision.ID
		if _, err := tx.NamedExecContext(ctx, `
			INSERT INTO design_files (revision_id, path, sha256, size, content_type)
			VALUES (:revision_id, :path, :sha256, :size, :content_type)`, f); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) GetDesignRevision(ctx context.Context, designID string, revision int) (*DesignRevision, error) {
	var r DesignRevision
	if err := s.db.GetContext(ctx, &r, "SELECT * FROM design_revisions WHERE design_id = ? AND revision = ?", designID, revision); err != nil {
		return nil, notFound(err)
	}
	return &r, nil
}

func (s *Store) GetDesignRevisionByID(ctx context.Context, id string) (*DesignRevision, error) {
	var r DesignRevision
	if err := s.db.GetContext(ctx, &r, "SELECT * FROM design_revisions WHERE id = ?", id); err != nil {
		return nil, notFound(err)
	}
	return &r, nil
}

func (s *Store) ListDesignRevisions(ctx context.Context, designID string) ([]DesignRevision, error) {
	out := []DesignRevision{}
	err := s.db.SelectContext(ctx, &out, "SELECT * FROM design_revisions WHERE design_id = ? ORDER BY revision", designID)
	return out, err
}

func (s *Store) ListDesignFiles(ctx context.Context, revisionID string) ([]DesignFile, error) {
	out := []DesignFile{}
	err := s.db.SelectContext(ctx, &out, "SELECT * FROM design_files WHERE revision_id = ? ORDER BY path", revisionID)
	return out, err
}

// GetDesignFile is a revision's file at a path.
func (s *Store) GetDesignFile(ctx context.Context, revisionID, path string) (*DesignFile, error) {
	var f DesignFile
	if err := s.db.GetContext(ctx, &f, "SELECT * FROM design_files WHERE revision_id = ? AND path = ?", revisionID, path); err != nil {
		return nil, notFound(err)
	}
	return &f, nil
}

// ListDesignFileHashes is every content hash a revision still names, for
// the sweep of the kept files.
func (s *Store) ListDesignFileHashes(ctx context.Context) (map[string]bool, error) {
	var hashes []string
	if err := s.db.SelectContext(ctx, &hashes, "SELECT DISTINCT sha256 FROM design_files"); err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(hashes))
	for _, h := range hashes {
		out[h] = true
	}
	return out, nil
}

// SetDesignStatus moves a design to a status, stamping approved_at,
// rejected_at or completed_at for those.
func (s *Store) SetDesignStatus(ctx context.Context, designID, status string) error {
	approved, rejected, completed := "approved_at", "rejected_at", "completed_at"
	switch status {
	case "approved":
		approved = "datetime('now')"
	case "rejected":
		rejected = "datetime('now')"
	case "completed":
		completed = "datetime('now')"
	case "proposed":
		rejected = "NULL"
	}
	result, err := s.db.ExecContext(ctx, `UPDATE designs SET status = ?, approved_at = `+approved+`, rejected_at = `+rejected+
		`, completed_at = `+completed+`, updated_at = datetime('now') WHERE id = ?`, status, designID)
	if err != nil {
		return err
	}
	return designRow(result)
}

func designRow(result sql.Result) error {
	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DeleteDesign(ctx context.Context, designID string) error {
	result, err := s.db.ExecContext(ctx, "DELETE FROM designs WHERE id = ?", designID)
	if err != nil {
		return err
	}
	return designRow(result)
}

func (s *Store) InsertDesignComment(ctx context.Context, c DesignComment) error {
	_, err := s.db.NamedExecContext(ctx, `
		INSERT INTO design_comments (id, design_id, revision_id, revision, frame_id, x, y, viewport_w, viewport_h,
			hint_selector, hint_text, body)
		VALUES (:id, :design_id, :revision_id, :revision, :frame_id, :x, :y, :viewport_w, :viewport_h,
			:hint_selector, :hint_text, :body)`, c)
	return err
}

func (s *Store) GetDesignComment(ctx context.Context, designID, commentID string) (*DesignComment, error) {
	var c DesignComment
	if err := s.db.GetContext(ctx, &c, "SELECT * FROM design_comments WHERE id = ? AND design_id = ?", commentID, designID); err != nil {
		return nil, notFound(err)
	}
	return &c, nil
}

func (s *Store) ListDesignComments(ctx context.Context, designID string) ([]DesignComment, error) {
	out := []DesignComment{}
	err := s.db.SelectContext(ctx, &out, "SELECT * FROM design_comments WHERE design_id = ? ORDER BY created_at, rowid", designID)
	return out, err
}

func (s *Store) UpdateDesignCommentBody(ctx context.Context, designID, commentID, body string) error {
	result, err := s.db.ExecContext(ctx, "UPDATE design_comments SET body = ?, updated_at = datetime('now') WHERE id = ? AND design_id = ?", body, commentID, designID)
	if err != nil {
		return err
	}
	return designRow(result)
}

// SetDesignCommentResolved resolves a comment, or opens it again.
func (s *Store) SetDesignCommentResolved(ctx context.Context, designID, commentID string, resolved bool) error {
	expr := "NULL"
	if resolved {
		expr = "COALESCE(resolved_at, datetime('now'))"
	}
	result, err := s.db.ExecContext(ctx, "UPDATE design_comments SET resolved_at = "+expr+", updated_at = datetime('now') WHERE id = ? AND design_id = ?", commentID, designID)
	if err != nil {
		return err
	}
	return designRow(result)
}

// SubmitDesignComments marks a design's open drafts as sent to its agent.
func (s *Store) SubmitDesignComments(ctx context.Context, designID string) error {
	_, err := s.db.ExecContext(ctx, "UPDATE design_comments SET submitted_at = datetime('now') WHERE design_id = ? AND submitted_at IS NULL AND resolved_at IS NULL", designID)
	return err
}

// ExecutionSlot is the task and agent slot of an execution's session, which
// a design records as its author so changes asked for reach that agent.
func (s *Store) ExecutionSlot(ctx context.Context, executionID string) (taskID, slot string, err error) {
	var row struct {
		TaskID string `db:"task_id"`
		Slot   string `db:"slot"`
	}
	if err := s.db.GetContext(ctx, &row, `SELECT a.task_id, a.slot FROM executions e
		JOIN agent_sessions a ON a.id = e.agent_session_id WHERE e.id = ?`, executionID); err != nil {
		return "", "", notFound(err)
	}
	return row.TaskID, row.Slot, nil
}
