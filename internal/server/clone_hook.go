package server

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// CloneHookService shows how a job clone's hook ran, runs it again, and
// reads its output.
type CloneHookService interface {
	View(ctx context.Context, id int64) (service.CloneHookView, error)
	Again(ctx context.Context, id int64) (service.CloneHookView, error)
	Log(ctx context.Context, id int64) ([]byte, error)
}

// SetCloneHookService serves /api/job-clones/{id}/hook.
func (s *Server) SetCloneHookService(svc CloneHookService) { s.cloneHooks = svc }

func (s *Server) cloneHookID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	if s.cloneHooks == nil {
		s.writeError(w, http.StatusServiceUnavailable, "clone hooks are not run here")
		return 0, false
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.writeError(w, http.StatusBadRequest, "a job clone's id is a number")
		return 0, false
	}
	return id, true
}

func (s *Server) writeCloneHookError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, service.ErrNoCloneHook):
		s.writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, store.ErrNotFound):
		s.writeError(w, http.StatusNotFound, "no such job clone, or its hook has not run")
	default:
		s.writeError(w, http.StatusInternalServerError, err.Error())
	}
}

// cloneHookHandler serves /api/job-clones/{id}/hook: GET is how the
// clone's hook last ran (its state, exit code and the names of the files it
// gave, never its output), and POST runs it again on the host and tells the
// clone's agents. 409 when the clone's repository has no hook.
func (s *Server) cloneHookHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := s.cloneHookID(w, r)
		if !ok {
			return
		}
		var view service.CloneHookView
		var err error
		switch r.Method {
		case http.MethodGet:
			view, err = s.cloneHooks.View(r.Context(), id)
		case http.MethodPost:
			view, err = s.cloneHooks.Again(r.Context(), id)
		default:
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if err != nil {
			s.writeCloneHookError(w, err)
			return
		}
		s.writeJSON(w, http.StatusOK, view)
	}
}

// cloneHookLogHandler serves GET /api/job-clones/{id}/hook/log: what the
// hook last printed, as plain text. It may echo a secret, so the route is
// risky: the Reeve reads it only with the operator's approval.
func (s *Server) cloneHookLogHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		id, ok := s.cloneHookID(w, r)
		if !ok {
			return
		}
		data, err := s.cloneHooks.Log(r.Context(), id)
		if err != nil {
			s.writeCloneHookError(w, err)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		_, _ = w.Write(data)
	}
}
