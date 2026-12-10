package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

func (s *Store) GetPlan(ctx context.Context, id string) (*Plan, error) {
	var plan Plan
	if err := s.db.GetContext(ctx, &plan, "SELECT * FROM plans WHERE id = ?", id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &plan, nil
}

func (s *Store) ListPlansByTask(ctx context.Context, taskID string) ([]Plan, error) {
	var plans []Plan
	err := s.db.SelectContext(ctx, &plans, "SELECT * FROM plans WHERE task_id = ? ORDER BY updated_at DESC, rowid DESC", taskID)
	return plans, err
}

func (s *Store) GetPlanByTaskName(ctx context.Context, taskID, name string) (*Plan, error) {
	var plan Plan
	if err := s.db.GetContext(ctx, &plan, "SELECT * FROM plans WHERE task_id = ? AND name = ?", taskID, name); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &plan, nil
}

func (s *Store) InsertPlanRevision(ctx context.Context, plan Plan, revision PlanRevision, questions []PlanQuestion) error {
	return s.InsertPlanRevisionWithOrigins(ctx, plan, revision, questions, "", nil)
}

func (s *Store) InsertPlanRevisionWithOrigins(ctx context.Context, plan Plan, revision PlanRevision, questions []PlanQuestion, reviewPassID string, findingIDs []string) error {
	plan.Kind = orDefault(plan.Kind, PlanKindPlan)
	plan.Approval = orDefault(plan.Approval, PlanApprovalRequired)
	plan.Source = orDefault(plan.Source, PlanSourceAgent)
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.NamedExecContext(ctx, `
		INSERT INTO plans (id, task_id, name, title, summary, status, latest_revision, source_bundle_path, kind, approval, source, execution_id)
		VALUES (:id, :task_id, :name, :title, :summary, :status, :latest_revision, :source_bundle_path, :kind, :approval, :source, :execution_id)
		ON CONFLICT(task_id, name) DO UPDATE SET title = excluded.title,
			execution_id = COALESCE(excluded.execution_id, plans.execution_id),
			summary = excluded.summary, status = excluded.status,
			kind = excluded.kind, approval = excluded.approval, source = excluded.source,
			latest_revision = excluded.latest_revision, source_bundle_path = excluded.source_bundle_path,
			approved_at = NULL, rejected_at = NULL, completed_at = NULL, updated_at = datetime('now')`, plan); err != nil {
		return err
	}
	if _, err := tx.NamedExecContext(ctx, `
		INSERT INTO plan_revisions (id, plan_id, revision, markdown, manifest_json, images, designs, execution_id)
		VALUES (:id, :plan_id, :revision, :markdown, :manifest_json, :images, :designs, :execution_id)`, revision); err != nil {
		return err
	}
	for _, question := range questions {
		if _, err := tx.NamedExecContext(ctx, `
			INSERT INTO plan_questions (id, plan_id, revision_id, question_key, kind, prompt,
				rationale, required, options_json, recommended_json)
			VALUES (:id, :plan_id, :revision_id, :question_key, :kind, :prompt,
				:rationale, :required, :options_json, :recommended_json)`, question); err != nil {
			return err
		}
	}
	if len(findingIDs) > 0 {
		var taskID string
		if err := tx.GetContext(ctx, &taskID, `SELECT t.task_id FROM review_passes rp JOIN review_tours t ON t.id = rp.tour_id WHERE rp.id = ?`, reviewPassID); err != nil {
			return err
		}
		if taskID != plan.TaskID {
			return fmt.Errorf("review origin belongs to a different task")
		}
		for _, findingID := range findingIDs {
			var count int
			if err := tx.GetContext(ctx, &count, "SELECT COUNT(*) FROM review_findings WHERE id = ? AND pass_id = ?", findingID, reviewPassID); err != nil {
				return err
			}
			if count != 1 {
				return fmt.Errorf("finding %q does not belong to review pass %q", findingID, reviewPassID)
			}
			if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO plan_review_origins (plan_id, review_pass_id, finding_id) VALUES (?, ?, ?)", plan.ID, reviewPassID, findingID); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

func (s *Store) GetPlanRevision(ctx context.Context, planID string, revision int) (*PlanRevision, error) {
	var out PlanRevision
	if err := s.db.GetContext(ctx, &out, "SELECT * FROM plan_revisions WHERE plan_id = ? AND revision = ?", planID, revision); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &out, nil
}

func (s *Store) ListPlanQuestions(ctx context.Context, revisionID string) ([]PlanQuestion, error) {
	var out []PlanQuestion
	err := s.db.SelectContext(ctx, &out, "SELECT * FROM plan_questions WHERE revision_id = ? ORDER BY created_at, id", revisionID)
	return out, err
}

func (s *Store) ListPlanReviewOrigins(ctx context.Context, planID string) ([]PlanReviewOrigin, error) {
	var rows []struct {
		PlanID       string `db:"plan_id"`
		ReviewPassID string `db:"review_pass_id"`
		FindingID    string `db:"finding_id"`
		CreatedAt    string `db:"created_at"`
	}
	if err := s.db.SelectContext(ctx, &rows, "SELECT * FROM plan_review_origins WHERE plan_id = ? ORDER BY created_at, finding_id", planID); err != nil {
		return nil, err
	}
	origins := make([]PlanReviewOrigin, 0, len(rows))
	for _, row := range rows {
		var finding ReviewFinding
		if err := s.db.GetContext(ctx, &finding, "SELECT * FROM review_findings WHERE id = ?", row.FindingID); err != nil {
			return nil, err
		}
		origins = append(origins, PlanReviewOrigin{PlanID: row.PlanID, ReviewPassID: row.ReviewPassID, Finding: finding, CreatedAt: row.CreatedAt})
	}
	return origins, nil
}

func (s *Store) ListPlans(ctx context.Context) ([]Plan, error) {
	var out []Plan
	err := s.db.SelectContext(ctx, &out, "SELECT * FROM plans ORDER BY updated_at DESC, id")
	return out, err
}

func (s *Store) CountUnansweredRequiredPlanQuestions(ctx context.Context, revisionID string) (int, error) {
	var count int
	err := s.db.GetContext(ctx, &count, `
		SELECT COUNT(*) FROM plan_questions q
		LEFT JOIN plan_responses r ON r.question_id = q.id
		WHERE q.revision_id = ? AND q.required = 1 AND r.id IS NULL`, revisionID)
	return count, err
}

func (s *Store) GetPlanQuestionByKey(ctx context.Context, revisionID, key string) (*PlanQuestion, error) {
	var out PlanQuestion
	if err := s.db.GetContext(ctx, &out, "SELECT * FROM plan_questions WHERE revision_id = ? AND question_key = ?", revisionID, key); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &out, nil
}

func (s *Store) UpsertPlanResponse(ctx context.Context, response PlanResponse) error {
	_, err := s.db.NamedExecContext(ctx, `
		INSERT INTO plan_responses (id, plan_id, revision_id, question_id, values_json, text)
		VALUES (:id, :plan_id, :revision_id, :question_id, :values_json, :text)
		ON CONFLICT(question_id) DO UPDATE SET values_json = excluded.values_json,
			text = excluded.text, updated_at = datetime('now')`, response)
	return err
}

func (s *Store) ListPlanResponses(ctx context.Context, revisionID string) ([]PlanResponse, error) {
	var out []PlanResponse
	err := s.db.SelectContext(ctx, &out, "SELECT * FROM plan_responses WHERE revision_id = ? ORDER BY created_at, id", revisionID)
	return out, err
}

func (s *Store) InsertPlanComment(ctx context.Context, comment PlanComment) error {
	comment.AuthorKind = orDefault(comment.AuthorKind, PlanCommentOperator)
	_, err := s.db.NamedExecContext(ctx, `
		INSERT INTO plan_comments (id, plan_id, revision_id, body, selection_start,
			selection_end, selected_text, prefix, suffix, author_kind)
		VALUES (:id, :plan_id, :revision_id, :body, :selection_start,
			:selection_end, :selected_text, :prefix, :suffix, :author_kind)`, comment)
	return err
}

// InsertCriticComments stores a critic's findings as comments. A finding
// already stored (the same plan, origin, round and finding ID) is left as
// it is, so its round may be read again. It returns how many it added.
func (s *Store) InsertCriticComments(ctx context.Context, comments []PlanComment) (int, error) {
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	added := 0
	for _, comment := range comments {
		comment.AuthorKind = PlanCommentCritic
		result, err := tx.NamedExecContext(ctx, `
			INSERT INTO plan_comments (id, plan_id, revision_id, body, selection_start,
				selection_end, selected_text, prefix, suffix, author_kind, severity, title,
				detail, finding_id, origin, round, resolution, resolution_quote)
			VALUES (:id, :plan_id, :revision_id, :body, :selection_start,
				:selection_end, :selected_text, :prefix, :suffix, :author_kind, :severity, :title,
				:detail, :finding_id, :origin, :round, :resolution, :resolution_quote)
			ON CONFLICT (plan_id, origin, round, finding_id) WHERE author_kind = 'critic' DO NOTHING`, comment)
		if err != nil {
			return 0, err
		}
		if n, _ := result.RowsAffected(); n > 0 {
			added++
		}
	}
	return added, tx.Commit()
}

// ResolveCriticComment records how the author resolved a critic's finding.
// It answers ErrNotFound when the plan has no such finding.
func (s *Store) ResolveCriticComment(ctx context.Context, planID, origin string, round int, findingID, resolution, quote string) error {
	result, err := s.db.ExecContext(ctx, `UPDATE plan_comments SET resolution = ?, resolution_quote = ?
		WHERE plan_id = ? AND origin = ? AND round = ? AND finding_id = ? AND author_kind = 'critic'`,
		resolution, quote, planID, origin, round, findingID)
	if err != nil {
		return err
	}
	if rows, err := result.RowsAffected(); err != nil {
		return err
	} else if rows == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) ListPlanComments(ctx context.Context, planID string) ([]PlanComment, error) {
	var out []PlanComment
	err := s.db.SelectContext(ctx, &out, "SELECT * FROM plan_comments WHERE plan_id = ? ORDER BY created_at, id", planID)
	return out, err
}

// UpdatePlanCommentBody edits the body of a comment the operator wrote; a
// critic's finding is read-only, and answers ErrNotFound.
func (s *Store) UpdatePlanCommentBody(ctx context.Context, planID, commentID, body string) (*PlanComment, error) {
	result, err := s.db.ExecContext(ctx, "UPDATE plan_comments SET body = ? WHERE id = ? AND plan_id = ? AND author_kind = 'operator'", body, commentID, planID)
	if err != nil {
		return nil, err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return nil, err
	}
	if rows == 0 {
		return nil, ErrNotFound
	}
	var comment PlanComment
	if err := s.db.GetContext(ctx, &comment, "SELECT * FROM plan_comments WHERE id = ? AND plan_id = ?", commentID, planID); err != nil {
		return nil, err
	}
	return &comment, nil
}

func (s *Store) SubmitPlanComments(ctx context.Context, revisionID string) error {
	_, err := s.db.ExecContext(ctx, "UPDATE plan_comments SET submitted_at = datetime('now') WHERE revision_id = ? AND submitted_at IS NULL AND author_kind = 'operator'", revisionID)
	return err
}

func (s *Store) ApprovePlan(ctx context.Context, planID string, cleanup bool) error {
	result, err := s.db.ExecContext(ctx, `UPDATE plans SET status = 'approved', cleanup_after_implementation = ?,
		approved_at = datetime('now'), rejected_at = NULL, completed_at = NULL, updated_at = datetime('now') WHERE id = ?`, cleanup, planID)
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

func (s *Store) CompletePlan(ctx context.Context, planID string) error {
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, "UPDATE plans SET status = 'completed', completed_at = datetime('now'), updated_at = datetime('now') WHERE id = ?", planID)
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
	if _, err := tx.ExecContext(ctx, `UPDATE review_findings SET status = 'resolved', resolved_at = datetime('now'), updated_at = datetime('now')
		WHERE id IN (SELECT finding_id FROM plan_review_origins WHERE plan_id = ?)`, planID); err != nil {
		return err
	}
	var tours []struct {
		ID       string `db:"id"`
		Guidance string `db:"guidance"`
	}
	if err := tx.SelectContext(ctx, &tours, `SELECT DISTINCT rp.tour_id AS id,
		'Verify completed follow-up plan ' || p.title AS guidance
		FROM plan_review_origins o JOIN review_passes rp ON rp.id = o.review_pass_id
		JOIN plans p ON p.id = o.plan_id WHERE o.plan_id = ?`, planID); err != nil {
		return err
	}
	for _, tour := range tours {
		var current ReviewPass
		if err := tx.GetContext(ctx, &current, "SELECT * FROM review_passes WHERE tour_id = ? ORDER BY number DESC LIMIT 1", tour.ID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE review_passes SET status = 'superseded', updated_at = datetime('now') WHERE id = ?", current.ID); err != nil {
			return err
		}
		nextID := fmt.Sprintf("%s-p%d", tour.ID, current.Number+1)
		if _, err := tx.ExecContext(ctx, `INSERT INTO review_passes (id, tour_id, number, status, guidance) VALUES (?, ?, ?, 'capturing', ?)`, nextID, tour.ID, current.Number+1, tour.Guidance); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO review_pass_plans (pass_id, plan_id, revision_id, markdown)
			SELECT ?, id, (SELECT id FROM plan_revisions WHERE plan_id = plans.id AND revision = plans.latest_revision),
			(SELECT markdown FROM plan_revisions WHERE plan_id = plans.id AND revision = plans.latest_revision) FROM plans WHERE id = ?`, nextID, planID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE review_tours SET status = 'capturing', summary = '', head_sha = '', last_reviewed_sha = '', ready_at = NULL, updated_at = datetime('now') WHERE id = ?`, tour.ID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) UpdatePlanStatus(ctx context.Context, planID, status string) error {
	approvedExpr, rejectedExpr := "approved_at", "rejected_at"
	if status == "approved" {
		approvedExpr = "datetime('now')"
	}
	if status == "rejected" {
		rejectedExpr = "datetime('now')"
	}
	result, err := s.db.ExecContext(ctx, `UPDATE plans SET status = ?, approved_at = `+approvedExpr+`, rejected_at = `+rejectedExpr+`, updated_at = datetime('now') WHERE id = ?`, status, planID)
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

func (s *Store) ListPlanRevisions(ctx context.Context, planID string) ([]PlanRevision, error) {
	var out []PlanRevision
	err := s.db.SelectContext(ctx, &out, "SELECT * FROM plan_revisions WHERE plan_id = ? ORDER BY revision ASC", planID)
	return out, err
}

func (s *Store) InsertPlanMessage(ctx context.Context, message PlanMessage, delivered bool) (*PlanMessage, error) {
	result, err := s.db.ExecContext(ctx, `
		INSERT INTO plan_transcript (plan_id, revision_id, thread_id, kind, author, body, images, delivered_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, CASE WHEN ? THEN datetime('now') ELSE NULL END)`,
		message.PlanID, message.RevisionID, message.ThreadID, message.Kind, message.Author, message.Body, message.Images, delivered)
	if err != nil {
		return nil, err
	}
	id, err := result.LastInsertId()
	if err != nil {
		return nil, err
	}
	var out PlanMessage
	if err := s.db.GetContext(ctx, &out, "SELECT * FROM plan_transcript WHERE id = ?", id); err != nil {
		return nil, err
	}
	return &out, nil
}

func (s *Store) ListPlanMessages(ctx context.Context, planID string) ([]PlanMessage, error) {
	var out []PlanMessage
	err := s.db.SelectContext(ctx, &out, "SELECT * FROM plan_transcript WHERE plan_id = ? ORDER BY id", planID)
	return out, err
}

func (s *Store) MarkPlanMessageDelivered(ctx context.Context, id int) error {
	_, err := s.db.ExecContext(ctx, "UPDATE plan_transcript SET delivered_at = COALESCE(delivered_at, datetime('now')) WHERE id = ?", id)
	return err
}

func (s *Store) DeletePlan(ctx context.Context, planID string) error {
	result, err := s.db.ExecContext(ctx, "DELETE FROM plans WHERE id = ?", planID)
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

// ListPlanImageSets returns, for every plan, the images column of each of
// its revisions and messages that has one. A plan with none is still listed,
// so that a caller can tell a plan with no images from a plan that is gone.
func (s *Store) ListPlanImageSets(ctx context.Context) (map[string][]string, error) {
	return s.listImageSets(ctx, "SELECT id FROM plans", `
		SELECT plan_id, images FROM plan_revisions WHERE images != ''
		UNION ALL SELECT plan_id, images FROM plan_transcript WHERE images != ''`)
}

func (s *Store) listImageSets(ctx context.Context, ownersQuery, imagesQuery string) (map[string][]string, error) {
	var owners []string
	if err := s.db.SelectContext(ctx, &owners, ownersQuery); err != nil {
		return nil, err
	}
	sets := make(map[string][]string, len(owners))
	for _, owner := range owners {
		sets[owner] = nil
	}
	rows, err := s.db.QueryContext(ctx, imagesQuery)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var owner, images string
		if err := rows.Scan(&owner, &images); err != nil {
			return nil, err
		}
		// What belongs to an owner that is gone is named by nothing.
		if _, live := sets[owner]; live {
			sets[owner] = append(sets[owner], images)
		}
	}
	return sets, rows.Err()
}

// orDefault is value, or fallback when value is empty.
func orDefault(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}
