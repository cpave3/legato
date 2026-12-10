package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"

	"github.com/cpave3/legato/internal/engine/codeevalrelease"
	"github.com/cpave3/legato/internal/service"
)

// CodeEvalService keeps CodeEval, its managed hook, plugin and skill
// (service.CodeEvalService).
type CodeEvalService interface {
	Status(ctx context.Context) service.CodeEvalStatus
	Check(ctx context.Context) (service.CodeEvalStatus, error)
	Install(ctx context.Context, version string) error
	Manage(ctx context.Context) error
	Rollback(ctx context.Context) error
	Unpin(ctx context.Context) error
}

// SetCodeEvalService serves CodeEval's install and updates.
func (s *Server) SetCodeEvalService(codeeval CodeEvalService) { s.codeeval = codeeval }

func (s *Server) haveCodeEval(w http.ResponseWriter) bool {
	if s.codeeval == nil {
		s.writeError(w, http.StatusServiceUnavailable, "CodeEval is not looked after by this Legato")
		return false
	}
	return true
}

// codeEvalHandler serves GET /api/codeeval: where CodeEval stands.
func (s *Server) codeEvalHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if !s.haveCodeEval(w) {
			return
		}
		s.writeJSON(w, http.StatusOK, s.codeeval.Status(r.Context()))
	}
}

// codeEvalCheckHandler serves POST /api/codeeval/check: asks GitHub now.
func (s *Server) codeEvalCheckHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if !s.haveCodeEval(w) {
			return
		}
		status, err := s.codeeval.Check(r.Context())
		if err != nil {
			s.writeError(w, http.StatusBadGateway, err.Error())
			return
		}
		s.writeJSON(w, http.StatusOK, status)
	}
}

// codeEvalInstallHandler serves POST /api/codeeval/install {version?}:
// installs a release (the latest without a version) and switches to it.
// POST /api/codeeval/manage does the same over a CodeEval installed by hand.
// Both answer 202 at once; update_changed tells how it goes, and a failure
// is the status's error. 409 for a hand install (install only), a pin or a
// platform with no build.
func (s *Server) codeEvalInstallHandler(takeOver bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if !s.haveCodeEval(w) {
			return
		}
		version, err := installVersion(r)
		if err != nil {
			s.writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		status := s.codeeval.Status(r.Context())
		if refusal := installRefusal(status.State, takeOver); refusal != nil {
			s.writeError(w, http.StatusConflict, refusal.Error())
			return
		}
		go func() {
			var err error
			if takeOver {
				err = s.codeeval.Manage(context.Background())
			} else {
				err = s.codeeval.Install(context.Background(), version)
			}
			if err != nil {
				log.Printf("codeeval: %v", err)
			}
		}()
		s.writeJSON(w, http.StatusAccepted, status)
	}
}

// installVersion is the version an install body asks for, "" for the
// latest; an empty body asks for the latest.
func installVersion(r *http.Request) (string, error) {
	var req struct {
		Version string `json:"version"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		return "", errors.New("invalid JSON")
	}
	if req.Version == "" {
		return "", nil
	}
	_, err := codeevalrelease.VersionOf(req.Version)
	return req.Version, err
}

// installRefusal is why an install cannot start in a state: no build, a
// pin, or a hand install (unless taking it over).
func installRefusal(state string, takeOver bool) error {
	switch {
	case state == service.CodeEvalUnsupported:
		return codeevalrelease.ErrUnsupportedPlatform
	case state == service.CodeEvalPinned:
		return service.ErrCodeEvalPinned
	case state == service.CodeEvalManual && !takeOver:
		return service.ErrCodeEvalManual
	}
	return nil
}

// codeEvalAction serves POST /api/codeeval/rollback (back to the previous
// version; 409 when there is none, or Legato does not manage CodeEval) and
// /unpin (current back to where it led before the pin; 409 when nothing is
// pinned): act, then the status.
func (s *Server) codeEvalAction(act func(ctx context.Context) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if !s.haveCodeEval(w) {
			return
		}
		if err := act(r.Context()); err != nil {
			switch {
			case errors.Is(err, service.ErrNoLastGood), errors.Is(err, service.ErrCodeEvalNotManaged), errors.Is(err, service.ErrCodeEvalNotPinned):
				s.writeError(w, http.StatusConflict, err.Error())
			default:
				s.writeError(w, http.StatusInternalServerError, err.Error())
			}
			return
		}
		s.writeJSON(w, http.StatusOK, s.codeeval.Status(r.Context()))
	}
}
