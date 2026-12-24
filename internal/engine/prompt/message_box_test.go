package prompt

import "testing"

// Screens of Claude Code 2.1.332, as captured from a pane.
func TestAtMessageBox(t *testing.T) {
	t.Parallel()
	const rule = "────────────────────────────────────────\n"
	const box = rule + "❯ \n" + rule + "  ⏵⏵ auto mode on (shift+tab to cycle) · ← for agents\n"
	for name, tt := range map[string]struct {
		screen string
		want   bool
	}{
		"stopped, at the box":           {"● Once\n  ⎿  Interrupted · What should Claude do instead?\n\n" + box, true},
		"a numbered list was sent":      {"❯ 1. Do A\n  2. Do B\n  ⎿  Interrupted\n" + box, true},
		"a draft of several lines":      {rule + "❯ one\n  two\n" + rule + "  ⏵⏵ auto mode on\n", true},
		"the model menu":                {"❯ /model\n" + rule + "  Select model\n  ❯ 7.  Haiku 5.5 ✔\n  s to use this session only · Enter to save · Esc to cancel\n", false},
		"a permission dialog":           {rule + " Read(/tmp/nope)\n Allow this read?\n ❯ 1. Yes\n   2. No\n Esc to cancel · Tab to amend\n", false},
		"a reply that draws a box over": {rule + "❯ \n" + rule + " Allow this read?\n ❯ 1. Yes\n   2. No\n Esc to cancel\n", false},
		"the trust question":            {rule + " Accessing workspace:\n ❯ No, exit\n   Yes, I trust this folder\n Enter to confirm · Esc to cancel\n", false},
		"a shell":                       {"$ \n", false},
		"nothing":                       {"", false},
	} {
		if got := AtMessageBox(tt.screen); got != tt.want {
			t.Errorf("%s: AtMessageBox = %v, want %v", name, got, tt.want)
		}
	}
}
