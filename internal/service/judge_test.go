package service_test

import (
	"testing"

	"github.com/cpave3/legato/internal/engine/hooks"
	"github.com/cpave3/legato/internal/service"
)

// AC 48: each adapter reports its own blindness, with or without its mods:
// Claude Code fully blind, Chimera partly (Legato cannot yet hide its own
// state folders), and Codex cannot judge.
func TestEachAdapterReportsItsOwnJudgeBlindness(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		adapter service.AIToolAdapter
		judges  bool
		want    string
	}{
		{hooks.NewClaudeCodeAdapter("legato"), true, "full"},
		{hooks.NewChimeraAdapter("legato"), true, "partial(state_folders_visible)"},
		{hooks.NewCodexAdapter("legato"), false, ""},
	} {
		blindness, ok := service.JudgeOf(test.adapter)
		if ok != test.judges || blindness.String() != test.want {
			t.Errorf("%s: JudgeOf = %q, %v; want %q, %v", test.adapter.Name(), blindness, ok, test.want, test.judges)
		}
	}
}
