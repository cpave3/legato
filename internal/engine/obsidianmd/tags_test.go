package obsidianmd_test

import (
	"reflect"
	"testing"

	"github.com/cpave3/legato/internal/engine/obsidianmd"
)

func TestParseReadsInlineTags(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		cite string
		src  string
		want []string // Display forms; Key is checked by its own test
	}{
		{"a tag at the start of a line and after white space", helpTags, "#one and #two\n\t#three", []string{"one", "two", "three"}},
		{"a tag ends at any other character", helpTags, "#done. #why? #a,b (#paren)", []string{"done", "why", "a"}},
		{"code spans are ignored", helpTags, "see `#code` and ``#also`` but #real", []string{"real"}},
		{"fenced code is ignored", helpTags, "```\n#fenced\n```\n~~~\n#tilde\n~~~\n#after", []string{"after"}},
		{"indented code is ignored", helpTags, "para\n\n    #indented\n\n#after", []string{"after"}},
		{"%% comments are ignored, inline and as blocks", helpBasicSyntax, "a %%#hidden%% #shown\n\n%%\n#block\n%%\n#end", []string{"shown", "end"}},
		{"an unclosed %% hides nothing", undocumented, "%% #open", []string{"open"}},
		{"%% inside code does not open a comment", undocumented, "`%%` #shown `%%`", []string{"shown"}},
		{"inline and block math are ignored", helpAdvanced, "$x #m$ #a\n\n$$\n#block\n$$\n#b", []string{"a", "b"}},
		{"dollar amounts are not math", helpAdvanced, "costs $5 #budget and $10", []string{"budget"}},
		{"an unclosed $$ is plain text", undocumented, "$$ #open", []string{"open"}},
		{"a # with no white space before it is never a tag", helpTags, "https://x.com/#frag [[Page#Heading]] <a href=\"#x\">y</a> word#no", nil},
		{"the #s that open a heading are not tags, a later #tag is", helpTags, "## Title #tag\n# #first ##", []string{"tag", "first"}},
		{"numbers only are not tags", helpTags, "#1984 #2026-01-02 #y1984 #_/-", []string{"y1984"}},
		{"nested tags keep their parts", helpTags, "#inbox/to-read #inbox/", []string{"inbox/to-read", "inbox"}},
		{"emoji and joined emoji", helpTags, "#🚀 #👍🏽 #👨‍👩‍👧 #done✅", []string{"🚀", "👍🏽", "👨‍👩‍👧", "done✅"}},
		{"a #tag inside link text is not a tag", undocumented, "[[P|see #a]] [see #b](N) #c", []string{"c"}},
		{"raw HTML is ignored", undocumented, "<div>\n#inhtml\n</div>\n\n#out", []string{"out"}},
		{"tags in lists, quotes and tables", helpTags, "- #listed\n\n> #quoted\n\n| a |\n|---|\n| #cell |", []string{"listed", "quoted", "cell"}},
		{"tags in an unreferenced footnote", undocumented, "[^1]: note #foot", []string{"foot"}},
		{"an escaped # is not a tag", undocumented, `\#not #yes`, []string{"yes"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var got []string
			for _, tag := range obsidianmd.Parse([]byte(tc.src)).Tags {
				got = append(got, tag.Display)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("%s: tags of %q = %q, want %q", tc.cite, tc.src, got, tc.want)
			}
		})
	}
}

// Tags are distinct by key, NFC then lower-cased the way Obsidian's
// toLowerCase does it, and keep the form of their first occurrence
// (Obsidian Help › Tags: tags are case-insensitive).
func TestTagKeysFoldCaseAndKeepTheFirstForm(t *testing.T) {
	t.Parallel()
	src := "---\ntags: [Project]\n---\n#PROJECT #Straße #STRASSE #Café #café"
	got := obsidianmd.Parse([]byte(src)).Tags
	want := []obsidianmd.Tag{
		{Key: "project", Display: "Project"},
		{Key: "straße", Display: "Straße"},
		{Key: "strasse", Display: "STRASSE"},
		{Key: "café", Display: "Café"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s: Tags = %#v, want %#v", helpTags, got, want)
	}
}
