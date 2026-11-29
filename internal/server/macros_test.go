package server

import (
	"context"
	"encoding/json"
	"github.com/cpave3/legato/config"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/cpave3/legato/internal/service"
)

func TestMacrosHandlerEmpty(t *testing.T) {
	t.Parallel()
	s := &Server{macros: nil}
	h := s.macrosHandler()

	req := httptest.NewRequest(http.MethodGet, "/api/macros", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	var body macroListResult
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Macros) != 0 {
		t.Errorf("len(macros) = %d, want 0", len(body.Macros))
	}
}

func TestMacrosHandlerUsesLowercaseJSONFields(t *testing.T) {
	t.Parallel()
	s := New(nil, nil, nil, ":0")
	s.SetMacros([]config.Macro{{Name: "run tests", Keys: "task test"}})
	rec := httptest.NewRecorder()
	s.macrosHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/macros", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	var body map[string][]map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	item := body["macros"][0]
	if item["name"] != "run tests" || item["keys"] != "task test" {
		t.Fatalf("macro JSON = %s", rec.Body.String())
	}
	if _, exists := item["Name"]; exists {
		t.Fatalf("Go-style field leaked: %s", rec.Body.String())
	}
}

func TestMacrosHandlerPopulated(t *testing.T) {
	t.Parallel()
	s := &Server{macros: []config.Macro{
		{Name: "run tests", Keys: "task test\n"},
		{Name: "git diff", Keys: "! git diff\n"},
	}}
	h := s.macrosHandler()

	req := httptest.NewRequest(http.MethodGet, "/api/macros", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	var body macroListResult
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Macros) != 2 {
		t.Fatalf("len(macros) = %d, want 2", len(body.Macros))
	}
	if body.Macros[0].Name != "run tests" {
		t.Errorf("macros[0].Name = %q, want %q", body.Macros[0].Name, "run tests")
	}
	if body.Macros[1].Keys != "! git diff\n" {
		t.Errorf("macros[1].Keys = %q, want %q", body.Macros[1].Keys, "! git diff\n")
	}
}

func TestMacrosHandlerAuthProtected(t *testing.T) {
	t.Parallel()
	s := New(nil, nil, nil, "")
	s.SetAuthToken("secret123")
	h := s.Handler()

	// No auth header
	req := httptest.NewRequest(http.MethodGet, "/api/macros", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without auth, got %d", rec.Code)
	}

	// With valid token
	req2 := httptest.NewRequest(http.MethodGet, "/api/macros", nil)
	req2.Header.Set("Authorization", "Bearer secret123")
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("expected 200 with auth, got %d", rec2.Code)
	}
}

func TestMacrosHandlerMethodNotAllowed(t *testing.T) {
	t.Parallel()
	s := &Server{macros: nil}
	h := s.macrosHandler()

	req := httptest.NewRequest(http.MethodPost, "/api/macros", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusMethodNotAllowed)
	}
}

type fakeMacroSource struct{ list []service.MacroEntry }

func (f *fakeMacroSource) List(context.Context) ([]service.MacroEntry, error) { return f.list, nil }

func TestMacrosHandlerReadsTheMacroServiceAtEachRequest(t *testing.T) {
	t.Parallel()
	s := New(nil, nil, nil, ":0")
	s.SetMacros([]config.Macro{{Name: "stale", Keys: "x"}})
	src := &fakeMacroSource{list: []service.MacroEntry{{Macro: config.Macro{Name: "Plan", Keys: "plan it", AppliesTo: "task"}, Source: service.MacroBuiltin, Builtin: true}}}
	s.SetMacroService(src)
	get := func() map[string][]map[string]any {
		rec := httptest.NewRecorder()
		s.macrosHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/macros", nil))
		var body map[string][]map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		return body
	}
	first := get()["macros"]
	if len(first) != 1 || first[0]["name"] != "Plan" || first[0]["applies_to"] != "task" || first[0]["builtin"] != true {
		t.Fatalf("macros = %v", first)
	}
	rec := httptest.NewRecorder()
	s.macrosHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/macros", nil))
	var full struct {
		Suggested map[string]string `json:"suggested"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &full)
	if full.Suggested["task"] != "Plan" || full.Suggested["my_pr"] != "Address feedback" || full.Suggested["others_pr"] != "Review" {
		t.Fatalf("suggested = %v", full.Suggested)
	}
	src.list = append(src.list, service.MacroEntry{Macro: config.Macro{Name: "new", Keys: "y"}, Source: service.MacroFromDatabase})
	if got := get()["macros"]; len(got) != 2 {
		t.Fatalf("an edit was not seen at the next request: %v", got)
	}
}

// The shape of GET /api/macros.
func TestMacroListResultJSON(t *testing.T) {
	t.Parallel()
	lr := macroListResult{
		Macros: []config.Macro{
			{Name: "run tests", Keys: "task test\n"},
			{Name: "git diff", Keys: "! git diff\n"},
		},
	}
	data, err := json.Marshal(lr)
	if err != nil {
		t.Fatal(err)
	}
	var got macroListResult
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Macros) != 2 {
		t.Fatalf("expected 2 macros, got %d", len(got.Macros))
	}
	if got.Macros[0].Name != "run tests" {
		t.Errorf("macro[0].Name = %q, want %q", got.Macros[0].Name, "run tests")
	}
	if got.Macros[1].Keys != "! git diff\n" {
		t.Errorf("macro[1].Keys = %q, want %q", got.Macros[1].Keys, "! git diff\n")
	}
}
