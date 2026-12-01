package server

import (
	"context"
	"errors"
	"net/http"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// WorkItems serves what the state engine keeps, and takes what work items are
// declared to wait for (service.WorkEngine).
type WorkItems interface {
	service.WorkReader
	View(ctx context.Context) (service.WorkView, error)
	Show(ctx context.Context, taskID string) (*service.WorkItemView, error)
	Disagreements(ctx context.Context, open bool) ([]store.WorkDisagreement, error)
	DeclareCondition(ctx context.Context, by service.WorkCaller, taskID, on, reason string) (*service.DeclaredCondition, error)
	ClearCondition(ctx context.Context, by service.WorkCaller, taskID string, id int64) error
	ChooseCard(ctx context.Context, by service.WorkCaller, taskID, kind, threadID string) error
	Nudge(ctx context.Context, by service.WorkCaller, taskID string) (*service.WorkNudged, error)
	Act(ctx context.Context, by service.WorkCaller, taskID string, act service.WorkAct) (*service.WorkActed, error)
	Unact(ctx context.Context, by service.WorkCaller, taskID string, id int64) error
	Park(ctx context.Context, by service.WorkCaller, taskID, reason, confirm string) (*service.WorkPark, error)
	Measures(ctx context.Context, days int) (*service.WorkMeasures, error)
	ClearConditionOn(ctx context.Context, by service.WorkCaller, taskID, on string) error
}

// SetWorkItems serves /api/work-items and the routes under it.
func (s *Server) SetWorkItems(items WorkItems) { s.workItems = items }

// workItemsHandler serves GET /api/work-items: every work item of a lane,
// the lanes' counts, the threads tied to none, how many are parked and the
// load, as of when and from which sources; with ?lane= the items of that lane
// alone.
func (s *Server) workItemsHandler() http.HandlerFunc {
	return s.workItemsRead(func(r *http.Request) (any, error) {
		view, err := s.workItems.View(r.Context())
		if err != nil {
			return nil, err
		}
		return view.InLane(r.URL.Query().Get("lane"))
	})
}

// workItemHandler serves GET /api/work-items/{task_id}: one work item, its
// facts and its changes of state.
func (s *Server) workItemHandler() http.HandlerFunc {
	return s.workItemsRead(func(r *http.Request) (any, error) { return s.workItems.Show(r.Context(), r.PathValue("task_id")) })
}

// workDisagreementsHandler serves GET /api/work-items/disagreements: where a
// surface says otherwise than an item's state, newest first; those that
// stand with ?open=true.
func (s *Server) workDisagreementsHandler() http.HandlerFunc {
	return s.workItemsRead(func(r *http.Request) (any, error) {
		rows, err := s.workItems.Disagreements(r.Context(), r.URL.Query().Get("open") == "true")
		return map[string]any{"disagreements": rows}, err
	})
}

func (s *Server) workItemsRead(read func(*http.Request) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if s.workItems == nil {
			s.writeError(w, http.StatusServiceUnavailable, "work items unavailable")
			return
		}
		out, err := read(r)
		switch {
		case errors.Is(err, store.ErrNotFound):
			s.writeError(w, http.StatusNotFound, "no such work item")
		case errors.Is(err, service.ErrWorkLane):
			s.writeError(w, http.StatusBadRequest, err.Error())
		case err != nil:
			s.writeError(w, http.StatusInternalServerError, err.Error())
		default:
			s.writeJSON(w, http.StatusOK, out)
		}
	}
}

// StartWorkItemEvents sends the engine's writes to the web UI as
// work_items_changed, whichever process made them. A sweep that found
// nothing to write is not sent.
func (s *Server) StartWorkItemEvents() {
	if s.bus == nil {
		return
	}
	ch := s.bus.Subscribe(events.EventWorkItemsChanged)
	go func() {
		for ev := range ch {
			if p, ok := ev.Payload.(events.WorkItemsChangedPayload); ok && (len(p.TaskIDs) > 0 || p.Resync) {
				s.hub.Broadcast(WSMessage{Type: MsgWorkItemsChanged, TaskIDs: p.TaskIDs, Resync: p.Resync, Revision: int(p.Revision)})
			}
		}
	}()
}
