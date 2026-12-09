package main

import (
	"context"
	"path/filepath"
	"sync"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// processLocalVoice is this process's local transcription: one per
// process, so Settings, the CLI and dictation see the same setup.
var processLocalVoice struct {
	once sync.Once
	lv   *service.LocalVoice
}

// localVoiceFor is local transcription for this process. It runs what
// cfg (the configuration at start) names, and sets up what the settings
// name now.
func localVoiceFor(cfg *config.Config, db *store.Store) *service.LocalVoice {
	processLocalVoice.once.Do(func() {
		// The runtime, models and shared state: <data_dir>/voice.
		opts := service.LocalVoiceOptions{Root: filepath.Join(config.ResolveDataDir(cfg), "voice"), Voice: cfg.Voice}
		if db != nil {
			opts.Settings = func(ctx context.Context) config.VoiceConfig {
				effective, err := settingsFor(db).Effective(ctx)
				if err != nil || effective == nil {
					return cfg.Voice
				}
				return effective.Voice
			}
		}
		processLocalVoice.lv = service.NewLocalVoice(opts)
	})
	return processLocalVoice.lv
}

// transcriptionBackend is what transcribes for cfg's voice block, and the
// stop of anything it started: the local backend's runtime starts now,
// with Legato, so its model is loaded before the first dictation (loading
// the 2B model takes seconds, which every first dictation would wait).
// Only one process per data folder runs it; the others use it.
func transcriptionBackend(cfg *config.Config, db *store.Store) (service.TranscriptionBackend, func()) {
	if cfg.Voice.BackendName() != config.VoiceBackendLocal {
		return service.NewWyomingBackend(cfg.Voice.WhisperURL, cfg.Voice.LanguageCode()), func() {}
	}
	lv := localVoiceFor(cfg, db)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); lv.Run(ctx) }()
	var once sync.Once
	return lv, func() { once.Do(func() { cancel(); <-done }) }
}
