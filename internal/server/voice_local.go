package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/cpave3/legato/internal/service"
)

// LocalVoiceService is local transcription as Settings uses it
// (service.LocalVoice): its status, a setup in the background and removal.
type LocalVoiceService interface {
	Status(ctx context.Context, active bool) service.LocalVoiceStatus
	StartSetup(c service.LocalVoiceChoice) error
	Remove(ctx context.Context) (int64, error)
}

// SetLocalVoice wires local transcription; active says whether this
// process transcribes with it (voice.backend was local at its start).
func (s *Server) SetLocalVoice(svc LocalVoiceService, active bool) {
	s.localVoice = svc
	s.localVoiceActive = active
}

// localVoiceHandler serves /api/voice/local: GET is what the settings now
// would set up, what is installed and how the runtime stands; DELETE
// removes the runtime and the models, answering the bytes freed.
func (s *Server) localVoiceHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.localVoice == nil {
			s.writeError(w, http.StatusServiceUnavailable, "this server has no local transcription")
			return
		}
		switch r.Method {
		case http.MethodGet:
			s.writeJSON(w, http.StatusOK, s.localVoice.Status(r.Context(), s.localVoiceActive))
		case http.MethodDelete:
			freed, err := s.localVoice.Remove(r.Context())
			if err != nil {
				s.writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
			s.writeJSON(w, http.StatusOK, map[string]int64{"freed_bytes": freed})
		default:
			w.Header().Set("Allow", "GET, DELETE")
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		}
	}
}

// localVoiceSetupHandler serves POST /api/voice/local/setup (Set up local
// transcription): it starts downloading the pinned runtime and model in
// the background, answering 202; GET /api/voice/local follows it. Its body
// may name a model, quant and accelerator; empty fields take the settings.
// 409 while a setup runs, 400 for a choice with no pinned build. Class
// never: the Reeve cannot have Legato download and run a program.
func (s *Server) localVoiceSetupHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.localVoice == nil {
			s.writeError(w, http.StatusServiceUnavailable, "this server has no local transcription")
			return
		}
		var choice service.LocalVoiceChoice
		if r.ContentLength != 0 {
			dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&choice); err != nil {
				s.writeError(w, http.StatusBadRequest, "invalid body: "+err.Error())
				return
			}
		}
		if err := s.localVoice.StartSetup(choice); err != nil {
			if errors.Is(err, service.ErrLocalVoiceSettingUp) {
				s.writeError(w, http.StatusConflict, err.Error())
				return
			}
			s.writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.writeJSON(w, http.StatusAccepted, s.localVoice.Status(r.Context(), s.localVoiceActive))
	}
}
