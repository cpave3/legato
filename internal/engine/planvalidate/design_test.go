package planvalidate_test

import (
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/planvalidate"
)

func TestDesignEmbedsReadNameFramesAndLines(t *testing.T) {
	markdown := strings.Join([]string{
		"# Plan", // 1
		"",
		"```design", // 3
		"name: sidebar",
		"frames: [collapsed, expanded]",
		"```",
		"",
		"~~~Design", // 8
		"# the whole canvas",
		"name: checkout.v2",
		"~~~",
		"",
		"```design", // 13
		"name: phone",
		"frames: home",
		"```",
		"",
		"```go",
		"name: not-an-embed",
		"```",
	}, "\n")

	embeds, diagnostics := planvalidate.DesignEmbeds([]byte(markdown))
	if len(diagnostics) != 0 {
		t.Fatalf("diagnostics = %+v", diagnostics)
	}
	want := []planvalidate.DesignEmbed{
		{Index: 1, Line: 3, EndLine: 6, Name: "sidebar", Frames: []string{"collapsed", "expanded"}},
		{Index: 2, Line: 8, EndLine: 11, Name: "checkout.v2"},
		{Index: 3, Line: 13, EndLine: 16, Name: "phone", Frames: []string{"home"}},
	}
	if len(embeds) != len(want) {
		t.Fatalf("embeds = %+v", embeds)
	}
	for i := range want {
		got := embeds[i]
		if got.Index != want[i].Index || got.Line != want[i].Line || got.EndLine != want[i].EndLine || got.Name != want[i].Name || strings.Join(got.Frames, ",") != strings.Join(want[i].Frames, ",") {
			t.Errorf("embed %d = %+v, want %+v", i, got, want[i])
		}
	}
}

func TestDesignEmbedsReportBadBlocksAtTheirLine(t *testing.T) {
	cases := map[string]struct {
		body []string
		line int
		want string
	}{
		"no name":         {[]string{"frames: [a]"}, 3, "name"},
		"unknown key":     {[]string{"name: x", "revision: 2"}, 5, `unknown field "revision"`},
		"bad name":        {[]string{"name: ../x"}, 4, "not a design name"},
		"twice":           {[]string{"name: x", "name: y"}, 5, "twice"},
		"empty frame":     {[]string{"name: x", "frames: [a, , b]"}, 5, "frame"},
		"bad frame":       {[]string{"name: x", "frames: [a b]"}, 5, "not a frame ID"},
		"not key value":   {[]string{"sidebar"}, 4, "key: value"},
		"unclosed brackt": {[]string{"name: x", "frames: [a, b"}, 5, "]"},
	}
	for label, c := range cases {
		t.Run(label, func(t *testing.T) {
			markdown := "# Plan\n\n```design\n" + strings.Join(c.body, "\n") + "\n```\n"
			embeds, diagnostics := planvalidate.DesignEmbeds([]byte(markdown))
			if len(embeds) != 0 || len(diagnostics) != 1 {
				t.Fatalf("embeds = %+v, diagnostics = %+v", embeds, diagnostics)
			}
			d := diagnostics[0]
			if d.Kind != planvalidate.Design || d.Index != 1 || d.Line != c.line || !strings.Contains(d.Message, c.want) {
				t.Fatalf("diagnostic = %+v, want line %d and %q", d, c.line, c.want)
			}
		})
	}
}

func TestDesignEmbedsAreNotVisualsForNode(t *testing.T) {
	blocks, diagnostics := planvalidate.Extract([]byte("```design\nname: x\n```\n"))
	if len(blocks) != 0 || len(diagnostics) != 0 {
		t.Fatalf("blocks = %+v, diagnostics = %+v", blocks, diagnostics)
	}
}

func TestParseDesignEmbedReadsOneBlocksSource(t *testing.T) {
	embed, problems := planvalidate.ParseDesignEmbed("name: sidebar\nframes: collapsed, expanded\n")
	if len(problems) != 0 || embed.Name != "sidebar" || strings.Join(embed.Frames, ",") != "collapsed,expanded" {
		t.Fatalf("embed = %+v, problems = %+v", embed, problems)
	}
}
