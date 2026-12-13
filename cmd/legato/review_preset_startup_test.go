package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/cpave3/legato/config"
)

func TestLegatoRefusesToStartWithAnUnusableDefaultReviewPresetInConfigYAML(t *testing.T) {
	t.Parallel()
	for file, want := range map[string]string{
		"":                                    "",
		"review_passes:\n  preset: nowhere\n": `review_passes.preset: review preset "nowhere": no such review preset`,
		"review_passes:\n  preset: broken\n  presets: [{name: broken, extends: legato-v1, stages: {runner: []}}]\n": "takes exactly one module",
	} {
		cfg, err := config.LoadBytes([]byte(file))
		if err != nil {
			t.Fatal(err)
		}
		err = checkReviewPresetAtStart(cfg, func(string, ...any) {})
		if (want == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), want)) {
			t.Errorf("%q: err = %v, want %q", file, err, want)
		}
	}
}

// A default saved in the database never stops Legato starting
// (ApplySettings' rule): it is logged instead.
func TestAnUnusableDefaultReviewPresetFromTheDatabaseIsLoggedNotRefused(t *testing.T) {
	t.Parallel()
	cfg, err := config.LoadBytes(nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := config.Overlay(cfg, map[string]json.RawMessage{"review_passes.preset": json.RawMessage(`"scoped+later"`)}); err != nil {
		t.Fatal(err)
	}
	var logged []string
	err = checkReviewPresetAtStart(cfg, func(format string, args ...any) { logged = append(logged, format) })
	if err != nil {
		t.Fatalf("Legato refused to start on a database value: %v", err)
	}
	if len(logged) != 1 {
		t.Fatalf("logged %v, want one line", logged)
	}
}
