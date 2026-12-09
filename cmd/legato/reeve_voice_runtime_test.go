package main

import (
	"bufio"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/server"
	"github.com/cpave3/legato/internal/service"
	"github.com/cpave3/legato/internal/storetest"
)

// fakeWhisper answers Wyoming describe and transcribe with fixed text.
func fakeWhisper(t *testing.T, text string) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				r := bufio.NewReader(conn)
				for {
					line, err := r.ReadBytes('\n')
					if err != nil {
						return
					}
					var ev struct {
						Type          string `json:"type"`
						PayloadLength int    `json:"payload_length"`
					}
					_ = json.Unmarshal(line, &ev)
					if _, err := io.CopyN(io.Discard, r, int64(ev.PayloadLength)); err != nil {
						return
					}
					switch ev.Type {
					case "describe":
						conn.Write([]byte(`{"type":"info","data":{"asr":[]}}` + "\n"))
					case "audio-stop":
						conn.Write([]byte(`{"type":"transcript","data":{"text":"` + text + `"}}` + "\n"))
						return
					}
				}
			}()
		}
	}()
	return "tcp://" + ln.Addr().String()
}

func TestServeTranscribesAndReportsVoiceWhenVoiceIsOn(t *testing.T) {
	t.Parallel()
	db, err := storetest.Open(t, filepath.Join(t.TempDir(), "legato.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	cfg := &config.Config{}
	cfg.Voice.Enabled = true
	cfg.Voice.WhisperURL = fakeWhisper(t, "hello reeve")

	srv := server.New(nil, nil, nil, ":0")
	srv.SetAuthToken("secret")
	voice, stop := newVoiceService(cfg, db, nil, nil)
	t.Cleanup(stop)
	wireReeveVoice(srv, cfg, db, nil, nil, voice)

	call := func(method, path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer secret")
		srv.Handler().ServeHTTP(rec, req)
		return rec
	}
	rec := call(http.MethodPost, "/api/voice/transcribe", `{"transcription_only": true, "pcm": "AAAAAAAAAAA="}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"text":"hello reeve"`) {
		t.Fatalf("transcribe: %d %s", rec.Code, rec.Body)
	}
	rec = call(http.MethodGet, "/api/reeve/voice", "")
	var status service.VoiceReadiness
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &status) != nil {
		t.Fatalf("status: %d %s", rec.Code, rec.Body)
	}
	if !status.Transcription.Enabled || status.Transcription.Backend != "wyoming" {
		t.Fatalf("status: %+v", status)
	}
	if rec := call(http.MethodGet, "/api/voice/local", ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"active":false`) {
		t.Fatalf("local transcription is offered for setup even under Wyoming: %d %s", rec.Code, rec.Body)
	}
}

func TestTranscriptionBackendFollowsVoiceBackend(t *testing.T) {
	t.Parallel()
	cfg := &config.Config{}
	cfg.Voice.Enabled = true
	cfg.Voice.WhisperURL = "tcp://127.0.0.1:1"
	backend, stop := transcriptionBackend(cfg, nil)
	stop()
	if _, ok := backend.(*service.WyomingBackend); !ok {
		t.Fatalf("with a Whisper address and no backend named: %T", backend)
	}
	cfg.Voice.Backend = "local"
	backend, stop = transcriptionBackend(cfg, nil)
	if _, ok := backend.(*service.LocalVoice); !ok {
		t.Fatalf("voice.backend local: %T", backend)
	}
	done := make(chan struct{})
	go func() { stop(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the local runtime's stop must return")
	}
	cfg.Voice.WhisperURL = ""
	if voice, stop := newVoiceService(cfg, nil, nil, nil); voice == nil {
		t.Fatal("the local backend needs no Whisper address")
	} else {
		stop()
	}
}

func TestServeHasNoTranscriptionWhenVoiceIsOff(t *testing.T) {
	t.Parallel()
	cfg := &config.Config{}
	cfg.Voice.WhisperURL = "tcp://127.0.0.1:1"
	if voice, _ := newVoiceService(cfg, nil, nil, nil); voice != nil {
		t.Fatal("a voice service with voice.enabled off")
	}
}

// The desktop widget pairs a line's playing with its end by the line's
// number, so the number must reach the bus.
func TestALinesFateReachesTheBusWithItsNumber(t *testing.T) {
	t.Parallel()
	got := spokePayload(service.SpokeEvent{TaskID: "reeve-1", Text: "Done.", State: service.SpokePlaying, Line: 7})
	want := events.ReeveSpokePayload{TaskID: "reeve-1", Text: "Done.", State: "playing", Line: 7}
	if got != want {
		t.Fatalf("payload %+v, want %+v", got, want)
	}
}
