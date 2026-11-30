package server

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/cpave3/legato/internal/service"
)

// workThreadsHandler serves POST /api/work-items/{task_id}/threads
// {kind, thread_id}, which ties a live thread that is tied to no work to a
// card.
func (s *Server) workThreadsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.workItems == nil {
			s.writeError(w, http.StatusServiceUnavailable, "work items unavailable")
			return
		}
		if r.Method != http.MethodPost {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		var in struct {
			Kind     string `json:"kind"`
			ThreadID string `json:"thread_id"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxConditionBody)).Decode(&in); err != nil || in.ThreadID == "" {
			s.writeError(w, http.StatusBadRequest, `give {"kind": "run", "thread_id": "…"}, kind run, loop or agent`)
			return
		}
		if err := s.workItems.ChooseCard(r.Context(), workCaller(r), r.PathValue("task_id"), in.Kind, in.ThreadID); err != nil {
			status := conditionStatus(err)
			if errors.Is(err, service.ErrThreadInvalid) {
				status = http.StatusBadRequest
			}
			s.writeError(w, status, err.Error())
			return
		}
		s.writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	}
}
