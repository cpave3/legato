package server

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// CloneProvisionService shows what provisioning gave a job clone, and
// provisions it again.
type CloneProvisionService interface {
	View(ctx context.Context, id int64) (service.CloneProvisionView, error)
	Again(ctx context.Context, id int64, tell bool) (service.CloneProvisionView, error)
}

// SetCloneProvisionService serves /api/job-clones/{id}/provision.
func (s *Server) SetCloneProvisionService(svc CloneProvisionService) { s.cloneProvision = svc }

// cloneProvisionHandler serves /api/job-clones/{id}/provision: GET is what
// the clone was given of the operator's local files (names only) and how its
// commands ended, and POST provisions it again and tells the agents in it.
// 409 while provisioning is off for the clone's repository.
func (s *Server) cloneProvisionHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.cloneProvision == nil {
			s.writeError(w, http.StatusServiceUnavailable, "job clones cannot be provisioned here")
			return
		}
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			s.writeError(w, http.StatusBadRequest, "a job clone's id is a number")
			return
		}
		var view service.CloneProvisionView
		switch r.Method {
		case http.MethodGet:
			view, err = s.cloneProvision.View(r.Context(), id)
		case http.MethodPost:
			view, err = s.cloneProvision.Again(r.Context(), id, true)
		default:
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		switch {
		case err == nil:
			s.writeJSON(w, http.StatusOK, view)
		case errors.Is(err, service.ErrProvisionOff):
			s.writeError(w, http.StatusConflict, err.Error())
		case errors.Is(err, store.ErrNotFound):
			s.writeError(w, http.StatusNotFound, "no such job clone")
		default:
			s.writeError(w, http.StatusInternalServerError, err.Error())
		}
	}
}
