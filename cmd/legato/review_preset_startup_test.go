package main

import (
	"strings"
	"testing"

	"github.com/cpave3/legato/config"
)

func TestLegatoRefusesToStartWithAnUnusableDefaultReviewPreset(t *testing.T) {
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
		err = checkReviewPresetAtStart(cfg)
		if (want == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), want)) {
			t.Errorf("%q: err = %v, want %q", file, err, want)
		}
	}
}
