package obsidianvault_test

import (
	"testing"

	"github.com/cpave3/legato/internal/engine/obsidianvault"
)

func TestChangeKeyStringIsSizeMtimeCtimeInode(t *testing.T) {
	t.Parallel()
	key := obsidianvault.ChangeKey{Size: 12, ModTimeNs: 1700000000123456789, ChangeTimeNs: -5, Inode: 18446744073709551615}
	const want = "12:1700000000123456789:-5:18446744073709551615"
	if got := key.String(); got != want {
		t.Fatalf("String() = %q, want %q", got, want)
	}
	back, err := obsidianvault.ParseChangeKey(want)
	if err != nil {
		t.Fatal(err)
	}
	if back != key {
		t.Fatalf("ParseChangeKey(%q) = %+v, want %+v", want, back, key)
	}
}

func TestParseChangeKeyRefusesMalformedKeys(t *testing.T) {
	t.Parallel()
	for _, s := range []string{"", "1:2:3", "1:2:3:4:5", "a:2:3:4", "1:2:3:-4", " 1:2:3:4", "1:2:3:4 "} {
		if _, err := obsidianvault.ParseChangeKey(s); err == nil {
			t.Errorf("ParseChangeKey(%q) = nil error, want one", s)
		}
	}
}
