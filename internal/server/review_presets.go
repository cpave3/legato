package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// ReviewPresets is the review preset catalog, for Settings › Review presets
// and the review-loop start's preset picker (service.ReviewPresetCatalog).
type ReviewPresets interface {
	Listing(ctx context.Context) (service.ReviewPresetListing, error)
	SaveYAML(ctx context.Context, name, text, by string) error
	CreateYAML(ctx context.Context, name, text, by string) error
	Delete(ctx context.Context, name string) error
}

// SetReviewPresets serves /api/settings/review-presets.
func (s *Server) SetReviewPresets(presets ReviewPresets) { s.reviewPresets = presets }

const reviewPresetsUnavailable = "review presets are not available here"

// reviewPresetsHandler serves GET /api/settings/review-presets: the default
// review preset, and every preset (built in, from config.yaml, saved) with
// its source, digest, whether it can be used and why not, and its YAML.
func (s *Server) reviewPresetsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.reviewPresets == nil {
			s.writeError(w, http.StatusServiceUnavailable, reviewPresetsUnavailable)
			return
		}
		listing, err := s.reviewPresets.Listing(r.Context())
		if err != nil {
			s.writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		s.writeJSON(w, http.StatusOK, listing)
	}
}

// reviewPresetHandler serves PUT /api/settings/review-presets/{name}
// {yaml}, which saves a preset written as YAML and answers it as listed
// (with If-None-Match: *, only a new one: a saved preset of the name is
// 409), and DELETE, which removes a saved one. A refusal says why: 409 for
// a preset config.yaml gives, 400 for one that could not be used; any
// other failure is 500.
func (s *Server) reviewPresetHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.reviewPresets == nil {
			s.writeError(w, http.StatusServiceUnavailable, reviewPresetsUnavailable)
			return
		}
		name := strings.TrimSpace(r.PathValue("name"))
		var err error
		switch r.Method {
		case http.MethodPut:
			var req struct {
				YAML *string `json:"yaml"`
			}
			if json.NewDecoder(r.Body).Decode(&req) != nil || req.YAML == nil {
				s.writeError(w, http.StatusBadRequest, "want {\"yaml\": \"…\"}")
				return
			}
			save := s.reviewPresets.SaveYAML
			if r.Header.Get("If-None-Match") == "*" {
				save = s.reviewPresets.CreateYAML
			}
			err = save(r.Context(), name, *req.YAML, "web")
		case http.MethodDelete:
			err = s.reviewPresets.Delete(r.Context(), name)
		default:
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		switch {
		case errors.Is(err, store.ErrNotFound):
			s.writeError(w, http.StatusNotFound, "no saved review preset named "+name)
			return
		case errors.Is(err, config.ErrEntryPinned), errors.Is(err, service.ErrReviewPresetExists):
			s.writeError(w, http.StatusConflict, err.Error())
			return
		case errors.Is(err, service.ErrReviewPresetInvalid), errors.Is(err, service.ErrReviewPresetNotFound):
			s.writeError(w, http.StatusBadRequest, err.Error())
			return
		case err != nil:
			s.writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		s.broadcastSettingsChanged()
		if r.Method == http.MethodDelete {
			s.writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
			return
		}
		s.writeSavedReviewPreset(w, r, name)
	}
}

// writeSavedReviewPreset answers a saved preset as the listing has it.
func (s *Server) writeSavedReviewPreset(w http.ResponseWriter, r *http.Request, name string) {
	listing, err := s.reviewPresets.Listing(r.Context())
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	for _, p := range listing.Presets {
		if strings.EqualFold(p.Name, name) {
			s.writeJSON(w, http.StatusOK, p)
			return
		}
	}
	s.writeError(w, http.StatusInternalServerError, "the review preset "+name+" was saved but is not listed")
}
