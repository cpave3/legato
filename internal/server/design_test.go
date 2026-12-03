package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
	"github.com/cpave3/legato/internal/storetest"
)

type recordedDesignMessages struct {
	mu   sync.Mutex
	sent []string
}

func (r *recordedDesignMessages) QueueMessage(_ context.Context, taskID, message string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sent = append(r.sent, taskID+": "+message)
	return nil
}

func newDesignTestServer(t *testing.T) (*Server, *service.DesignService, *recordedDesignMessages, string) {
	t.Helper()
	s, err := storetest.Open(t, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	ctx := context.Background()
	if err := s.CreateTask(ctx, store.Task{ID: "task-1", Title: "Designs", Status: "Doing"}); err != nil {
		t.Fatal(err)
	}
	bundle := filepath.Join(t.TempDir(), "sidebar")
	if err := os.MkdirAll(bundle, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"design.json": `{"schema_version":1,"title":"Sidebar","frames":[{"id":"phone","name":"Phone","entry":"phone.html","width":390,"height":844}]}`,
		"phone.html":  "<h1>Phone</h1>",
	} {
		if err := os.WriteFile(filepath.Join(bundle, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	svc := service.NewDesignService(s, service.NewDesignFileStore(t.TempDir()), nil)
	messages := &recordedDesignMessages{}
	svc.SetMessenger(messages)
	view, err := svc.Submit(ctx, service.DesignSubmitInput{TaskID: "task-1", BundleDir: bundle, AuthorTaskID: "task-1"})
	if err != nil {
		t.Fatal(err)
	}
	srv := New(nil, nil, nil, "")
	srv.SetDesignService(svc, "3081")
	return srv, svc, messages, view.Design.ID
}

func designRequest(srv *Server, method, target, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Host = "legato.local:3080"
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	return rec
}

func TestDesignHTTPFlowPinsAndRequestsChanges(t *testing.T) {
	t.Parallel()
	srv, svc, messages, id := newDesignTestServer(t)

	list := designRequest(srv, http.MethodGet, "/api/tasks/task-1/designs", "")
	var listed struct {
		Designs       []service.DesignListItem `json:"designs"`
		ContentOrigin string                   `json:"content_origin"`
	}
	if err := json.Unmarshal(list.Body.Bytes(), &listed); err != nil || list.Code != http.StatusOK {
		t.Fatalf("list = %d %s", list.Code, list.Body.String())
	}
	if len(listed.Designs) != 1 || listed.Designs[0].Name != "sidebar" || listed.Designs[0].Status != "proposed" || listed.ContentOrigin != "http://legato.local:3081" {
		t.Fatalf("listed = %+v", listed)
	}
	if got := designRequest(srv, http.MethodGet, "/api/tasks/nope/designs", ""); got.Code != http.StatusNotFound {
		t.Fatalf("missing task = %d", got.Code)
	}
	if got := designRequest(srv, http.MethodGet, "/api/designs", ""); got.Code != http.StatusOK || !strings.Contains(got.Body.String(), `"sidebar"`) {
		t.Fatalf("queue = %d %s", got.Code, got.Body.String())
	}

	pin := designRequest(srv, http.MethodPost, "/api/designs/"+id+"/comments", `{"frame_id":"phone","x":0.2,"y":0.3,"viewport_w":390,"viewport_h":844,"hint_text":"Menu","body":"Bigger"}`)
	if pin.Code != http.StatusCreated {
		t.Fatalf("pin = %d %s", pin.Code, pin.Body.String())
	}
	var comment store.DesignComment
	_ = json.Unmarshal(pin.Body.Bytes(), &comment)
	if bad := designRequest(srv, http.MethodPost, "/api/designs/"+id+"/comments", `{"frame_id":"watch","x":0.2,"y":0.3,"body":"x"}`); bad.Code != http.StatusBadRequest {
		t.Fatalf("pin on unknown frame = %d", bad.Code)
	}
	if got := designRequest(srv, http.MethodPatch, "/api/designs/"+id+"/comments/"+comment.ID, `{"body":"Much bigger"}`); got.Code != http.StatusOK || !strings.Contains(got.Body.String(), "Much bigger") {
		t.Fatalf("edit = %d %s", got.Code, got.Body.String())
	}
	if got := designRequest(srv, http.MethodPatch, "/api/designs/"+id+"/comments/"+comment.ID, `{}`); got.Code != http.StatusBadRequest {
		t.Fatalf("empty edit = %d", got.Code)
	}

	if got := designRequest(srv, http.MethodPost, "/api/designs/"+id+"/request-changes", ""); got.Code != http.StatusOK {
		t.Fatalf("request changes = %d %s", got.Code, got.Body.String())
	}
	if len(messages.sent) != 1 || !strings.HasPrefix(messages.sent[0], "task-1: [legato design] Changes requested") {
		t.Fatalf("messages = %q", messages.sent)
	}
	feedback, err := svc.Feedback(context.Background(), id)
	if err != nil || len(feedback.Comments) != 1 || !feedback.Comments[0].Submitted || feedback.Comments[0].Text != "Much bigger" {
		t.Fatalf("feedback = %+v %v", feedback, err)
	}
	if got := designRequest(srv, http.MethodPost, "/api/designs/"+id+"/approve", ""); got.Code != http.StatusBadRequest {
		t.Fatalf("approving with changes requested = %d", got.Code)
	}

	read := designRequest(srv, http.MethodGet, "/api/designs/"+id+"?revision=1", "")
	var view struct {
		Design        store.Design          `json:"design"`
		Frames        []service.DesignFrame `json:"frames"`
		Comments      []store.DesignComment `json:"comments"`
		ContentOrigin string                `json:"content_origin"`
	}
	if err := json.Unmarshal(read.Body.Bytes(), &view); err != nil || read.Code != http.StatusOK {
		t.Fatalf("read = %d %s", read.Code, read.Body.String())
	}
	if view.Design.Status != "changes_requested" || len(view.Frames) != 1 || !strings.HasPrefix(view.Frames[0].URL, "/r/dr-") || len(view.Comments) != 1 || view.ContentOrigin == "" {
		t.Fatalf("view = %+v", view)
	}
	if got := designRequest(srv, http.MethodGet, "/api/designs/"+id+"?revision=9", ""); got.Code != http.StatusNotFound {
		t.Fatalf("missing revision = %d", got.Code)
	}
	if got := designRequest(srv, http.MethodGet, "/api/designs/dz-none", ""); got.Code != http.StatusNotFound {
		t.Fatalf("missing design = %d", got.Code)
	}
	if got := designRequest(srv, http.MethodPost, "/api/designs/"+id+"/reject", ""); got.Code != http.StatusOK {
		t.Fatalf("reject = %d", got.Code)
	}
	if got := designRequest(srv, http.MethodPost, "/api/designs/"+id+"/reopen", ""); got.Code != http.StatusOK {
		t.Fatalf("reopen = %d", got.Code)
	}
	if got := designRequest(srv, http.MethodPost, "/api/designs/"+id+"/approve", ""); got.Code != http.StatusOK {
		t.Fatalf("approve = %d %s", got.Code, got.Body.String())
	}
}

func TestDesignDecisionWarnsWhenTheAgentCannotBeTold(t *testing.T) {
	t.Parallel()
	srv, svc, _, id := newDesignTestServer(t)
	svc.SetMessenger(nil)
	got := designRequest(srv, http.MethodPost, "/api/designs/"+id+"/approve", "")
	if got.Code != http.StatusOK || !strings.Contains(got.Body.String(), "warning") {
		t.Fatalf("approve = %d %s", got.Code, got.Body.String())
	}
}

func TestDesignRoutesWithoutTheService(t *testing.T) {
	t.Parallel()
	srv := New(nil, nil, nil, "")
	if got := designRequest(srv, http.MethodGet, "/api/designs/x", ""); got.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d", got.Code)
	}
}

// The desktop app lets a design's frames load in a server's page from the
// content port /api/meta gives (LEG-773): WebKit asks it of every frame's
// navigation, and without the port it would take the frames for another site.
func TestMetaGivesTheDesignContentPortOnlyWhenFramesShow(t *testing.T) {
	t.Parallel()
	srv, svc, _, _ := newDesignTestServer(t)
	meta := designRequest(srv, http.MethodGet, "/api/meta", "")
	var got map[string]any
	if err := json.Unmarshal(meta.Body.Bytes(), &got); err != nil || meta.Code != http.StatusOK {
		t.Fatalf("meta = %d %s", meta.Code, meta.Body.String())
	}
	if got["design_content_port"] != float64(3081) {
		t.Fatalf("design_content_port = %v in %s", got["design_content_port"], meta.Body.String())
	}

	for name, srv := range map[string]*Server{"no designs": New(nil, nil, nil, ""), "no content origin": withDesigns(svc, "")} {
		meta := designRequest(srv, http.MethodGet, "/api/meta", "")
		if strings.Contains(meta.Body.String(), "design_content_port") {
			t.Fatalf("%s: meta = %s", name, meta.Body.String())
		}
	}
}

func withDesigns(svc *service.DesignService, contentPort string) *Server {
	srv := New(nil, nil, nil, "")
	srv.SetDesignService(svc, contentPort)
	return srv
}

// GET /api/designs?all=true lists every design with its group and task, an
// approved one included, which GET /api/designs leaves out (LEG-792).
func TestDesignsAllListsDecidedDesignsWithTheirGroup(t *testing.T) {
	t.Parallel()
	srv, svc, _, id := newDesignTestServer(t)
	if err := svc.Approve(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	if got := designRequest(srv, http.MethodGet, "/api/designs", ""); got.Code != http.StatusOK || strings.Contains(got.Body.String(), id) {
		t.Fatalf("queue = %d %s", got.Code, got.Body.String())
	}
	got := designRequest(srv, http.MethodGet, "/api/designs?all=true", "")
	var list struct {
		Designs       []service.DesignPageItem `json:"designs"`
		ContentOrigin string                   `json:"content_origin"`
	}
	if err := json.Unmarshal(got.Body.Bytes(), &list); err != nil || got.Code != http.StatusOK {
		t.Fatalf("all = %d %s", got.Code, got.Body.String())
	}
	if len(list.Designs) != 1 || list.Designs[0].DesignID != id || list.Designs[0].Group != service.DesignGroupRecent ||
		list.Designs[0].TaskTitle != "Designs" || list.Designs[0].Status != service.DesignApproved || list.ContentOrigin != "http://legato.local:3081" {
		t.Fatalf("all = %s", got.Body.String())
	}
	if count, err := srv.waitingDesigns(context.Background()); err != nil || count != 0 {
		t.Fatalf("waiting designs = %d %v", count, err)
	}
}
