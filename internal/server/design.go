package server

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strconv"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// DesignService is what the design routes need (LEG-768).
type DesignService interface {
	TaskDesigns(context.Context, string) ([]service.DesignListItem, error)
	Proposed(context.Context) ([]service.DesignListItem, error)
	List(context.Context) ([]service.DesignPageItem, error)
	WaitingCount(context.Context) (int, error)
	Design(context.Context, string, int) (*service.DesignView, error)
	AddComment(context.Context, string, service.DesignCommentInput) (*store.DesignComment, error)
	UpdateComment(context.Context, string, string, string) (*store.DesignComment, error)
	ResolveComment(context.Context, string, string, bool) (*store.DesignComment, error)
	RequestChanges(context.Context, string) error
	Approve(context.Context, string) error
	Reject(context.Context, string) error
	Reopen(context.Context, string) error
}

// SetDesignService wires designs, and the port of the content origin that
// serves their files (on the same host as this server).
func (s *Server) SetDesignService(svc DesignService, contentPort string) {
	s.designs = svc
	s.designContentPort = contentPort
}

func (s *Server) registerDesignRoutes(mux *routeMux) {
	mux.HandleFunc("/api/tasks/{id}/designs", s.taskDesignsHandler())
	mux.HandleFunc("/api/designs", s.designQueueHandler())
	mux.HandleFunc("/api/designs/{design_id}", s.designHandler())
	mux.HandleFunc("/api/designs/{design_id}/comments", s.designCommentHandler())
	mux.HandleFunc("/api/designs/{design_id}/comments/{comment_id}", s.designCommentUpdateHandler())
	mux.HandleFunc("/api/designs/{design_id}/request-changes", s.designActionHandler(func(ctx context.Context, id string) error { return s.designs.RequestChanges(ctx, id) }))
	mux.HandleFunc("/api/designs/{design_id}/approve", s.designActionHandler(func(ctx context.Context, id string) error { return s.designs.Approve(ctx, id) }))
	mux.HandleFunc("/api/designs/{design_id}/reject", s.designActionHandler(func(ctx context.Context, id string) error { return s.designs.Reject(ctx, id) }))
	mux.HandleFunc("/api/designs/{design_id}/reopen", s.designActionHandler(func(ctx context.Context, id string) error { return s.designs.Reopen(ctx, id) }))
}

func (s *Server) designReady(w http.ResponseWriter, r *http.Request, methods ...string) bool {
	allowed := false
	for _, m := range methods {
		allowed = allowed || r.Method == m
	}
	if !allowed {
		s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return false
	}
	if s.designs == nil {
		s.writeError(w, http.StatusServiceUnavailable, "designs are not available")
		return false
	}
	return true
}

func (s *Server) writeDesignError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		s.writeError(w, http.StatusNotFound, "design not found")
	default:
		s.writeError(w, http.StatusBadRequest, err.Error())
	}
}

// designContentOrigin is the content origin for the host a request came
// to: the same scheme and host, on the content port.
func (s *Server) designContentOrigin(r *http.Request) string {
	if s.designContentPort == "" {
		return ""
	}
	scheme := "http"
	if s.tlsCert != "" || r.TLS != nil {
		scheme = "https"
	}
	host := r.Host
	if h, _, err := net.SplitHostPort(r.Host); err == nil {
		host = h
	}
	return scheme + "://" + net.JoinHostPort(host, s.designContentPort)
}

func (s *Server) taskDesignsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.designReady(w, r, http.MethodGet) {
			return
		}
		items, err := s.designs.TaskDesigns(r.Context(), r.PathValue("id"))
		if errors.Is(err, store.ErrNotFound) {
			s.writeError(w, http.StatusNotFound, "task not found")
			return
		}
		if err != nil {
			s.writeDesignError(w, err)
			return
		}
		s.writeJSON(w, http.StatusOK, map[string]any{"designs": items, "content_origin": s.designContentOrigin(r)})
	}
}

func (s *Server) designQueueHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.designReady(w, r, http.MethodGet) {
			return
		}
		// ?all=true is every design, grouped for the Designs page
		// (LEG-792); without it, the designs that wait for a verdict.
		var items any
		var err error
		if all, _ := strconv.ParseBool(r.URL.Query().Get("all")); all {
			items, err = s.designs.List(r.Context())
		} else {
			items, err = s.designs.Proposed(r.Context())
		}
		if err != nil {
			s.writeDesignError(w, err)
			return
		}
		s.writeJSON(w, http.StatusOK, map[string]any{"designs": items, "content_origin": s.designContentOrigin(r)})
	}
}

// designResponse is a design at a revision, with the origin its frames are
// served from.
type designResponse struct {
	*service.DesignView
	ContentOrigin string `json:"content_origin"`
}

func (s *Server) designHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.designReady(w, r, http.MethodGet) {
			return
		}
		revision := 0
		if raw := r.URL.Query().Get("revision"); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil || n < 1 {
				s.writeError(w, http.StatusBadRequest, "revision must be a revision number")
				return
			}
			revision = n
		}
		view, err := s.designs.Design(r.Context(), r.PathValue("design_id"), revision)
		if err != nil {
			s.writeDesignError(w, err)
			return
		}
		s.writeJSON(w, http.StatusOK, designResponse{DesignView: view, ContentOrigin: s.designContentOrigin(r)})
	}
}

func (s *Server) designCommentHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.designReady(w, r, http.MethodPost) {
			return
		}
		var input service.DesignCommentInput
		if err := decodeJSON(r, &input); err != nil {
			s.writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		comment, err := s.designs.AddComment(r.Context(), r.PathValue("design_id"), input)
		if err != nil {
			s.writeDesignError(w, err)
			return
		}
		s.writeJSON(w, http.StatusCreated, comment)
	}
}

func (s *Server) designCommentUpdateHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.designReady(w, r, http.MethodPatch) {
			return
		}
		var input struct {
			Body     *string `json:"body"`
			Resolved *bool   `json:"resolved"`
		}
		if err := decodeJSON(r, &input); err != nil {
			s.writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if input.Body == nil && input.Resolved == nil {
			s.writeError(w, http.StatusBadRequest, "give body or resolved")
			return
		}
		designID, commentID := r.PathValue("design_id"), r.PathValue("comment_id")
		var comment *store.DesignComment
		var err error
		if input.Body != nil {
			comment, err = s.designs.UpdateComment(r.Context(), designID, commentID, *input.Body)
		}
		if err == nil && input.Resolved != nil {
			comment, err = s.designs.ResolveComment(r.Context(), designID, commentID, *input.Resolved)
		}
		if err != nil {
			s.writeDesignError(w, err)
			return
		}
		s.writeJSON(w, http.StatusOK, comment)
	}
}

// designActionHandler decides a design. The decision stands when its agent
// cannot be told: the answer then carries a warning.
func (s *Server) designActionHandler(action func(context.Context, string) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.designReady(w, r, http.MethodPost) {
			return
		}
		err := action(r.Context(), r.PathValue("design_id"))
		if errors.Is(err, service.ErrDesignAuthorOffline) {
			s.writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "warning": err.Error()})
			return
		}
		if err != nil {
			s.writeDesignError(w, err)
			return
		}
		s.writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	}
}

// StartDesignEvents passes design changes on to the web UI.
func (s *Server) StartDesignEvents() {
	if s.bus == nil {
		return
	}
	ch := s.bus.Subscribe(events.EventDesignChanged)
	go func() {
		for ev := range ch {
			if p, ok := ev.Payload.(events.DesignChangedPayload); ok {
				s.hub.Broadcast(WSMessage{Type: MsgDesignChanged, DesignID: p.DesignID, TaskID: p.TaskID, RevisionID: p.RevisionID, Kind: p.Kind})
			}
		}
	}()
}

// waitingDesigns is how many designs wait for the operator, for the rail;
// none without a design service.
func (s *Server) waitingDesigns(ctx context.Context) (int, error) {
	if s.designs == nil {
		return 0, nil
	}
	return s.designs.WaitingCount(ctx)
}
