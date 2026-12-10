package plan

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// The reader draws a design a plan embeds as one line: the design, its
// pinned revision, its frames and the web address of its canvas.
func TestReaderNamesAnEmbeddedDesign(t *testing.T) {
	m := New(nil)
	m.SetSize(160, 40)
	m.SetWebURL("http://localhost:3080")
	m, _ = m.Update(planMsg{view: &service.PlanView{
		Plan:     store.Plan{ID: "pl-1", Title: "Plan"},
		Revision: store.PlanRevision{Markdown: "# Plan\n\n```design\nname: sidebar\nframes: [phone]\n```\n"},
		Designs:  []service.PlanDesign{{Name: "sidebar", DesignID: "dz-1", Revision: 2, LatestRevision: 2}},
	}})
	content := ansi.Strip(m.viewport.View())
	for _, want := range []string{"sidebar", "revision 2", "frames phone", "http://localhost:3080/designs/dz-1?revision=2"} {
		if !strings.Contains(content, want) {
			t.Fatalf("reader %q does not show %q", content, want)
		}
	}
	if strings.Contains(content, "name: sidebar") {
		t.Fatalf("reader shows the block's source: %q", content)
	}
}
