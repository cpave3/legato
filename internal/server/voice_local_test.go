package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/cpave3/legato/internal/service"
)

type fakeLocalVoice struct {
	started  []service.LocalVoiceChoice
	startErr error
	removed  int
	active   bool
}

func (f *fakeLocalVoice) Status(_ context.Context, active bool) service.LocalVoiceStatus {
	f.active = active
	return service.LocalVoiceStatus{Active: active, Disk: 42, Plan: &service.LocalVoicePlan{Model: "transcribe-2-nano", Quant: "q8_0", Accelerator: "cpu"}}
}

func (f *fakeLocalVoice) StartSetup(c service.LocalVoiceChoice) error {
	if f.startErr != nil {
		return f.startErr
	}
	f.started = append(f.started, c)
	return nil
}

func (f *fakeLocalVoice) Remove(context.Context) (int64, error) { f.removed++; return 1234, nil }

func localVoiceServer(f *fakeLocalVoice) *Server {
	srv := New(nil, nil, nil, ":0")
	srv.SetAuthToken("secret")
	if f != nil {
		srv.SetLocalVoice(f, true)
	}
	return srv
}

func TestLocalVoiceStatusSetupAndRemove(t *testing.T) {
	t.Parallel()
	f := &fakeLocalVoice{}
	srv := localVoiceServer(f)

	rec := callAs(srv, "secret", http.MethodGet, "/api/voice/local", "")
	var st service.LocalVoiceStatus
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &st) != nil || !st.Active || st.Plan.Model != "transcribe-2-nano" || st.Disk != 42 {
		t.Fatalf("status %d %s", rec.Code, rec.Body)
	}

	rec = callAs(srv, "secret", http.MethodPost, "/api/voice/local/setup", `{"model":"transcribe-2-nano","accelerator":"cpu"}`)
	if rec.Code != http.StatusAccepted || len(f.started) != 1 || f.started[0].Model != "transcribe-2-nano" || f.started[0].Accelerator != "cpu" {
		t.Fatalf("setup %d %s %+v", rec.Code, rec.Body, f.started)
	}
	rec = callAs(srv, "secret", http.MethodPost, "/api/voice/local/setup", "")
	if rec.Code != http.StatusAccepted || len(f.started) != 2 || f.started[1] != (service.LocalVoiceChoice{}) {
		t.Fatalf("setup without a body %d %s", rec.Code, rec.Body)
	}
	if rec := callAs(srv, "secret", http.MethodPost, "/api/voice/local/setup", `{"url":"https://evil.example/x.tar.gz"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("a URL is never taken: %d %s", rec.Code, rec.Body)
	}

	f.startErr = service.ErrLocalVoiceSettingUp
	if rec := callAs(srv, "secret", http.MethodPost, "/api/voice/local/setup", ""); rec.Code != http.StatusConflict {
		t.Fatalf("a second setup: %d", rec.Code)
	}
	f.startErr = errors.New(`unknown model "x"`)
	if rec := callAs(srv, "secret", http.MethodPost, "/api/voice/local/setup", `{"model":"x"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("an unknown model: %d", rec.Code)
	}

	rec = callAs(srv, "secret", http.MethodDelete, "/api/voice/local", "")
	var freed map[string]int64
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &freed) != nil || freed["freed_bytes"] != 1234 || f.removed != 1 {
		t.Fatalf("remove %d %s", rec.Code, rec.Body)
	}
	if rec := callAs(srv, "", http.MethodGet, "/api/voice/local", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("without a token: %d", rec.Code)
	}
}

func TestLocalVoiceWithoutTheService(t *testing.T) {
	t.Parallel()
	srv := localVoiceServer(nil)
	if rec := callAs(srv, "secret", http.MethodGet, "/api/voice/local", ""); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("%d", rec.Code)
	}
}

func TestTheReeveCanNeverSetUpLocalTranscription(t *testing.T) {
	t.Parallel()
	if got := ClassifyRequest(httptest.NewRequest(http.MethodPost, "/api/voice/local/setup", nil)); got.Class != ClassNever {
		t.Fatalf("class = %+v", got)
	}
}
