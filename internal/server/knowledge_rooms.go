package server

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
	"nhooyr.io/websocket"
)

// Knowledge rooms (LEG-1048): a page of the knowledge base edited live.
// The routes open, list and close rooms; each editor keeps one WebSocket
// to its room, over which it pushes its change sets and hears every
// update, in the @codemirror/collab protocol. See docs/ai/knowledge.md
// § Rooms.

// KnowledgeRoomService is what the room routes ask (service.KnowledgeRooms).
type KnowledgeRoomService interface {
	Open(ctx context.Context, path string) (service.KnowledgeRoomView, error)
	Get(ctx context.Context, id string) (service.KnowledgeRoomView, error)
	State(ctx context.Context, id string) (service.KnowledgeRoomState, int64, error)
	List(ctx context.Context) ([]service.KnowledgeRoomSummary, error)
	Updates(ctx context.Context, id string, since int64) ([]service.KnowledgeRoomUpdate, error)
	Push(ctx context.Context, id string, from int64, pushes []service.RoomPush, author service.RoomAuthor) (bool, int64, error)
	Seen(ctx context.Context, id string) error
	Close(ctx context.Context, id string) error
	Pair(ctx context.Context, id, taskID string) error
	Unpair(ctx context.Context, id string) error
	Say(ctx context.Context, id, text string) error
	SetSelection(ctx context.Context, id string, from, to int, version int64) error
}

// KnowledgePageSearch finds pages to open (service.KnowledgeService).
type KnowledgePageSearch interface {
	Search(ctx context.Context, q service.SearchQuery) ([]service.SearchResult, error)
}

// SetKnowledgeRooms serves the knowledge rooms and the page search.
func (s *Server) SetKnowledgeRooms(rooms KnowledgeRoomService, pages KnowledgePageSearch) {
	s.rooms, s.roomPages = rooms, pages
}

const (
	// roomRequestLimit bounds the body of a room's REST request.
	roomRequestLimit = 64 << 10
	// roomSocketSuffix ends a room's WebSocket path.
	roomSocketSuffix = "/socket"
	// roomSocketPoll is how often a socket looks for updates it was not
	// told of, and tells the room someone is there.
	roomSocketPoll = 5 * time.Second
	// roomOutQueue is how many messages may wait for a slow editor before
	// its socket is closed; it then reconnects and catches up.
	roomOutQueue = 256
)

// isRoomSocketPath is whether a path is a room's WebSocket, which takes
// its token in the query as /ws does.
func isRoomSocketPath(p string) bool {
	return strings.HasPrefix(p, "/api/knowledge/rooms/") && strings.HasSuffix(p, roomSocketSuffix)
}

// roomHub wakes the sockets of a room when it changes.
type roomHub struct {
	mu   sync.Mutex
	subs map[string]map[chan struct{}]struct{}
}

func (h *roomHub) subscribe(id string) (chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	h.mu.Lock()
	if h.subs == nil {
		h.subs = map[string]map[chan struct{}]struct{}{}
	}
	if h.subs[id] == nil {
		h.subs[id] = map[chan struct{}]struct{}{}
	}
	h.subs[id][ch] = struct{}{}
	h.mu.Unlock()
	return ch, func() {
		h.mu.Lock()
		delete(h.subs[id], ch)
		if len(h.subs[id]) == 0 {
			delete(h.subs, id)
		}
		h.mu.Unlock()
	}
}

func (h *roomHub) notify(id string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.subs[id] {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// NotifyKnowledgeRoom wakes the sockets of a room that changed.
func (s *Server) NotifyKnowledgeRoom(id string) { s.roomHub.notify(id) }

// StartKnowledgeRoomEvents wakes the room sockets on each
// EventKnowledgeRoomChanged, which this process's rooms publish and IPC
// brings from the others.
func (s *Server) StartKnowledgeRoomEvents() {
	if s.bus == nil {
		return
	}
	ch := s.bus.Subscribe(events.EventKnowledgeRoomChanged)
	go func() {
		for ev := range ch {
			if p, ok := ev.Payload.(events.KnowledgeRoomChangedPayload); ok {
				s.roomHub.notify(p.RoomID)
			}
		}
	}()
}

// roomError writes a room or knowledge error with its status.
func (s *Server) roomError(w http.ResponseWriter, err error) {
	var kerr *service.KnowledgeError
	switch {
	case errors.Is(err, service.ErrKnowledgeRoomNotFound):
		s.writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error(), "code": "room_not_found"})
	case errors.Is(err, service.ErrKnowledgeRoomAgentNotRunning):
		s.writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error(), "code": "agent_not_running"})
	case errors.Is(err, service.ErrKnowledgeRoomAgentRefused):
		s.writeJSON(w, http.StatusForbidden, map[string]string{"error": err.Error(), "code": "agent_refused"})
	case errors.Is(err, service.ErrKnowledgeRoomClosing):
		s.writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error(), "code": "room_closing"})
	case errors.As(err, &kerr):
		status := http.StatusBadRequest
		switch kerr.Code {
		case service.KnowledgePageNotFound:
			status = http.StatusNotFound
		case service.KnowledgeOff, service.KnowledgeUnavailable:
			status = http.StatusServiceUnavailable
		}
		s.writeJSON(w, status, map[string]string{"error": kerr.Error(), "code": kerr.Code})
	default:
		s.writeError(w, http.StatusInternalServerError, err.Error())
	}
}

func (s *Server) roomsReady(w http.ResponseWriter) bool {
	if s.rooms == nil {
		s.writeError(w, http.StatusServiceUnavailable, "knowledge rooms are not served here")
		return false
	}
	return true
}

// knowledgePagesHandler serves GET /api/knowledge/pages?q=&limit=: the
// pages a search finds, or the newest pages with no words.
func (s *Server) knowledgePagesHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.roomPages == nil {
			s.writeError(w, http.StatusServiceUnavailable, "the knowledge base is not served here")
			return
		}
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		results, err := s.roomPages.Search(r.Context(), service.SearchQuery{Query: r.URL.Query().Get("q"), Limit: limit, Recent: true})
		if err != nil {
			s.roomError(w, err)
			return
		}
		s.writeJSON(w, http.StatusOK, map[string]any{"pages": results})
	}
}

// knowledgeRoomsListHandler serves GET /api/knowledge/rooms.
func (s *Server) knowledgeRoomsListHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.roomsReady(w) {
			return
		}
		rooms, err := s.rooms.List(r.Context())
		if err != nil {
			s.roomError(w, err)
			return
		}
		s.writeJSON(w, http.StatusOK, map[string]any{"rooms": rooms})
	}
}

// knowledgeRoomOpenHandler serves POST /api/knowledge/rooms {path}: opens
// a page's room, or joins the one open.
func (s *Server) knowledgeRoomOpenHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.roomsReady(w) {
			return
		}
		var req struct {
			Path string `json:"path"`
		}
		r.Body = http.MaxBytesReader(w, r.Body, roomRequestLimit)
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.Path) == "" {
			s.writeError(w, http.StatusBadRequest, "path is required")
			return
		}
		room, err := s.rooms.Open(r.Context(), req.Path)
		if err != nil {
			s.roomError(w, err)
			return
		}
		s.writeJSON(w, http.StatusOK, room)
	}
}

// knowledgeRoomHandler serves GET and DELETE /api/knowledge/rooms/{id}.
func (s *Server) knowledgeRoomHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.roomsReady(w) {
			return
		}
		id := r.PathValue("id")
		if r.Method == http.MethodDelete {
			if err := s.rooms.Close(r.Context(), id); err != nil {
				s.roomError(w, err)
				return
			}
			s.writeJSON(w, http.StatusAccepted, map[string]string{"status": "closing"})
			return
		}
		room, err := s.rooms.Get(r.Context(), id)
		if err != nil {
			s.roomError(w, err)
			return
		}
		s.writeJSON(w, http.StatusOK, room)
	}
}

// knowledgeRoomAgentHandler serves PUT /api/knowledge/rooms/{id}/agent
// {task_id}, which pairs the room with the task's running agent, and
// DELETE, which leaves it with none.
func (s *Server) knowledgeRoomAgentHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.roomsReady(w) {
			return
		}
		id := r.PathValue("id")
		var err error
		if r.Method == http.MethodDelete {
			err = s.rooms.Unpair(r.Context(), id)
		} else {
			var req struct {
				TaskID string `json:"task_id"`
			}
			r.Body = http.MaxBytesReader(w, r.Body, roomRequestLimit)
			if derr := json.NewDecoder(r.Body).Decode(&req); derr != nil || strings.TrimSpace(req.TaskID) == "" {
				s.writeError(w, http.StatusBadRequest, "task_id is required")
				return
			}
			err = s.rooms.Pair(r.Context(), id, strings.TrimSpace(req.TaskID))
		}
		if err != nil {
			s.roomError(w, err)
			return
		}
		room, err := s.rooms.Get(r.Context(), id)
		if err != nil {
			s.roomError(w, err)
			return
		}
		s.writeJSON(w, http.StatusOK, room)
	}
}

// roomIn is a message from an editor: push its change sets made at
// Version, or pull the updates after Version.
type roomIn struct {
	Type    string             `json:"type"`
	Version int64              `json:"version"`
	Updates []service.RoomPush `json:"updates,omitempty"`
	// On turns the editor's microphone on or off (type voice); its audio
	// comes as binary frames, 16 kHz mono s16le PCM.
	On bool `json:"on,omitempty"`
	// From and To are the operator's selection at Version (type
	// selection), in UTF-16 positions; an empty range clears it.
	From int `json:"from,omitempty"`
	To   int `json:"to,omitempty"`
}

// roomVoice is what the room's microphone heard: Kind listening, off,
// speech, partial, heard (sent to the agent; ToTextMs from the end of
// speech to its text), failed (a turn not sent; Text says why) or
// unavailable (this Legato cannot listen; the editor turns its microphone
// off).
type roomVoice struct {
	Kind     string `json:"kind"`
	Text     string `json:"text,omitempty"`
	ToTextMs int64  `json:"to_text_ms,omitempty"`
}

// roomOut is a message to an editor: updates (after its version), pushed
// (whether its push was taken), state (how saving stands), closed, or
// error.
type roomOut struct {
	Type     string                        `json:"type"`
	Version  int64                         `json:"version,omitempty"`
	Accepted *bool                         `json:"accepted,omitempty"`
	Updates  []service.KnowledgeRoomUpdate `json:"updates,omitempty"`
	State    *service.KnowledgeRoomState   `json:"state,omitempty"`
	Voice    *roomVoice                    `json:"voice,omitempty"`
	Error    string                        `json:"error,omitempty"`
}

// knowledgeRoomSocketHandler serves GET /api/knowledge/rooms/{id}/socket
// ?version=N: an editor's live connection to its room, starting from the
// version it loaded.
func (s *Server) knowledgeRoomSocketHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.roomsReady(w) {
			return
		}
		id := r.PathValue("id")
		since, err := strconv.ParseInt(r.URL.Query().Get("version"), 10, 64)
		if err != nil || since < 0 {
			s.writeError(w, http.StatusBadRequest, "version is required")
			return
		}
		if _, _, err := s.rooms.State(r.Context(), id); err != nil {
			s.roomError(w, err)
			return
		}
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer conn.CloseNow()
		conn.SetReadLimit(4 << 20)
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()

		wake, unsubscribe := s.roomHub.subscribe(id)
		defer unsubscribe()
		sock := &roomSocket{s: s, id: id, conn: conn, cancel: cancel, out: make(chan roomOut, roomOutQueue), pulls: make(chan int64, 1)}
		sock.mic = &roomMic{s: s, id: id, send: sock.send}
		defer sock.mic.off()
		go sock.write(ctx)
		go s.pumpRoom(ctx, id, since, wake, sock.pulls, sock.send)
		sock.read(ctx)
	}
}

// roomSocket is one editor's connection to its room: what it reads goes
// to the room, and what the room sends goes out through one writer.
type roomSocket struct {
	s      *Server
	id     string
	conn   *websocket.Conn
	cancel context.CancelFunc
	out    chan roomOut
	pulls  chan int64
	mic    *roomMic
}

// send queues a message for the editor; an editor that does not keep up
// is disconnected, and catches up when it connects again.
func (r *roomSocket) send(m roomOut) {
	select {
	case r.out <- m:
	default:
		r.cancel()
	}
}

// write sends the queued messages until the connection ends, closing it
// after closed.
func (r *roomSocket) write(ctx context.Context) {
	defer r.cancel()
	for {
		select {
		case <-ctx.Done():
			return
		case m := <-r.out:
			data, err := json.Marshal(m)
			if err != nil {
				continue
			}
			wctx, wcancel := context.WithTimeout(ctx, 5*time.Second)
			err = r.conn.Write(wctx, websocket.MessageText, data)
			wcancel()
			if err != nil {
				return
			}
			if m.Type == "closed" {
				r.conn.Close(websocket.StatusNormalClosure, "the room closed")
				return
			}
		}
	}
}

// read handles the editor's frames until the connection ends: audio for
// the microphone, JSON messages for the room.
func (r *roomSocket) read(ctx context.Context) {
	for {
		typ, data, err := r.conn.Read(ctx)
		if err != nil {
			return
		}
		if typ == websocket.MessageBinary {
			r.mic.audio(data)
			continue
		}
		var msg roomIn
		if json.Unmarshal(data, &msg) == nil {
			r.handle(ctx, msg)
		}
	}
}

func (r *roomSocket) handle(ctx context.Context, msg roomIn) {
	switch msg.Type {
	case "push":
		r.push(ctx, msg)
	case "pull":
		select {
		case r.pulls <- msg.Version:
		default:
		}
	case "voice":
		if msg.On {
			r.mic.on()
		} else {
			r.mic.off()
		}
	case "selection":
		// codeeval-ignore lost-errors/error-to-success: a selection only helps the agent read "this"; the next one replaces it.
		_ = r.s.rooms.SetSelection(ctx, r.id, msg.From, msg.To, msg.Version)
	}
}

// push adds the editor's change sets and says whether the room took them.
func (r *roomSocket) push(ctx context.Context, msg roomIn) {
	accepted, version, err := r.s.rooms.Push(ctx, r.id, msg.Version, msg.Updates, service.RoomAuthor{Kind: service.RoomAuthorOperator})
	if err != nil {
		// Every push is answered, so the editor never waits on one.
		r.send(roomOut{Type: "error", Error: err.Error()})
		accepted = false
	}
	r.send(roomOut{Type: "pushed", Accepted: &accepted, Version: version})
	r.s.roomHub.notify(r.id)
}

// roomMic is an editor's open microphone in its room: what it hears goes
// to the room's paired agent as a spoken turn.
type roomMic struct {
	s        *Server
	id       string
	send     func(roomOut)
	mu       sync.Mutex
	listener *service.VoiceListener
}

func (m *roomMic) on() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.listener != nil {
		return
	}
	transcriber, ok := m.s.voiceSvc.(service.PCMTranscriber)
	if m.s.voiceSvc == nil || !ok {
		m.send(roomOut{Type: "voice", Voice: &roomVoice{Kind: "unavailable", Text: "transcription is off on this Legato: turn on dictation in Settings › Input and terminal"}})
		return
	}
	m.listener = service.NewVoiceListener(service.VoiceListenerOptions{Transcription: transcriber, Partials: true}, m.heard)
	m.send(roomOut{Type: "voice", Voice: &roomVoice{Kind: "listening"}})
}

func (m *roomMic) off() {
	m.mu.Lock()
	listener := m.listener
	m.listener = nil
	m.mu.Unlock()
	if listener != nil {
		listener.Close()
		m.send(roomOut{Type: "voice", Voice: &roomVoice{Kind: "off"}})
	}
}

func (m *roomMic) audio(pcm []byte) {
	m.mu.Lock()
	listener := m.listener
	m.mu.Unlock()
	if listener != nil {
		listener.Audio(pcm)
	}
}

// heard passes on what the microphone heard, and sends a turn to the
// paired agent; the time from the end of speech to its text is logged.
func (m *roomMic) heard(ev service.VoiceListenerEvent) {
	out := &roomVoice{Kind: ev.Kind, Text: ev.Text}
	if ev.Kind == service.VoiceHeard {
		out.ToTextMs = ev.Ready.Sub(ev.SpeechEnd).Milliseconds()
		if err := m.s.rooms.Say(context.Background(), m.id, ev.Text); err != nil {
			out = &roomVoice{Kind: service.VoiceFailed, Text: err.Error()}
		} else {
			log.Printf("room voice: %s: text %d ms after speech ended, sent to the agent %d ms after", m.id, out.ToTextMs, time.Since(ev.Ready).Milliseconds())
		}
	}
	m.send(roomOut{Type: "voice", Voice: out})
}

// pumpRoom sends an editor every update after the version it has, and how
// saving stands when that changes, whenever the room is changed, at a
// pull, and every roomSocketPoll, at which it also tells the room someone
// is there. When the room is gone it sends closed.
func (s *Server) pumpRoom(ctx context.Context, id string, sent int64, wake <-chan struct{}, pulls <-chan int64, send func(roomOut)) {
	poll := time.NewTicker(roomSocketPoll)
	defer poll.Stop()
	var lastState *service.KnowledgeRoomState
	seen := func() {
		// codeeval-ignore lost-errors/error-to-success: being seen only keeps the room watched; the next poll tells it again.
		_ = s.rooms.Seen(ctx, id)
	}
	flush := func() bool {
		state, _, err := s.rooms.State(ctx, id)
		if errors.Is(err, service.ErrKnowledgeRoomNotFound) {
			send(roomOut{Type: "closed"})
			return false
		}
		if err != nil {
			return true
		}
		for {
			updates, err := s.rooms.Updates(ctx, id, sent)
			if err != nil || len(updates) == 0 {
				break
			}
			sent = updates[len(updates)-1].Version
			send(roomOut{Type: "updates", Updates: updates})
			if len(updates) < store.KnowledgeRoomUpdatesLimit {
				break
			}
		}
		if lastState == nil || *lastState != state {
			lastState = &state
			send(roomOut{Type: "state", State: &state, Version: sent})
		}
		return true
	}
	seen()
	if !flush() {
		return
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-wake:
		case v := <-pulls:
			sent = v
		case <-poll.C:
			seen()
		}
		if !flush() {
			return
		}
	}
}
