package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/crispasr"
	"github.com/cpave3/legato/internal/service"
)

func TestVoiceSetupSaysWhenTheSettingsNameSomethingElse(t *testing.T) {
	t.Parallel()
	plan := service.LocalVoicePlan{Model: "transcribe-2-nano", Quant: "q8_0", Accelerator: "cpu", Requested: "cpu"}
	for _, c := range []struct {
		local config.VoiceLocalConfig
		want  bool
	}{
		{config.VoiceLocalConfig{}, false},
		{config.VoiceLocalConfig{Model: "transcribe-2-nano", Accelerator: "cpu"}, false},
		{config.VoiceLocalConfig{Model: "transcribe-2"}, true},
		{config.VoiceLocalConfig{Quant: "q4_k"}, true},
		{config.VoiceLocalConfig{Accelerator: "vulkan"}, true},
	} {
		if got := differs(c.local, plan); got != c.want {
			t.Errorf("%+v: differs %v, want %v", c.local, got, c.want)
		}
	}
	auto := service.LocalVoicePlan{Model: "transcribe-2", Quant: "q8_0", Accelerator: "vulkan", Requested: "auto"}
	if differs(config.VoiceLocalConfig{Accelerator: "auto"}, auto) {
		t.Error("auto that resolved to vulkan is what was set up")
	}
}

func TestVoiceSetupPrintsProgressALineAStepAndEveryTenPercent(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	show := setupPrinter(&out)
	step := func(name string, done int64) service.LocalVoiceSetup {
		return service.LocalVoiceSetup{Running: true, Step: name, Files: []crispasr.Progress{{Name: "m", Done: done, Total: 1000}}}
	}
	for _, s := range []service.LocalVoiceSetup{step("Downloading m", 0), step("Downloading m", 50), step("Downloading m", 120), step("Downloading m", 130), step("Set up", 1000)} {
		show(s)
	}
	show(service.LocalVoiceSetup{})
	got := strings.Split(strings.TrimSpace(out.String()), "\n")
	want := []string{"Downloading m: 0 B of 1000 B (0%)", "Downloading m: 120 B of 1000 B (12%)", "Set up: 1000 B of 1000 B (100%)"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("printed %q, want %q", got, want)
	}
}
