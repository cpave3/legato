package server

import (
	"context"
	"errors"
	"net/http"

	"github.com/cpave3/legato/internal/service"
)

// TraceReader is what the trace route reads: a run's trace, built from the
// tables that own each fact (service.TraceReader).
type TraceReader interface {
	Trace(ctx context.Context, runID string) (*service.RunTrace, error)
}

// SetTraceReader enables GET /api/workflow-runs/{run_id}/trace.
func (s *Server) SetTraceReader(traces TraceReader) { s.traces = traces }

// workflowRunTraceHandler serves GET /api/workflow-runs/{run_id}/trace: each
// step attempt's signals, each with its coverage (spec LEG-905).
func (s *Server) workflowRunTraceHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if s.traces == nil {
			s.writeError(w, http.StatusServiceUnavailable, "traces are unavailable")
			return
		}
		trace, err := s.traces.Trace(r.Context(), r.PathValue("run_id"))
		if errors.Is(err, service.ErrTraceRunNotFound) {
			s.writeError(w, http.StatusNotFound, err.Error())
			return
		}
		if err != nil {
			s.writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		s.writeJSON(w, http.StatusOK, trace)
	}
}
