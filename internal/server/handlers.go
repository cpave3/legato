package server

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/cpave3/legato/internal/engine/version"
	"github.com/cpave3/legato/internal/server/static"
)

func healthHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		resp := HealthResponse{
			Status:  "ok",
			Version: version.String(),
		}

		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(resp); err != nil {
			http.Error(w, "encode error", http.StatusInternalServerError)
		}
	}
}

func frontendMetaHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-cache")
		_ = json.NewEncoder(w).Encode(map[string]string{"build_id": static.BuildID()})
	}
}

func (s *Server) mobileMetaHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		meta := MobileMetaResponse{Version: version.String(), Commit: version.Commit(), MobileShellAPI: 1, AuthBootstrap: "local_storage_v1", Tint: s.tint(r.Context()), SetupIncomplete: s.setupIncomplete()}
		if s.themes != nil {
			preference, err := s.themes.Current(r.Context())
			if err != nil {
				s.writeError(w, http.StatusServiceUnavailable, "could not read server theme")
				return
			}
			meta.ThemePreference = &preference
		}
		if s.pairing != nil {
			meta.PhrasePairing = 1
		}
		if port, err := strconv.Atoi(s.designContentPort); err == nil && s.designs != nil {
			meta.DesignContentPort = port
		}
		s.handoffMeta(&meta)
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(meta)
	}
}
