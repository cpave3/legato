package main

import (
	"context"
	"path/filepath"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/server"
	"github.com/cpave3/legato/internal/service"
)

// processSpeech is the Reeve's voice in this process. Its lines play here,
// on the host, where the Reeve's tools run while this process serves the
// broker: the Reeve's sandbox cannot reach the sound system.
var processSpeech *service.ReeveSpeech

// newReeveVoice makes the Reeve's voice, reading reeve.voice for each line
// and keeping each line's audio under the data folder until it has played.
func newReeveVoice(cfg *config.Config, db *store.Store, credentials *service.CredentialBroker, bus *events.Bus) *service.ReeveSpeech {
	opts := service.ReeveSpeechOptions{
		Settings: func(ctx context.Context) config.ReeveVoiceConfig {
			effective, err := settingsFor(db).Effective(ctx)
			if err != nil || effective == nil {
				return config.ReeveVoiceConfig{}
			}
			return effective.Reeve.Voice
		},
		Dir: filepath.Join(config.ResolveDataDir(cfg), "reeve-voice"),
	}
	if bus != nil {
		opts.Spoke = func(e service.SpokeEvent) {
			bus.Publish(events.Event{Type: events.EventReeveSpoke, Payload: spokePayload(e)})
		}
	}
	if credentials != nil {
		opts.Credentials = credentials
	}
	return service.NewReeveSpeech(opts)
}

// spokePayload is what became of a line, as EventReeveSpoke carries it.
func spokePayload(e service.SpokeEvent) events.ReeveSpokePayload {
	return events.ReeveSpokePayload{TaskID: e.TaskID, Text: e.Text, State: e.State, Line: e.Line}
}

// newVoiceService is transcription, and dictation's delivery to agents,
// when voice.enabled is on at start with voice.whisper_url or the local
// backend; nil otherwise. All three take a restart. The stop it returns
// ends the local runtime when this process runs it.
func newVoiceService(cfg *config.Config, db *store.Store, tmux service.TmuxManager, agents service.AgentService) (*service.VoiceService, func()) {
	if !cfg.Voice.Transcribes() {
		return nil, func() {}
	}
	var deliver service.VoiceAgents
	if agents != nil {
		deliver = agents
	}
	backend, stop := transcriptionBackend(cfg, db)
	return service.NewVoiceService(backend, tmux, deliver, service.VoiceServiceOptions{
		AutoSend:  cfg.Voice.AutoSend,
		MicDevice: cfg.Voice.MicDevice,
	}), stop
}

// wireReeveVoice serves dictation and hands-free voice with the Reeve on
// a web server. voice is nil when this process has no transcription, and
// reeve nil when it has no Reeve: the voice status then says why.
func wireReeveVoice(srv *server.Server, cfg *config.Config, db *store.Store, reeve *service.ReeveService, agents service.AgentService, voice *service.VoiceService) *service.ReeveVoice {
	opts := service.ReeveVoiceOptions{
		Store: db,
		Settings: func(ctx context.Context) *config.Config {
			effective, err := settingsFor(db).Effective(ctx)
			if err != nil {
				return nil
			}
			return effective
		},
	}
	if voice != nil {
		srv.SetVoiceService(voice, cfg.Voice.AutoSend)
		opts.Transcription = voice
	}
	// Set up local transcription, from Settings, whatever the backend.
	srv.SetLocalVoice(localVoiceFor(cfg, db), voice != nil && cfg.Voice.BackendName() == config.VoiceBackendLocal)
	if reeve != nil {
		opts.Reeve = reeve
	}
	// The Reeve runs only in the sandbox, which takes a restart to turn on.
	sandboxOn := cfg.Agents.Sandbox.Enabled
	opts.CanStart = func(context.Context) (string, string) {
		if !sandboxOn {
			return "the sandbox is off", "agents.sandbox.enabled"
		}
		return "", ""
	}
	if processSpeech != nil {
		opts.Speech = processSpeech
	}
	// The Reeve's conversation says what it is doing; its turn can be
	// interrupted.
	if a, ok := agents.(service.ReeveVoiceAgents); ok && agents != nil {
		opts.Agents = a
	}
	rv := service.NewReeveVoice(opts)
	srv.SetReeveVoice(rv)
	srv.StartReeveSpokeEvents()
	// The Reeve's lines go to the device listening, when one is.
	if processSpeech != nil {
		processSpeech.SetOutput(rv)
	}
	return rv
}
