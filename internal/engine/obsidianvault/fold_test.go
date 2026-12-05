package obsidianvault_test

import (
	"testing"

	"github.com/cpave3/legato/internal/engine/obsidianvault"
)

func TestFoldNormalisesThenLowercases(t *testing.T) {
	t.Parallel()
	nfd := "Café" // "Café" with a combining accent, as macOS stores it
	for _, tc := range []struct{ in, want string }{
		{"Notes", "notes"},
		{nfd, "café"},
		{"CAFÉ", "café"},
		{"", ""},
	} {
		if got := obsidianvault.Fold(tc.in); got != tc.want {
			t.Errorf("Fold(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
