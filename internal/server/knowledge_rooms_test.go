package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/service"
	"github.com/cpave3/legato/internal/storetest"
	"nhooyr.io/websocket"
)

// pageShelf is a knowledge base of pages in memory.
type pageShelf struct {
	mu    sync.Mutex
	pages map[string]string
}

func (p *pageShelf) Read(_ context.Context, path string) (service.KnowledgePageView, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	body, ok := p.pages[path]
	if !ok {
		return service.KnowledgePageView{}, &service.KnowledgeError{Code: service.KnowledgePageNotFound, Message: "no page at that path", Path: path}
	}
	return service.KnowledgePageView{Path: path, Version: "v:" + body, Title: strings.TrimSuffix(path, ".md"), Body: body}, nil
}

func (p *pageShelf) Edit(_ context.Context, _ service.KnowledgeActor, in service.EditPage) (service.WrittenPage, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.pages[in.Path] = in.Body
	return service.WrittenPage{Path: in.Path, Version: "v:" + in.Body}, nil
}

func (p *pageShelf) RootKey(context.Context) string { return "shelf" }

func (p *pageShelf) URLFor(_ context.Context, path string) string { return "obsidian://open?file=" + path }

func roomServer(t *testing.T) (*Server, *service.KnowledgeRooms, string) {
	t.Helper()
	db, err := storetest.Open(t, filepath.Join(t.TempDir(), "legato.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	srv := New(nil, nil, nil, ":0")
	srv.SetAuthToken("secret")
	rooms := service.NewKnowledgeRooms(db, &pageShelf{pages: map[string]string{"Plan.md": "Hello\n"}}, service.KnowledgeRoomOptions{Changed: srv.NotifyKnowledgeRoom})
	srv.SetKnowledgeRooms(rooms, nil)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return srv, rooms, "ws" + strings.TrimPrefix(ts.URL, "http")
}

func readRoomOut(t *testing.T, ctx context.Context, conn *websocket.Conn, want string) roomOut {
	t.Helper()
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			t.Fatalf("waiting for %s: %v", want, err)
		}
		var out roomOut
		if err := json.Unmarshal(data, &out); err != nil {
			t.Fatal(err)
		}
		if out.Type == want {
			return out
		}
	}
}

func TestOpeningAPageInARoomGivesItsText(t *testing.T) {
	t.Parallel()
	srv, _, _ := roomServer(t)
	rec := callAs(srv, "secret", http.MethodPost, "/api/knowledge/rooms", `{"path":"Plan.md"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("open: %d %s", rec.Code, rec.Body)
	}
	var room service.KnowledgeRoomView
	if err := json.Unmarshal(rec.Body.Bytes(), &room); err != nil {
		t.Fatal(err)
	}
	if room.Text != "Hello\n" || room.Version != 0 || room.ID == "" || !room.Saved {
		t.Fatalf("opened room: %+v", room)
	}
	if rec := callAs(srv, "secret", http.MethodPost, "/api/knowledge/rooms", `{"path":"Missing.md"}`); rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "page_not_found") {
		t.Fatalf("opening a missing page: %d %s", rec.Code, rec.Body)
	}
	if rec := callAs(srv, "secret", http.MethodGet, "/api/knowledge/rooms/kr-none", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("reading a room that is not open: %d", rec.Code)
	}
}

func TestAnEditorPushesItsChangesAndHearsEveryoneElses(t *testing.T) {
	t.Parallel()
	_, rooms, base := roomServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	room, err := rooms.Open(ctx, "Plan.md")
	if err != nil {
		t.Fatal(err)
	}
	url := base + "/api/knowledge/rooms/" + room.ID + "/socket?version=0&token=secret"
	a, _, err := websocket.Dial(ctx, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer a.CloseNow()
	b, _, err := websocket.Dial(ctx, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer b.CloseNow()
	if state := readRoomOut(t, ctx, a, "state"); state.State == nil || !state.State.Saved {
		t.Fatalf("first state: %+v", state)
	}
	readRoomOut(t, ctx, b, "state")

	push := `{"type":"push","version":0,"updates":[{"client_id":"tab-a","changes":[5,[0,"!"],1]}]}`
	if err := a.Write(ctx, websocket.MessageText, []byte(push)); err != nil {
		t.Fatal(err)
	}
	if pushed := readRoomOut(t, ctx, a, "pushed"); pushed.Accepted == nil || !*pushed.Accepted || pushed.Version != 1 {
		t.Fatalf("pushed: %+v", pushed)
	}
	got := readRoomOut(t, ctx, b, "updates")
	if len(got.Updates) != 1 || got.Updates[0].ClientID != "tab-a" || string(got.Updates[0].Changes) != `[5,[0,"!"],1]` {
		t.Fatalf("the other editor heard: %+v", got)
	}

	// A push made at the old version is turned away; the editor pulls.
	if err := b.Write(ctx, websocket.MessageText, []byte(push)); err != nil {
		t.Fatal(err)
	}
	if pushed := readRoomOut(t, ctx, b, "pushed"); pushed.Accepted == nil || *pushed.Accepted || pushed.Version != 1 {
		t.Fatalf("a stale push: %+v", pushed)
	}
	if err := b.Write(ctx, websocket.MessageText, []byte(`{"type":"pull","version":0}`)); err != nil {
		t.Fatal(err)
	}
	if again := readRoomOut(t, ctx, b, "updates"); len(again.Updates) != 1 || again.Updates[0].Version != 1 {
		t.Fatalf("pulled: %+v", again)
	}
}

func TestAnEditorIsToldWhenItsRoomCloses(t *testing.T) {
	t.Parallel()
	_, rooms, base := roomServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	room, err := rooms.Open(ctx, "Plan.md")
	if err != nil {
		t.Fatal(err)
	}
	conn, _, err := websocket.Dial(ctx, base+"/api/knowledge/rooms/"+room.ID+"/socket?version=0&token=secret", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	readRoomOut(t, ctx, conn, "state")
	if err := rooms.Close(ctx, room.ID); err != nil {
		t.Fatal(err)
	}
	if closing := readRoomOut(t, ctx, conn, "state"); closing.State == nil || !closing.State.Closing {
		t.Fatalf("closing state: %+v", closing)
	}
	if err := rooms.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	readRoomOut(t, ctx, conn, "closed")
}

func TestARoomsSocketNeedsTheWebToken(t *testing.T) {
	t.Parallel()
	_, rooms, base := roomServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	room, err := rooms.Open(ctx, "Plan.md")
	if err != nil {
		t.Fatal(err)
	}
	_, resp, err := websocket.Dial(ctx, base+"/api/knowledge/rooms/"+room.ID+"/socket?version=0&token=wrong", nil)
	if err == nil || resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("a socket with the wrong token: %v %v", resp, err)
	}
}

func TestARoomPairsOnlyWithARunningAgent(t *testing.T) {
	t.Parallel()
	srv, rooms, _ := roomServer(t)
	room, err := rooms.Open(context.Background(), "Plan.md")
	if err != nil {
		t.Fatal(err)
	}
	rec := callAs(srv, "secret", http.MethodPut, "/api/knowledge/rooms/"+room.ID+"/agent", `{"task_id":"T-none"}`)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "agent_not_running") {
		t.Fatalf("pairing with no running agent: %d %s", rec.Code, rec.Body)
	}
	if rec := callAs(srv, "secret", http.MethodPut, "/api/knowledge/rooms/"+room.ID+"/agent", `{}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("pairing with no task: %d", rec.Code)
	}
	if rec := callAs(srv, "secret", http.MethodDelete, "/api/knowledge/rooms/"+room.ID+"/agent", ""); rec.Code != http.StatusOK {
		t.Fatalf("unpairing: %d %s", rec.Code, rec.Body)
	}
}

// roomVoiceService transcribes every turn as the same words.
type roomVoiceService struct{ fixedTranscription }

func (roomVoiceService) Deliver(context.Context, string, string, string, string, bool) error {
	return nil
}
func (roomVoiceService) AutoSend() bool { return false }

func readRoomVoice(t *testing.T, ctx context.Context, conn *websocket.Conn, kind string) roomVoice {
	t.Helper()
	for {
		out := readRoomOut(t, ctx, conn, "voice")
		if out.Voice != nil && out.Voice.Kind == kind {
			return *out.Voice
		}
	}
}

func TestARoomsMicrophoneSaysWhenItCannotListenOrNobodyHears(t *testing.T) {
	t.Parallel()
	srv, rooms, base := roomServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	room, err := rooms.Open(ctx, "Plan.md")
	if err != nil {
		t.Fatal(err)
	}
	dial := func() *websocket.Conn {
		conn, _, err := websocket.Dial(ctx, base+"/api/knowledge/rooms/"+room.ID+"/socket?version=0&token=secret", nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conn.CloseNow() })
		return conn
	}
	conn := dial()
	if err := conn.Write(ctx, websocket.MessageText, []byte(`{"type":"voice","on":true}`)); err != nil {
		t.Fatal(err)
	}
	if got := readRoomVoice(t, ctx, conn, "unavailable"); !strings.Contains(got.Text, "transcription is off") {
		t.Fatalf("a microphone with no transcription: %+v", got)
	}

	srv.SetVoiceService(roomVoiceService{fixedTranscription{text: "tighten the goals"}}, false)
	conn = dial()
	if err := conn.Write(ctx, websocket.MessageText, []byte(`{"type":"voice","on":true}`)); err != nil {
		t.Fatal(err)
	}
	readRoomVoice(t, ctx, conn, "listening")
	for _, frame := range voiceFrames(1000, 4000) {
		_ = conn.Write(ctx, websocket.MessageBinary, frame)
	}
	for _, frame := range voiceFrames(800, 0) {
		_ = conn.Write(ctx, websocket.MessageBinary, frame)
	}
	if got := readRoomVoice(t, ctx, conn, "failed"); !strings.HasPrefix(got.Text, "no_agent") {
		t.Fatalf("speech in a room with no agent: %+v", got)
	}
}

func TestAPushTheRoomRefusesIsStillAnswered(t *testing.T) {
	t.Parallel()
	_, rooms, base := roomServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	room, err := rooms.Open(ctx, "Plan.md")
	if err != nil {
		t.Fatal(err)
	}
	conn, _, err := websocket.Dial(ctx, base+"/api/knowledge/rooms/"+room.ID+"/socket?version=0&token=secret", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	readRoomOut(t, ctx, conn, "state")
	if err := rooms.Close(ctx, room.ID); err != nil {
		t.Fatal(err)
	}
	push := `{"type":"push","version":0,"updates":[{"client_id":"tab-a","changes":[5,[0,"!"],1]}]}`
	if err := conn.Write(ctx, websocket.MessageText, []byte(push)); err != nil {
		t.Fatal(err)
	}
	if pushed := readRoomOut(t, ctx, conn, "pushed"); pushed.Accepted == nil || *pushed.Accepted {
		t.Fatalf("a push to a closing room: %+v", pushed)
	}
}
