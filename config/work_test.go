package config

import (
	"encoding/json"
	"testing"
)

func TestStallMultiplier(t *testing.T) {
	t.Parallel()
	setting, ok := LookupSetting("work.stall_multiplier")
	if !ok || setting.Mode != ModeLive || setting.Class != ClassChange {
		t.Fatalf("setting %+v, want a live change", setting)
	}
	for text, want := range map[string]float64{"": 1, "1": 1, "1.5": 1.5, "0.1": 0.1, "100": 100} {
		raw, _ := json.Marshal(text)
		if _, err := DecodeSetting(setting, raw); err != nil {
			t.Errorf("%q: %v", text, err)
		}
		if got := (WorkConfig{StallMultiplier: text}).Multiplier(); got != want {
			t.Errorf("%q multiplies by %v, want %v", text, got, want)
		}
	}
	for _, text := range []string{"0", "-1", "0.09", "101", "NaN", "Inf", "two"} {
		raw, _ := json.Marshal(text)
		if _, err := DecodeSetting(setting, raw); err == nil {
			t.Errorf("%q was taken", text)
		}
		if got := (WorkConfig{StallMultiplier: text}).Multiplier(); got != 1 {
			t.Errorf("%q in a file multiplies by %v, want 1", text, got)
		}
	}
}
