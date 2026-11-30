package server

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/cpave3/legato/internal/service"
)

// TokenUsageSource makes token usage reports (service.TokenUsageReports).
type TokenUsageSource interface {
	Report(ctx context.Context, q service.UsageQuery) (*service.UsageReport, error)
}

// SetTokenUsage serves token usage at /api/report/usage.
func (s *Server) SetTokenUsage(usage TokenUsageSource) { s.tokenUsage = usage }

// tokenUsageHandler serves GET /api/report/usage: what agents' model
// requests used, grouped and filtered (service.UsageQueryFrom).
func (s *Server) tokenUsageHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if s.tokenUsage == nil {
			s.writeError(w, http.StatusServiceUnavailable, "token usage is not available")
			return
		}
		values := r.URL.Query()
		// The web UI's own: which token a plain link carries.
		values.Del("token")
		q, err := service.UsageQueryFrom(values, time.Now())
		if err != nil {
			s.writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		report, err := s.tokenUsage.Report(r.Context(), q)
		if errors.Is(err, service.ErrUsageQuery) {
			s.writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if err != nil {
			s.writeError(w, http.StatusInternalServerError, "could not read token usage")
			return
		}
		s.writeJSON(w, http.StatusOK, report)
	}
}
