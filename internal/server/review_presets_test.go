package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/service"
	"github.com/cpave3/legato/internal/storetest"
)

func reviewPresetsServer(t *testing.T) *Server {
	t.Helper()
	const file = "review_passes:\n  presets: [{name: strict, extends: legato-v1, stages: {rules: [shape]}}]\n"
	settings := service.NewSettingsService(storetest.New(t), func() (*config.Config, error) { return config.LoadBytes([]byte(file)) })
	srv := New(nil, nil, nil, ":0")
	srv.SetReviewPresets(service.NewReviewPresetCatalog(settings))
	return srv
}

func TestReviewPresetsAreListedSavedAsYAMLAndDeleted(t *testing.T) {
	t.Parallel()
	srv := reviewPresetsServer(t)
	const path = "/api/settings/review-presets"

	var listed service.ReviewPresetListing
	if status := serveJSON(t, srv, http.MethodGet, path, "", &listed); status != http.StatusOK || listed.Default != "legato-v1" || len(listed.Presets) != 2 {
		t.Fatalf("list: %d %+v", status, listed)
	}
	if p := listed.Presets[1]; p.Name != "strict" || p.Source != service.ReviewPresetFromConfig || !p.Valid || p.Digest == "" || !strings.Contains(p.YAML, "rules: shape") {
		t.Fatalf("strict = %+v", p)
	}

	var refused struct {
		Error string `json:"error"`
	}
	if status := serveJSON(t, srv, http.MethodPut, path+"/mine", `{"yaml":"extends: legato-v1\nstages:\n  publisher: []\n"}`, &refused); status != http.StatusBadRequest || !strings.Contains(refused.Error, "takes exactly one module") {
		t.Fatalf("an invalid preset: %d %+v", status, refused)
	}
	if status := serveJSON(t, srv, http.MethodPut, path+"/strict", `{"yaml":"extends: legato-v1\n"}`, &refused); status != http.StatusConflict {
		t.Fatalf("config.yaml's preset saved over: %d %+v", status, refused)
	}
	if status := serveJSON(t, srv, http.MethodPut, path+"/mine", `{"yaml":"stages: ["}`, &refused); status != http.StatusBadRequest || !strings.Contains(refused.Error, "YAML") {
		t.Fatalf("not YAML: %d %+v", status, refused)
	}
	if status := serveJSON(t, srv, http.MethodPut, path+"/legato-v1", `{"yaml":"extends: strict\n"}`, &refused); status != http.StatusBadRequest {
		t.Fatalf("a built-in's name: %d %+v", status, refused)
	}
	if status := serveJSON(t, srv, http.MethodPut, path+"/mine", `{}`, &refused); status != http.StatusBadRequest {
		t.Fatalf("no yaml: %d %+v", status, refused)
	}

	var saved service.ReviewPresetListed
	if status := serveJSON(t, srv, http.MethodPut, path+"/mine", `{"yaml":"description: Mine\nextends: strict\n"}`, &saved); status != http.StatusOK || saved.Name != "mine" || saved.Source != service.ReviewPresetSaved || !saved.Valid {
		t.Fatalf("saving mine: %d %+v", status, saved)
	}
	serveJSON(t, srv, http.MethodGet, path, "", &listed)
	if len(listed.Presets) != 3 || listed.Presets[2].YAML != "description: Mine\nextends: strict\n" {
		t.Fatalf("after saving: %+v", listed.Presets)
	}

	if status := serveJSON(t, srv, http.MethodDelete, path+"/strict", "", &refused); status != http.StatusConflict {
		t.Fatalf("config.yaml's preset deleted: %d", status)
	}
	if status := serveJSON(t, srv, http.MethodDelete, path+"/mine", "", nil); status != http.StatusOK {
		t.Fatalf("deleting mine: %d", status)
	}
	if status := serveJSON(t, srv, http.MethodDelete, path+"/mine", "", nil); status != http.StatusNotFound {
		t.Fatalf("deleting mine again: %d", status)
	}
	serveJSON(t, srv, http.MethodGet, path, "", &listed)
	if len(listed.Presets) != 2 {
		t.Fatalf("after deleting: %+v", listed.Presets)
	}
}

// createPreset is PUT …/{name} with If-None-Match: *, which only creates.
func createPreset(t *testing.T, srv *Server, name, body string, into any) int {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/settings/review-presets/"+name, strings.NewReader(body))
	req.Header.Set("If-None-Match", "*")
	srv.Handler().ServeHTTP(rec, req)
	if into != nil {
		if err := json.Unmarshal(rec.Body.Bytes(), into); err != nil {
			t.Fatalf("PUT %s: %v in %q", name, err, rec.Body.String())
		}
	}
	return rec.Code
}

func TestAddingAReviewPresetNeverReplacesASavedOne(t *testing.T) {
	t.Parallel()
	srv := reviewPresetsServer(t)
	const path = "/api/settings/review-presets"

	var saved service.ReviewPresetListed
	if status := createPreset(t, srv, "mine", `{"yaml":"description: First\nextends: legato-v1\n"}`, &saved); status != http.StatusOK || saved.Name != "mine" {
		t.Fatalf("creating mine: %d %+v", status, saved)
	}
	var refused struct {
		Error string `json:"error"`
	}
	for _, name := range []string{"mine", "MINE"} {
		if status := createPreset(t, srv, name, `{"yaml":"description: Second\nextends: legato-v1\n"}`, &refused); status != http.StatusConflict || !strings.Contains(refused.Error, "already") {
			t.Fatalf("creating %s again: %d %+v", name, status, refused)
		}
	}
	var listed service.ReviewPresetListing
	serveJSON(t, srv, http.MethodGet, path, "", &listed)
	if p := listed.Presets[len(listed.Presets)-1]; p.Name != "mine" || p.Description != "First" {
		t.Fatalf("mine was replaced: %+v", p)
	}
	// config.yaml's is refused as before.
	if status := createPreset(t, srv, "strict", `{"yaml":"extends: legato-v1\n"}`, &refused); status != http.StatusConflict {
		t.Fatalf("creating config.yaml's strict: %d %+v", status, refused)
	}
	// Saving without the header edits it.
	if status := serveJSON(t, srv, http.MethodPut, path+"/mine", `{"yaml":"description: Edited\nextends: legato-v1\n"}`, &saved); status != http.StatusOK || saved.Description != "Edited" {
		t.Fatalf("editing mine: %d %+v", status, saved)
	}
}

// failingPresets fails as a store would.
type failingPresets struct{ ReviewPresets }

func (failingPresets) SaveYAML(context.Context, string, string, string) error {
	return errors.New("database is locked")
}
func (failingPresets) CreateYAML(context.Context, string, string, string) error {
	return errors.New("database is locked")
}
func (failingPresets) Delete(context.Context, string) error { return errors.New("database is locked") }

func TestAReviewPresetThatCannotBeSavedForAnotherReasonIsAServerError(t *testing.T) {
	t.Parallel()
	srv := New(nil, nil, nil, ":0")
	srv.SetReviewPresets(failingPresets{})
	if status := serveJSON(t, srv, http.MethodPut, "/api/settings/review-presets/mine", `{"yaml":"extends: legato-v1\n"}`, nil); status != http.StatusInternalServerError {
		t.Fatalf("save: %d", status)
	}
	if status := serveJSON(t, srv, http.MethodDelete, "/api/settings/review-presets/mine", "", nil); status != http.StatusInternalServerError {
		t.Fatalf("delete: %d", status)
	}
}

func TestReviewPresetsWithoutACatalog(t *testing.T) {
	t.Parallel()
	srv := New(nil, nil, nil, ":0")
	if status := serveJSON(t, srv, http.MethodGet, "/api/settings/review-presets", "", nil); status != http.StatusServiceUnavailable {
		t.Fatalf("status = %d", status)
	}
}
