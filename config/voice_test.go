package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVoiceBackendDefaultsToWyoming(t *testing.T) {
	t.Parallel()
	cases := []struct {
		v           VoiceConfig
		backend     string
		transcribes bool
	}{
		{VoiceConfig{}, VoiceBackendWyoming, false},
		{VoiceConfig{Enabled: true}, VoiceBackendWyoming, false},
		{VoiceConfig{Enabled: true, WhisperURL: "tcp://h:10300"}, VoiceBackendWyoming, true},
		{VoiceConfig{Enabled: true, WhisperURL: "tcp://h:10300", Backend: "wyoming"}, VoiceBackendWyoming, true},
		{VoiceConfig{Enabled: true, Backend: "local"}, VoiceBackendLocal, true},
		{VoiceConfig{Enabled: true, WhisperURL: "tcp://h:10300", Backend: "local"}, VoiceBackendLocal, true},
		{VoiceConfig{Backend: "local"}, VoiceBackendLocal, false},
	}
	for i, c := range cases {
		if got := c.v.BackendName(); got != c.backend {
			t.Errorf("case %d: backend %s, want %s", i, got, c.backend)
		}
		if got := c.v.Transcribes(); got != c.transcribes {
			t.Errorf("case %d: transcribes %v, want %v", i, got, c.transcribes)
		}
	}
	if (VoiceConfig{}).LanguageCode() != "en" || (VoiceConfig{Language: "auto"}).LanguageCode() != "auto" {
		t.Error("language defaults to en")
	}
}

func TestVoiceSettingsAreRegisteredUnderDictation(t *testing.T) {
	t.Parallel()
	for _, key := range []string{"voice.backend", "voice.language", "voice.local.model", "voice.local.quant", "voice.local.accelerator"} {
		s, ok := LookupSetting(key)
		if !ok {
			t.Fatalf("%s is not a setting", key)
		}
		if s.Section != SectionInput || s.Group != "Dictation" || s.Mode != ModeRestart {
			t.Errorf("%s: %s/%s %s", key, s.Section, s.Group, s.Mode)
		}
	}
	if IsFileOnly("voice.backend") {
		t.Error("voice.backend is kept in the database")
	}
}

func TestVoiceConfigRefusesUnknownValues(t *testing.T) {
	for _, bad := range []string{
		"voice:\n  backend: whisper\n",
		"voice:\n  local:\n    model: large\n",
		"voice:\n  local:\n    quant: q2\n",
		"voice:\n  local:\n    accelerator: tpu\n",
		"voice:\n  language: English\n",
	} {
		path := filepath.Join(t.TempDir(), "config.yaml")
		if err := os.WriteFile(path, []byte(bad), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("LEGATO_CONFIG", path)
		if _, err := Load(); err == nil || !strings.Contains(err.Error(), "voice.") {
			t.Errorf("%q: want a refusal naming the setting, got %v", bad, err)
		}
	}
	path := filepath.Join(t.TempDir(), "config.yaml")
	good := "voice:\n  enabled: true\n  backend: local\n  language: auto\n  local:\n    model: transcribe-2-nano\n    quant: q4_k\n    accelerator: vulkan\n"
	if err := os.WriteFile(path, []byte(good), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LEGATO_CONFIG", path)
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Voice.BackendName() != "local" || cfg.Voice.Local.Model != "transcribe-2-nano" || cfg.Voice.Local.Quant != "q4_k" || cfg.Voice.Local.Accelerator != "vulkan" || cfg.Voice.LanguageCode() != "auto" {
		t.Errorf("loaded %+v", cfg.Voice)
	}
}
