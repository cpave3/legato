//go:build unix

package service

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// An agent can write its checkout, so a FIFO where git's config belongs
// must not hang the lookup: it is no checkout.
func TestAFIFOForGitsConfigIsNoOrigin(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(dir, ".git", "config"), 0o644); err != nil {
		t.Skipf("no FIFO here: %v", err)
	}
	done := make(chan string, 1)
	go func() { done <- RepoFromWorkDir(dir) }()
	select {
	case repo := <-done:
		if repo != "" {
			t.Fatalf("repo %q", repo)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the lookup hung on a FIFO")
	}
}
