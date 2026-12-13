package server

import (
	"context"
	"errors"
	"io"
	"net/http"

	"github.com/cpave3/legato/internal/service"
)

// FindingMarker marks a run's captured review findings
// (service.EvalScoring).
type FindingMarker interface {
	MarkFinding(ctx context.Context, m service.FindingMark) (*service.ReviewFinding, error)
}

// SetFindingMarker enables PUT /api/workflow-runs/{run_id}/scores/findings.
func (s *Server) SetFindingMarker(marker FindingMarker) { s.findingMarker = marker }

// workflowRunFindingMarkHandler serves PUT
// /api/workflow-runs/{run_id}/scores/findings: the operator's mark of one
// captured review finding, {step_path, effect, index, digest?, mark}, real
// or false, made the current one, the earlier kept (LEG-1090). As a human
// score, its class is never and the handler refuses the Reeve and an
// integration again.
func (s *Server) workflowRunFindingMarkHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, reeve := ReeveCaller(r.Context()); reeve {
			s.writeError(w, http.StatusForbidden, "only the operator marks a finding")
			return
		}
		if _, integration := integrationFrom(r.Context()); integration {
			s.writeError(w, http.StatusForbidden, "only the operator marks a finding")
			return
		}
		if s.findingMarker == nil {
			s.writeError(w, http.StatusServiceUnavailable, "finding marks are unavailable")
			return
		}
		var m service.FindingMark
		r.Body = io.NopCloser(io.LimitReader(r.Body, maxHumanScoreBody))
		if err := decodeJSON(r, &m); err != nil {
			s.writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		m.RunID = r.PathValue("run_id")
		finding, err := s.findingMarker.MarkFinding(r.Context(), m)
		switch {
		case errors.Is(err, service.ErrTraceRunNotFound):
			s.writeError(w, http.StatusNotFound, err.Error())
		case errors.Is(err, service.ErrFindingMarkRefused):
			s.writeError(w, http.StatusBadRequest, err.Error())
		case err != nil:
			s.writeError(w, http.StatusInternalServerError, err.Error())
		default:
			s.writeJSON(w, http.StatusOK, finding)
		}
	}
}
