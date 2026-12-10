package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// PluginService is Legato's plugins: Settings › Plugins, and what an agent's
// view offers.
type PluginService interface {
	Dir() string
	List(ctx context.Context) ([]service.PluginListing, error)
	SetEnabled(ctx context.Context, name string, enabled bool) error
	ForAgents(ctx context.Context, agentID string) ([]service.AgentPlugin, error)
	Page(ctx context.Context, name, page string) (string, error)
	Context(ctx context.Context, name, taskID string, from service.ChangesFrom) (*service.PluginContext, error)
	Run(ctx context.Context, name, taskID, action string, args map[string]json.RawMessage) (*service.PluginRun, error)
	Values(ctx context.Context, name, taskID string) ([]store.PluginValue, error)
	Value(ctx context.Context, name, taskID, key string) (*store.PluginValue, error)
	PutValue(ctx context.Context, name, taskID, key string, value json.RawMessage) (*store.PluginValue, error)
	DeleteValue(ctx context.Context, name, taskID, key string) error
	Records(ctx context.Context, name, agentID, since string, limit int) ([]service.PluginRecordView, error)
	Record(ctx context.Context, name, agentID, id string) (*service.PluginRecordView, error)
	File(ctx context.Context, name, agentID, id string) (*service.PluginFileOpen, error)
}

// StartPluginEvents tells web clients when a plugin keeps a record, so an
// open page and the Plugins menu's badges catch up.
func (s *Server) StartPluginEvents() {
	if s.bus == nil {
		return
	}
	ch := s.bus.Subscribe(events.EventPluginRecordsChanged)
	go func() {
		for ev := range ch {
			if p, ok := ev.Payload.(events.PluginRecordsChangedPayload); ok {
				s.hub.Broadcast(WSMessage{Type: MsgPluginRecordsChanged, TaskID: p.AgentID, Plugin: p.Plugin})
			}
		}
	}()
}

// SetPluginService serves /api/settings/plugins and
// /api/agents/{task_id}/plugins.
func (s *Server) SetPluginService(svc PluginService) {
	s.plugins = svc
}

// maxPluginArgs bounds an action's arguments.
const maxPluginArgs = 64 << 10

// routePlugins adds the plugin routes to mux.
func (s *Server) routePlugins(mux *routeMux) {
	mux.HandleFunc("GET /api/settings/plugins", s.plugin(s.listPlugins))
	mux.HandleFunc("PUT /api/settings/plugins/{name}", s.plugin(s.setPlugin))
	mux.HandleFunc("GET /api/agents/{task_id}/plugins", s.plugin(s.agentPlugins))
	mux.HandleFunc("GET /api/agents/{task_id}/plugins/{name}/page", s.plugin(s.pluginPage))
	mux.HandleFunc("GET /api/agents/{task_id}/plugins/{name}/context", s.plugin(s.pluginContext))
	mux.HandleFunc("POST /api/agents/{task_id}/plugins/{name}/actions/{action}", s.plugin(s.runPluginAction))
	mux.HandleFunc("GET /api/agents/{task_id}/plugins/{name}/values", s.plugin(s.pluginValues))
	mux.HandleFunc("GET /api/agents/{task_id}/plugins/{name}/values/{key}", s.plugin(s.pluginValue))
	mux.HandleFunc("PUT /api/agents/{task_id}/plugins/{name}/values/{key}", s.plugin(s.putPluginValue))
	mux.HandleFunc("DELETE /api/agents/{task_id}/plugins/{name}/values/{key}", s.plugin(s.deletePluginValue))
	mux.HandleFunc("GET /api/agents/{task_id}/plugins/{name}/records", s.plugin(s.pluginRecords))
	mux.HandleFunc("GET /api/agents/{task_id}/plugins/{name}/records/{id}", s.plugin(s.pluginRecord))
	mux.HandleFunc("GET /api/agents/{task_id}/plugins/{name}/files/{id}", s.pluginFile)
	mux.HandleFunc("POST /api/agents/{task_id}/plugins/{name}/files/{id}/stream", s.plugin(s.pluginFileStream))
	// Outside /api/ on purpose: a video element sends no token, and the
	// address's own token stands in (plugin_media.go).
	mux.HandleFunc(PluginMediaRoute, s.pluginMediaHandler)
}

// plugin answers a plugin route with what answer returns, or its error.
func (s *Server) plugin(answer func(r *http.Request) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.plugins == nil {
			s.writeError(w, http.StatusServiceUnavailable, "plugins are not available here")
			return
		}
		body, err := answer(r)
		if err != nil {
			s.writeError(w, pluginStatus(err), err.Error())
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		s.writeJSON(w, http.StatusOK, body)
	}
}

// errPluginBody is a request body a plugin route cannot read.
var errPluginBody = errors.New("invalid JSON, or too much of it")

func pluginStatus(err error) int {
	for _, known := range []struct {
		err    error
		status int
	}{
		{service.ErrPluginNotFound, http.StatusNotFound}, {service.ErrPluginAction, http.StatusNotFound}, {store.ErrNotFound, http.StatusNotFound},
		{service.ErrPluginPage, http.StatusNotFound},
		{service.ErrPluginArgs, http.StatusBadRequest}, {service.ErrPluginValue, http.StatusBadRequest}, {service.ErrBadChangesFrom, http.StatusBadRequest},
		{errPluginBody, http.StatusBadRequest},
		{service.ErrPluginBusy, http.StatusConflict}, {service.ErrPluginNoWorkTree, http.StatusConflict}, {service.ErrPluginRequires, http.StatusConflict},
		{service.ErrPluginPaths, http.StatusConflict},
		{service.ErrPluginSandbox, http.StatusServiceUnavailable},
	} {
		if errors.Is(err, known.err) {
			return known.status
		}
	}
	return http.StatusInternalServerError
}

func (s *Server) listPlugins(r *http.Request) (any, error) {
	list, err := s.plugins.List(r.Context())
	return map[string]any{"dir": s.plugins.Dir(), "plugins": list}, err
}

func (s *Server) setPlugin(r *http.Request) (any, error) {
	var req struct {
		Enabled *bool `json:"enabled"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, maxPluginArgs)).Decode(&req); err != nil || req.Enabled == nil {
		return nil, errPluginBody
	}
	name := r.PathValue("name")
	if err := s.plugins.SetEnabled(r.Context(), name, *req.Enabled); err != nil {
		return nil, err
	}
	list, err := s.plugins.List(r.Context())
	if err != nil {
		return nil, err
	}
	for _, plugin := range list {
		if plugin.Name == name {
			return plugin, nil
		}
	}
	return nil, service.ErrPluginNotFound
}

func (s *Server) agentPlugins(r *http.Request) (any, error) {
	list, err := s.plugins.ForAgents(r.Context(), r.PathValue("task_id"))
	return map[string]any{"plugins": list}, err
}

// pluginPage gives a page inside JSON, so it is never served from Legato's
// own address: the web UI draws it in a sandboxed frame. ?page= names one
// of its menu entries' pages; without it, the first entry's.
func (s *Server) pluginPage(r *http.Request) (any, error) {
	html, err := s.plugins.Page(r.Context(), r.PathValue("name"), r.URL.Query().Get("page"))
	return map[string]any{"html": html}, err
}

func (s *Server) pluginRecords(r *http.Request) (any, error) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	list, err := s.plugins.Records(r.Context(), r.PathValue("name"), r.PathValue("task_id"), r.URL.Query().Get("since"), limit)
	return map[string]any{"records": list}, err
}

func (s *Server) pluginRecord(r *http.Request) (any, error) {
	return s.plugins.Record(r.Context(), r.PathValue("name"), r.PathValue("task_id"), r.PathValue("id"))
}

// pluginFile gives a kept file's bytes, as a download that is never drawn
// as a page of Legato's own address: the web UI hands them to the plugin's
// frame.
func (s *Server) pluginFile(w http.ResponseWriter, r *http.Request) {
	if s.plugins == nil {
		s.writeError(w, http.StatusServiceUnavailable, "plugins are not available here")
		return
	}
	file, err := s.plugins.File(r.Context(), r.PathValue("name"), r.PathValue("task_id"), r.PathValue("id"))
	if err != nil {
		s.writeError(w, pluginStatus(err), err.Error())
		return
	}
	defer file.File.Close()
	w.Header().Set("Content-Type", file.MediaType)
	w.Header().Set("Content-Length", strconv.FormatInt(file.Size, 10))
	w.Header().Set("Content-Disposition", "attachment")
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, no-store")
	_, _ = io.Copy(w, io.LimitReader(file.File, file.Size))
}

func (s *Server) pluginContext(r *http.Request) (any, error) {
	return s.plugins.Context(r.Context(), r.PathValue("name"), r.PathValue("task_id"), service.ChangesFrom(r.URL.Query().Get("from")))
}

// runPluginAction runs an action and answers when it ends. It stops when
// the request does.
func (s *Server) runPluginAction(r *http.Request) (any, error) {
	var req struct {
		Args map[string]json.RawMessage `json:"args"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, maxPluginArgs)).Decode(&req); err != nil {
		return nil, errPluginBody
	}
	return s.plugins.Run(r.Context(), r.PathValue("name"), r.PathValue("task_id"), r.PathValue("action"), req.Args)
}

func (s *Server) pluginValues(r *http.Request) (any, error) {
	list, err := s.plugins.Values(r.Context(), r.PathValue("name"), r.PathValue("task_id"))
	values := make([]map[string]any, 0, len(list))
	for _, v := range list {
		values = append(values, map[string]any{"key": v.Key, "updated_at": v.UpdatedAt})
	}
	return map[string]any{"values": values}, err
}

func (s *Server) pluginValue(r *http.Request) (any, error) {
	return pluginValueAnswer(s.plugins.Value(r.Context(), r.PathValue("name"), r.PathValue("task_id"), r.PathValue("key")))
}

func (s *Server) putPluginValue(r *http.Request) (any, error) {
	body, err := io.ReadAll(io.LimitReader(r.Body, service.PluginMaxValueBytes+1))
	if err != nil {
		return nil, errPluginBody
	}
	return pluginValueAnswer(s.plugins.PutValue(r.Context(), r.PathValue("name"), r.PathValue("task_id"), r.PathValue("key"), body))
}

func (s *Server) deletePluginValue(r *http.Request) (any, error) {
	err := s.plugins.DeleteValue(r.Context(), r.PathValue("name"), r.PathValue("task_id"), r.PathValue("key"))
	return map[string]any{"deleted": true}, err
}

func pluginValueAnswer(v *store.PluginValue, err error) (any, error) {
	if err != nil {
		return nil, err
	}
	return map[string]any{"key": v.Key, "value": json.RawMessage(v.Value), "updated_at": v.UpdatedAt}, nil
}
