package config

import (
	"fmt"
	"slices"
	"strings"
)

// The values voice.local's settings take, empty included (their
// default). internal/engine/crispasr pins what each names; a service test
// holds the two lists together.
var (
	VoiceLocalModels       = []string{"", "transcribe-2", "transcribe-2-nano"}
	VoiceLocalQuants       = []string{"", "q4_k", "q5_k", "q6_k", "q8_0", "f16"}
	VoiceLocalAccelerators = []string{"", "auto", "cpu", "vulkan", "cuda", "hip", "metal"}
)

// validateVoice refuses a voice block naming a backend, model,
// quantisation, accelerator or language Legato does not know.
func validateVoice(v VoiceConfig) error {
	check := func(key, value string, allowed []string) error {
		if slices.Contains(allowed, strings.TrimSpace(value)) {
			return nil
		}
		return fmt.Errorf("%s must be one of %s, not %q", key, strings.Join(allowed[1:], ", "), value)
	}
	if err := check("voice.backend", v.Backend, []string{"", VoiceBackendWyoming, VoiceBackendLocal}); err != nil {
		return err
	}
	if err := check("voice.local.model", v.Local.Model, VoiceLocalModels); err != nil {
		return err
	}
	if err := check("voice.local.quant", v.Local.Quant, VoiceLocalQuants); err != nil {
		return err
	}
	if err := check("voice.local.accelerator", v.Local.Accelerator, VoiceLocalAccelerators); err != nil {
		return err
	}
	if err := voiceLanguage(strings.TrimSpace(v.Language)); err != nil {
		return fmt.Errorf("voice.language: %w", err)
	}
	return nil
}
