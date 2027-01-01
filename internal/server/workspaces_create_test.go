package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/service"
)

func TestCreateWorkspaceHandlerCreatesAndReturns201(t *testing.T) {
	t.Parallel()
	mock := &mockBoardService{workspaceResult: service.Workspace{ID: 7, Name: "Harbour", Color: "#6366f1"}}
	srv := New(mock, nil, nil, ":0")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/workspaces", strings.NewReader(`{"name":"  Harbour  "}`)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	var got WorkspaceResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.ID != 7 || got.Name != "Harbour" {
		t.Fatalf("response = %+v err %v", got, err)
	}
	if mock.createdWorkspaceInput.Name != "  Harbour  " {
		t.Fatalf("handler should pass the name through for the service to trim, got %+v", mock.createdWorkspaceInput)
	}
}

func TestCreateWorkspaceHandlerDuplicateIs409WithExisting(t *testing.T) {
	t.Parallel()
	mock := &mockBoardService{
		createWorkspaceExists: true,
		workspaceResult:       service.Workspace{ID: 3, Name: "Work", Color: "#111111"},
	}
	srv := New(mock, nil, nil, ":0")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/workspaces", strings.NewReader(`{"name":"work","color":"#222222"}`)))
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
	}
	var got struct {
		Error    string            `json:"error"`
		Existing WorkspaceResponse `json:"existing"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Existing.ID != 3 || got.Existing.Name != "Work" || got.Existing.Color != "#111111" || !strings.Contains(got.Error, "already exists") {
		t.Fatalf("duplicate response = %+v", got)
	}
}

func TestCreateWorkspaceHandlerValidationIs400(t *testing.T) {
	t.Parallel()
	mock := &mockBoardService{createWorkspaceErr: service.ErrInvalidWorkspace}
	srv := New(mock, nil, nil, ":0")
	for _, body := range []string{`{"name":"   "}`, `{"name":"Harbour","color":"red"}`} {
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/workspaces", strings.NewReader(body)))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: status = %d, body %s", body, rec.Code, rec.Body.String())
		}
	}
}

func TestWorkspacesHandlerRejectsOtherMethods(t *testing.T) {
	t.Parallel()
	srv := New(&mockBoardService{}, nil, nil, ":0")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/api/workspaces", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d", rec.Code)
	}
}

func TestCreateWorkspaceHandlerRejectsTrailingJSONBeforeCreating(t *testing.T) {
	t.Parallel()
	for _, body := range []string{
		`{"name":"Harbour"} {"name":"Other"}`,
		`{"name":"Harbour"} garbage`,
		`{"name":"Harbour"} ` + "\n" + `{"name":"Other"}`,
	} {
		mock := &mockBoardService{workspaceResult: service.Workspace{ID: 7, Name: "Harbour"}}
		srv := New(mock, nil, nil, ":0")
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/workspaces", strings.NewReader(body)))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%q: status = %d, body %s", body, rec.Code, rec.Body.String())
		}
		if mock.createdWorkspaceInput.Name != "" {
			t.Fatalf("%q: service was called despite trailing data: %+v", body, mock.createdWorkspaceInput)
		}
	}
}
