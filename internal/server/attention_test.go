package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/service"
	"github.com/cpave3/legato/internal/storetest"
	"nhooyr.io/websocket"
)

type testAttentionProducer struct {
	items []service.AttentionInput
}

func (p *testAttentionProducer) Producer() string { return "test" }
func (p *testAttentionProducer) Snapshot(context.Context) ([]service.AttentionInput, error) {
	return p.items, nil
}
func (p *testAttentionProducer) Execute(_ context.Context, request service.AttentionActionRequest) error {
	if request.ActionID == "resolve" {
		p.items = nil
	}
	if request.ActionID == "start" {
		return &service.AttentionElsewhereError{Err: fmt.Errorf("review_loop_active: held"), Href: "/workflows/runs/wr-1"}
	}
	return nil
}

func TestAttentionAPIExecutesSourceActionAndRefreshesQueue(t *testing.T) {
	t.Parallel()
	db, err := storetest.Open(t, filepath.Join(t.TempDir(), "attention-api.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	attention := service.NewAttentionService(db, nil)
	producer := &testAttentionProducer{items: []service.AttentionInput{{
		SignalKind: service.AttentionSignalPlanDecision,
		SourceKey:  "request-1", SourceRevision: "1", Title: "Decision needed", Reason: "Choose a path",
		Category: "approval", Urgency: "high",
		Navigation: service.AttentionNavigation{Kind: "task", Target: "task-1"},
		Actions: []service.AttentionAction{{
			ID: "resolve", Label: "Resolve", Kind: "execute", RequiresConfirm: true,
		}},
	}}}
	if err := attention.RegisterProducer(producer); err != nil {
		t.Fatal(err)
	}
	if err := attention.RegisterHandler(producer.Producer(), producer); err != nil {
		t.Fatal(err)
	}
	if err := attention.Reconcile(context.Background(), producer.Producer()); err != nil {
		t.Fatal(err)
	}

	srv := New(nil, nil, nil, "")
	srv.SetAttentionService(attention)

	list := httptest.NewRecorder()
	srv.Handler().ServeHTTP(list, httptest.NewRequest(http.MethodGet, "/api/attention", nil))
	if list.Code != http.StatusOK {
		t.Fatalf("list status = %d, body = %s", list.Code, list.Body.String())
	}
	var response struct {
		Items []service.AttentionItem `json:"items"`
		Total int                     `json:"total"`
	}
	if err := json.Unmarshal(list.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Total != 1 || len(response.Items) != 1 {
		t.Fatalf("response = %+v", response)
	}

	body := strings.NewReader(`{"expected_revision":"1","confirmed":true}`)
	action := httptest.NewRecorder()
	path := "/api/attention/" + response.Items[0].ID + "/actions/resolve"
	srv.Handler().ServeHTTP(action, httptest.NewRequest(http.MethodPost, path, body))
	if action.Code != http.StatusNoContent {
		t.Fatalf("action status = %d, body = %s", action.Code, action.Body.String())
	}

	list = httptest.NewRecorder()
	srv.Handler().ServeHTTP(list, httptest.NewRequest(http.MethodGet, "/api/attention", nil))
	if err := json.Unmarshal(list.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Total != 0 || len(response.Items) != 0 {
		t.Fatalf("resolved item remains in queue: %+v", response)
	}
}

func TestAttentionAPIDismissesItemAtCurrentRevision(t *testing.T) {
	t.Parallel()
	db, err := storetest.Open(t, filepath.Join(t.TempDir(), "attention-dismiss.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	attention := service.NewAttentionService(db, nil)
	producer := &testAttentionProducer{items: []service.AttentionInput{{
		SignalKind: service.AttentionSignalPlanDecision,
		SourceKey:  "request-2", SourceRevision: "3", Title: "Decision needed", Reason: "Choose a path",
		Category: "approval", Urgency: "normal",
		Navigation: service.AttentionNavigation{Kind: "task", Target: "task-2"},
		Actions:    []service.AttentionAction{{ID: "open", Label: "Open", Kind: "navigate"}},
	}}}
	if err := attention.RegisterProducer(producer); err != nil {
		t.Fatal(err)
	}
	if err := attention.Reconcile(context.Background(), producer.Producer()); err != nil {
		t.Fatal(err)
	}

	srv := New(nil, nil, nil, "")
	srv.SetAttentionService(attention)

	list := httptest.NewRecorder()
	srv.Handler().ServeHTTP(list, httptest.NewRequest(http.MethodGet, "/api/attention", nil))
	var response struct {
		Items []service.AttentionItem `json:"items"`
	}
	if err := json.Unmarshal(list.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if len(response.Items) != 1 {
		t.Fatalf("items = %+v", response.Items)
	}

	dismiss := httptest.NewRecorder()
	body := strings.NewReader(`{"expected_revision":"3"}`)
	srv.Handler().ServeHTTP(dismiss, httptest.NewRequest(http.MethodPost, "/api/attention/"+response.Items[0].ID+"/dismiss", body))
	if dismiss.Code != http.StatusNoContent {
		t.Fatalf("dismiss status = %d, body = %s", dismiss.Code, dismiss.Body.String())
	}

	list = httptest.NewRecorder()
	srv.Handler().ServeHTTP(list, httptest.NewRequest(http.MethodGet, "/api/attention", nil))
	if err := json.Unmarshal(list.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if len(response.Items) != 0 {
		t.Fatalf("dismissed item remains active: %+v", response.Items)
	}
}

func TestAttentionAPIRejectsStaleActionWithConflict(t *testing.T) {
	t.Parallel()
	db, err := storetest.Open(t, filepath.Join(t.TempDir(), "attention-stale.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	attention := service.NewAttentionService(db, nil)
	producer := &testAttentionProducer{items: []service.AttentionInput{{
		SignalKind: service.AttentionSignalPlanDecision,
		SourceKey:  "request-3", SourceRevision: "2", Title: "Decision needed", Reason: "Choose a path",
		Category: "approval", Urgency: "high",
		Navigation: service.AttentionNavigation{Kind: "task", Target: "task-3"},
		Actions: []service.AttentionAction{{
			ID: "resolve", Label: "Resolve", Kind: "execute", RequiresConfirm: true,
		}},
	}}}
	if err := attention.RegisterProducer(producer); err != nil {
		t.Fatal(err)
	}
	if err := attention.RegisterHandler(producer.Producer(), producer); err != nil {
		t.Fatal(err)
	}
	if err := attention.Reconcile(context.Background(), producer.Producer()); err != nil {
		t.Fatal(err)
	}

	srv := New(nil, nil, nil, "")
	srv.SetAttentionService(attention)

	list := httptest.NewRecorder()
	srv.Handler().ServeHTTP(list, httptest.NewRequest(http.MethodGet, "/api/attention", nil))
	var response struct {
		Items []service.AttentionItem `json:"items"`
	}
	if err := json.Unmarshal(list.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}

	body := strings.NewReader(`{"expected_revision":"1","confirmed":true}`)
	action := httptest.NewRecorder()
	srv.Handler().ServeHTTP(action, httptest.NewRequest(http.MethodPost, "/api/attention/"+response.Items[0].ID+"/actions/resolve", body))
	if action.Code != http.StatusConflict {
		t.Fatalf("stale action status = %d, body = %s", action.Code, action.Body.String())
	}
}

func TestAttentionChangedEventBroadcastsToWebSocket(t *testing.T) {
	t.Parallel()
	bus := events.New()
	srv := NewWithSwarm(nil, nil, nil, "", nil, bus, "")
	srv.StartAttentionEvents()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() { _ = srv.Serve(ln) }()
	defer srv.Stop(context.Background())

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, fmt.Sprintf("ws://%s/ws", ln.Addr()), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "")

	if _, _, err := conn.Read(ctx); err != nil { // initial agent_list
		t.Fatal(err)
	}

	bus.Publish(events.Event{Type: events.EventAttentionChanged, Payload: events.AttentionChangedPayload{
		ItemID: "att-1", Producer: "plans", SourceKey: "pl-1", Kind: "upserted",
	}})

	_, data, err := conn.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var msg WSMessage
	if err := json.Unmarshal(data, &msg); err != nil {
		t.Fatal(err)
	}
	if msg.Type != MsgAttentionChanged || msg.ItemID != "att-1" || msg.Producer != "plans" || msg.SourceKey != "pl-1" || msg.Kind != "upserted" {
		t.Fatalf("unexpected message: %+v", msg)
	}
}

func TestAttentionAPIAndCountShareHighSignalPolicy(t *testing.T) {
	t.Parallel()
	db, err := storetest.Open(t, filepath.Join(t.TempDir(), "attention-policy.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	attention := service.NewAttentionService(db, nil)
	included := []string{
		service.AttentionSignalPlanDecision,
		service.AttentionSignalReviewReady,
		service.AttentionSignalPRMergeBlocked,
		service.AttentionSignalAgentWaiting,
		service.AttentionSignalAgentError,
		service.AttentionSignalWorkflowManualGate,
		service.AttentionSignalWorkflowWaitingAgent,
		service.AttentionSignalWorkflowFailed,
		service.AttentionSignalWorkflowTriggerInput,
		service.AttentionSignalWorkflowTriggerConfirmation,
		service.AttentionSignalWorkflowTriggerFailed,
	}
	excluded := []string{service.AttentionSignalWorkflowCompletion, service.AttentionSignalLearningCuratorWork}
	for index, signal := range append(included, excluded...) {
		input := service.AttentionInput{
			Producer: "policy", SignalKind: signal, SourceKey: fmt.Sprintf("source-%d", index), SourceRevision: "1",
			Title: signal, Reason: "Policy test", Category: "test", Urgency: "normal",
			Navigation: service.AttentionNavigation{Kind: "task", Target: "task-1"},
		}
		if _, err := attention.Upsert(context.Background(), input); err != nil {
			t.Fatal(err)
		}
	}
	count, err := attention.Count(context.Background())
	if err != nil || count != len(included) {
		t.Fatalf("count = %d, err = %v", count, err)
	}

	srv := New(nil, nil, nil, "")
	srv.SetAttentionService(attention)
	response := httptest.NewRecorder()
	srv.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/attention", nil))
	var body struct {
		Items []service.AttentionItem `json:"items"`
		Total int                     `json:"total"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Total != count || len(body.Items) != count {
		t.Fatalf("response = %+v, count = %d", body, count)
	}
	kinds := map[string]bool{}
	for _, item := range body.Items {
		kinds[item.SignalKind] = true
	}
	for _, signal := range included {
		if !kinds[signal] {
			t.Errorf("included signal %q missing from response", signal)
		}
	}
	for _, signal := range excluded {
		if kinds[signal] {
			t.Errorf("excluded signal %q present in response", signal)
		}
	}
}

// An action refused because what it would start is going already answers
// 409 with where it is, which the web UI opens instead (LEG-597).
func TestAttentionAPIAnswersARefusalElsewhereWithWhereItIs(t *testing.T) {
	t.Parallel()
	db, err := storetest.Open(t, filepath.Join(t.TempDir(), "attention-elsewhere.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	attention := service.NewAttentionService(db, nil)
	producer := &testAttentionProducer{items: []service.AttentionInput{{
		SignalKind: service.AttentionSignalPRsUnreviewed,
		SourceKey:  "local-1", SourceRevision: "1", Title: "Not reviewed", Reason: "Done",
		Category: "review", Urgency: "normal",
		Navigation: service.AttentionNavigation{Kind: "task", Target: "local-1"},
		Actions:    []service.AttentionAction{{ID: "start", Label: "Start review passes", Kind: "execute"}},
	}}}
	if err := attention.RegisterProducer(producer); err != nil {
		t.Fatal(err)
	}
	if err := attention.RegisterHandler(producer.Producer(), producer); err != nil {
		t.Fatal(err)
	}
	if err := attention.Reconcile(context.Background(), producer.Producer()); err != nil {
		t.Fatal(err)
	}
	srv := New(nil, nil, nil, "")
	srv.SetAttentionService(attention)
	items, err := attention.List(context.Background(), service.AttentionFilter{})
	if err != nil || len(items) != 1 {
		t.Fatalf("items %+v, %v", items, err)
	}

	action := httptest.NewRecorder()
	srv.Handler().ServeHTTP(action, httptest.NewRequest(http.MethodPost, "/api/attention/"+items[0].ID+"/actions/start", strings.NewReader(`{"expected_revision":"1"}`)))
	var body struct {
		Error string `json:"error"`
		Href  string `json:"href"`
	}
	_ = json.Unmarshal(action.Body.Bytes(), &body)
	if action.Code != http.StatusConflict || body.Href != "/workflows/runs/wr-1" || !strings.Contains(body.Error, "review_loop_active") {
		t.Fatalf("status %d, body %s", action.Code, action.Body.String())
	}
}

// Dismissing takes the item's revision as GET gives it (source_revision) or
// as an action does (expected_revision). With none, or one the item has
// moved on from, it dismisses nothing and says what to send.
func TestAttentionAPIDismissTakesTheRevisionTheListGives(t *testing.T) {
	t.Parallel()
	db, err := storetest.Open(t, filepath.Join(t.TempDir(), "attention-dismiss-body.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	attention := service.NewAttentionService(db, nil)
	srv := New(nil, nil, nil, "")
	srv.SetAttentionService(attention)
	item, err := attention.Upsert(context.Background(), service.AttentionInput{
		Producer: "workflow_triggers", SignalKind: service.AttentionSignalWorkflowTriggerFailed, SourceKey: "wr-1:ready", SourceRevision: "paused:ready:1",
		Title: "Review loop", Reason: "Step failed", Category: "workflow", Urgency: "high", Navigation: service.AttentionNavigation{Kind: "workflow_run", Target: "wr-1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	dismiss := func(body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/attention/"+item.ID+"/dismiss", strings.NewReader(body)))
		return w
	}
	for _, body := range []string{"", "{}", `{"revision":"paused:ready:1"}`} {
		if w := dismiss(body); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "expected_revision") || !strings.Contains(w.Body.String(), "source_revision") {
			t.Fatalf("body %q: %d %s, want 400 naming the field", body, w.Code, w.Body.String())
		}
	}
	if w := dismiss(`{"source_revision":"paused:ready:0"}`); w.Code != http.StatusConflict {
		t.Fatalf("an old revision: %d %s", w.Code, w.Body.String())
	}
	listed := listAttention(t, srv, "")
	if len(listed) != 1 {
		t.Fatalf("a refused dismiss changed the list: %+v", listed)
	}
	if w := dismiss(fmt.Sprintf(`{"source_revision":%q}`, listed[0].SourceRevision)); w.Code != http.StatusNoContent {
		t.Fatalf("the listed revision: %d %s", w.Code, w.Body.String())
	}
	if listed := listAttention(t, srv, ""); len(listed) != 0 {
		t.Fatalf("still listed: %+v", listed)
	}
}
