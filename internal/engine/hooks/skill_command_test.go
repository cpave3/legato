package hooks

import (
	"testing"

	"github.com/cpave3/legato/internal/service"
)

// How each tool runs a Legato-managed skill as its operator would: the
// slash command, alone on the line (LEG-752).
func TestEachToolsSkillCommand(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		adapter    service.AIToolAdapter
		args, want string
	}{
		"claude code, with arguments": {NewClaudeCodeAdapter("legato"), "slice 2 of 5\nthen push", "/legato-skills:handoff slice 2 of 5\nthen push"},
		"claude code, alone":          {NewClaudeCodeAdapter("legato"), "  ", "/legato-skills:handoff"},
		"chimera, with arguments":     {NewChimeraAdapter("legato"), "slice 2 of 5", "/handoff slice 2 of 5"},
		"chimera, alone":              {NewChimeraAdapter("legato"), "", "/handoff"},
	} {
		t.Run(name, func(t *testing.T) {
			skills, ok := c.adapter.(service.SkillsAdapter)
			if !ok {
				t.Fatal("the tool takes no skills")
			}
			if got := skills.SkillCommand("handoff", c.args); got != c.want {
				t.Errorf("command = %q, want %q", got, c.want)
			}
		})
	}
	if _, ok := any(NewCodexAdapter("legato")).(service.SkillsAdapter); ok {
		t.Error("codex takes no skills, so it has no command for one")
	}
}
