package server

import (
	"net/http"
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

func TestReviewPresetsWithoutACatalog(t *testing.T) {
	t.Parallel()
	srv := New(nil, nil, nil, ":0")
	if status := serveJSON(t, srv, http.MethodGet, "/api/settings/review-presets", "", nil); status != http.StatusServiceUnavailable {
		t.Fatalf("status = %d", status)
	}
}
