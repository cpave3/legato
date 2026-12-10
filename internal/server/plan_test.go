package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
	"github.com/cpave3/legato/internal/storetest"
)

func TestPlanHTTPFlowAnswersRequiredQuestionAndApproves(t *testing.T) {
	t.Parallel()
	s, err := storetest.Open(t, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	if err := s.CreateTask(ctx, store.Task{ID: "task-1", Title: "Plan API", Status: "Doing"}); err != nil {
		t.Fatal(err)
	}
	bundle := t.TempDir()
	if err := os.WriteFile(filepath.Join(bundle, "plan.md"), []byte("# Plan\n\nUse SQLite.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundle, "plan.json"), []byte(`{"schema_version":1,"title":"Plan API","questions":[{"id":"db","kind":"single_choice","prompt":"Database?","required":true,"options":[{"id":"sqlite","label":"SQLite"}]}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	svc := service.NewPlanService(s, nil, nil)
	view, err := svc.Submit(ctx, "task-1", "", bundle)
	if err != nil {
		t.Fatal(err)
	}
	server := New(nil, nil, nil, "")
	server.SetPlanService(svc)

	request := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		recorder := httptest.NewRecorder()
		server.Handler().ServeHTTP(recorder, req)
		return recorder
	}
	if got := request(http.MethodPost, "/api/plans/"+view.Plan.ID+"/approve", `{"cleanup_after_implementation":true}`); got.Code != http.StatusConflict {
		t.Fatalf("approve before response = %d: %s", got.Code, got.Body.String())
	}
	if got := request(http.MethodPut, "/api/plans/"+view.Plan.ID+"/responses/db", `{"values":["sqlite"]}`); got.Code != http.StatusOK {
		t.Fatalf("response = %d: %s", got.Code, got.Body.String())
	}
	created := request(http.MethodPost, "/api/plans/"+view.Plan.ID+"/comments", `{"body":"Clarify migration","selection_start":8,"selection_end":18,"selected_text":"Use SQLite"}`)
	if created.Code != http.StatusCreated {
		t.Fatalf("comment = %d: %s", created.Code, created.Body.String())
	}
	var comment store.PlanComment
	if err := json.Unmarshal(created.Body.Bytes(), &comment); err != nil {
		t.Fatal(err)
	}
	updated := request(http.MethodPatch, "/api/plans/"+view.Plan.ID+"/comments/"+comment.ID, `{"body":"Clarify the migration path"}`)
	if updated.Code != http.StatusOK {
		t.Fatalf("update comment = %d: %s", updated.Code, updated.Body.String())
	}
	if err := json.Unmarshal(updated.Body.Bytes(), &comment); err != nil {
		t.Fatal(err)
	}
	if comment.Body != "Clarify the migration path" || comment.SelectionStart == nil || *comment.SelectionStart != 8 {
		t.Fatalf("updated comment = %+v", comment)
	}
	if got := request(http.MethodPost, "/api/plans/"+view.Plan.ID+"/approve", `{"cleanup_after_implementation":true}`); got.Code != http.StatusOK {
		t.Fatalf("approve = %d: %s", got.Code, got.Body.String())
	}
	got := request(http.MethodGet, "/api/plans/"+view.Plan.ID, "")
	if got.Code != http.StatusOK {
		t.Fatalf("get = %d: %s", got.Code, got.Body.String())
	}
	var result service.PlanView
	if err := json.Unmarshal(got.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Plan.Status != "approved" || !result.Plan.CleanupAfterImplementation || len(result.Responses) != 1 || len(result.Comments) != 1 {
		t.Fatalf("result = %+v", result)
	}
}

func TestPlanHTTPReadsARevisionAndRefusesEditingAFinding(t *testing.T) {
	t.Parallel()
	s, err := storetest.Open(t, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	if err := s.CreateTask(ctx, store.Task{ID: "task-1", Title: "Spec", Status: "Doing"}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "spec.md")
	svc := service.NewPlanService(s, nil, nil)
	for _, text := range []string{"# Spec\n\nFirst.\n", "# Spec\n\nSecond.\n"} {
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.Publish(ctx, service.PlanPublishInput{TaskID: "task-1", Name: "spec", Kind: store.PlanKindSpec, Approval: store.PlanApprovalNone, Path: path}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := svc.AddCriticFindings(ctx, "pl-task-1-spec", 1, "rf-1", 1, []service.PlanCriticFinding{{ID: "f1", Severity: "blocking", Title: "First what?", Quote: "First."}}); err != nil {
		t.Fatal(err)
	}
	server := New(nil, nil, nil, "")
	server.SetPlanService(svc)
	request := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		recorder := httptest.NewRecorder()
		server.Handler().ServeHTTP(recorder, req)
		return recorder
	}
	got := request(http.MethodGet, "/api/plans/pl-task-1-spec?revision=1", "")
	if got.Code != http.StatusOK {
		t.Fatalf("revision 1 = %d: %s", got.Code, got.Body.String())
	}
	var view service.PlanView
	if err := json.Unmarshal(got.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if view.Revision.Revision != 1 || view.Revision.Markdown != "# Spec\n\nFirst.\n" || view.Plan.LatestRevision != 2 || view.Plan.Status != store.PlanStatusPublished {
		t.Fatalf("view = %+v", view)
	}
	if len(view.Comments) != 1 || view.Comments[0].AuthorKind != store.PlanCommentCritic || view.Comments[0].Severity != "blocking" {
		t.Fatalf("comments = %+v", view.Comments)
	}
	if got := request(http.MethodGet, "/api/plans/pl-task-1-spec?revision=0", ""); got.Code != http.StatusBadRequest {
		t.Fatalf("revision 0 = %d", got.Code)
	}
	if got := request(http.MethodGet, "/api/plans/pl-task-1-spec?revision=9", ""); got.Code != http.StatusNotFound {
		t.Fatalf("revision 9 = %d", got.Code)
	}
	if got := request(http.MethodPatch, "/api/plans/pl-task-1-spec/comments/"+view.Comments[0].ID, `{"body":"mine now"}`); got.Code != http.StatusConflict {
		t.Fatalf("editing a finding = %d: %s", got.Code, got.Body.String())
	}
}

// GET /api/plans lists every plan with its group, published ones included,
// which the queue leaves out.
func TestPlansListsPublishedPlansWithTheirGroup(t *testing.T) {
	t.Parallel()
	s, err := storetest.Open(t, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	if err := s.CreateTask(ctx, store.Task{ID: "task-1", Title: "Plans", Status: "Doing"}); err != nil {
		t.Fatal(err)
	}
	spec := filepath.Join(t.TempDir(), "spec.md")
	if err := os.WriteFile(spec, []byte("# The spec\n\nText.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	svc := service.NewPlanService(s, nil, nil)
	if _, err := svc.Publish(ctx, service.PlanPublishInput{TaskID: "task-1", Name: "spec", Kind: store.PlanKindSpec, Approval: store.PlanApprovalNone, Path: spec}); err != nil {
		t.Fatal(err)
	}
	server := New(nil, nil, nil, "")
	server.SetPlanService(svc)
	recorder := httptest.NewRecorder()
	server.Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/plans", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("plans = %d: %s", recorder.Code, recorder.Body.String())
	}
	var items []service.PlanListItem
	if err := json.Unmarshal(recorder.Body.Bytes(), &items); err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].Title != "The spec" || items[0].Kind != store.PlanKindSpec || items[0].Group != service.PlanGroupRecent || items[0].Status != store.PlanStatusPublished {
		t.Fatalf("plans = %s", recorder.Body.String())
	}
}

// A plan that embeds a design is read with the content origin its frames
// load from, and the design pinned to the revision it had at submit.
func TestPlanHTTPReadsEmbeddedDesignsWithTheContentOrigin(t *testing.T) {
	t.Parallel()
	s, err := storetest.Open(t, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	if err := s.CreateTask(context.Background(), store.Task{ID: "task-1", Title: "Designs", Status: "Doing"}); err != nil {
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
	designs := service.NewDesignService(s, service.NewDesignFileStore(t.TempDir()), nil)
	design, err := designs.Submit(context.Background(), service.DesignSubmitInput{TaskID: "task-1", BundleDir: bundle})
	if err != nil {
		t.Fatal(err)
	}
	designID := design.Design.ID
	srv := New(nil, nil, nil, "")
	srv.SetDesignService(designs, "3081")
	plans := service.NewPlanService(s, nil, nil)
	srv.SetPlanService(plans)
	path := filepath.Join(t.TempDir(), "plan.md")
	if err := os.WriteFile(path, []byte("# Plan\n\n```design\nname: sidebar\nframes: [phone]\n```\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	view, err := plans.Submit(context.Background(), "task-1", "", path)
	if err != nil {
		t.Fatal(err)
	}
	got := designRequest(srv, http.MethodGet, "/api/plans/"+view.Plan.ID, "")
	if got.Code != http.StatusOK {
		t.Fatalf("read = %d: %s", got.Code, got.Body.String())
	}
	var body struct {
		ContentOrigin string               `json:"content_origin"`
		Designs       []service.PlanDesign `json:"designs"`
		Revision      store.PlanRevision   `json:"revision"`
	}
	if err := json.Unmarshal(got.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.ContentOrigin != "http://legato.local:3081" || body.Revision.Revision != 1 {
		t.Fatalf("body = %+v", body)
	}
	if len(body.Designs) != 1 || body.Designs[0].DesignID != designID || body.Designs[0].Revision != 1 || len(body.Designs[0].Frames) != 1 {
		t.Fatalf("designs = %+v", body.Designs)
	}
}
