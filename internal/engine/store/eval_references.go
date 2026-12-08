package store

import "context"

// The reference snapshots of runs (LEG-913, spec LEG-905 § Scorers).

// EvalReferenceSnapshot is one reference of one eval, taken for one run.
// CopyPath is relative to the data folder; Error says why the take failed.
type EvalReferenceSnapshot struct {
	EvalName      string `db:"eval_name" json:"eval"`
	RunID         string `db:"run_id" json:"run_id"`
	ReferenceName string `db:"reference_name" json:"reference"`
	Kind          string `db:"kind" json:"kind"`
	Source        string `db:"source" json:"source"`
	Digest        string `db:"digest" json:"digest,omitempty"`
	CopyPath      string `db:"copy_path" json:"copy_path,omitempty"`
	SizeBytes     int64  `db:"size_bytes" json:"size_bytes"`
	Error         string `db:"error" json:"error,omitempty"`
	TakenMs       int64  `db:"taken_ms" json:"taken_ms"`
}

// PutEvalReferenceSnapshot keeps a snapshot unless the run has one of that
// eval and reference already, which stays: a snapshot is taken once.
// Created says it was kept.
func (s *Store) PutEvalReferenceSnapshot(ctx context.Context, snap EvalReferenceSnapshot) (created bool, err error) {
	result, err := s.db.ExecContext(ctx, `INSERT INTO eval_reference_snapshots (eval_name, run_id, reference_name, kind, source,
		digest, copy_path, size_bytes, error, taken_ms) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (eval_name, run_id, reference_name) DO NOTHING`,
		snap.EvalName, snap.RunID, snap.ReferenceName, snap.Kind, snap.Source, snap.Digest, snap.CopyPath, snap.SizeBytes, snap.Error, snap.TakenMs)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n > 0, err
}

// EvalReferenceSnapshots are the snapshots an eval took for a run, by
// reference name.
func (s *Store) EvalReferenceSnapshots(ctx context.Context, evalName, runID string) ([]EvalReferenceSnapshot, error) {
	var out []EvalReferenceSnapshot
	err := s.db.SelectContext(ctx, &out, `SELECT eval_name, run_id, reference_name, kind, source, digest, copy_path, size_bytes,
		error, taken_ms FROM eval_reference_snapshots WHERE eval_name = ? AND run_id = ? ORDER BY reference_name`, evalName, runID)
	return out, err
}
