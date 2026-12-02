package claudeconv

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const sid = "450d8c84-74b4-4055-9523-b3ca0db4b242"

// conversation lays out a Claude Code conversation under root as Claude
// Code 2.1.332 keeps one, returning its transcript's path.
func conversation(t *testing.T, root string) string {
	t.Helper()
	folder := filepath.Join(root, "projects", "-var-home-u-repo")
	files := map[string]string{
		filepath.Join(folder, sid+".jsonl"):                            "{\"type\":\"user\"}\n",
		filepath.Join(folder, sid, "subagents", "agent-a1.jsonl"):      "{\"type\":\"assistant\"}\n",
		filepath.Join(folder, sid, "subagents", "agent-a1.meta.json"):  "{}",
		filepath.Join(folder, sid, "tool-results", "b5snazmtc.txt"):    "big output",
		filepath.Join(root, "file-history", sid, "abc@v1"):             "checkpoint",
		filepath.Join(folder, "other-session.jsonl"):                   "not this one",
		filepath.Join(root, "file-history", "other-session", "abc@v1"): "not this one",
	}
	for path, body := range files {
		write(t, path, body)
	}
	return filepath.Join(folder, sid+".jsonl")
}

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// tree lists every file under root, relative, sorted.
func tree(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		out = append(out, filepath.ToSlash(rel))
		return nil
	})
	slices.Sort(out)
	return out
}

func TestCopyPutsTheConversationAtTheSamePlacesUnderTheOtherRoot(t *testing.T) {
	t.Parallel()
	src, dst := t.TempDir(), t.TempDir()
	transcript := conversation(t, src)
	before := tree(t, src)

	report, err := Copy(src, dst, transcript, sid)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"file-history/" + sid + "/abc@v1",
		"projects/-var-home-u-repo/" + sid + ".jsonl",
		"projects/-var-home-u-repo/" + sid + "/subagents/agent-a1.jsonl",
		"projects/-var-home-u-repo/" + sid + "/subagents/agent-a1.meta.json",
		"projects/-var-home-u-repo/" + sid + "/tool-results/b5snazmtc.txt",
	}
	if got := tree(t, dst); !slices.Equal(got, want) {
		t.Fatalf("copied %q, want %q", got, want)
	}
	if got := read(t, filepath.Join(dst, "projects/-var-home-u-repo/"+sid+"/tool-results/b5snazmtc.txt")); got != "big output" {
		t.Fatalf("tool result = %q", got)
	}
	info, err := os.Stat(filepath.Join(dst, "projects/-var-home-u-repo/"+sid+".jsonl"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("transcript mode = %v, %v", info.Mode(), err)
	}
	if report.Transcript != filepath.Join(dst, "projects/-var-home-u-repo/"+sid+".jsonl") {
		t.Fatalf("report transcript = %q", report.Transcript)
	}
	if len(report.Copied) != 5 || len(report.Skipped)+len(report.SetAside)+len(report.Failed) != 0 {
		t.Fatalf("report = %+v", report)
	}
	if got := tree(t, src); !slices.Equal(got, before) {
		t.Fatalf("source changed: %q, was %q", got, before)
	}
}

func TestCopySkipsIdenticalFilesAndSetsAsideDifferentOnes(t *testing.T) {
	t.Parallel()
	src, dst := t.TempDir(), t.TempDir()
	transcript := conversation(t, src)
	if _, err := Copy(src, dst, transcript, sid); err != nil {
		t.Fatal(err)
	}
	// The conversation went on at the source; the copy at dst is stale.
	write(t, transcript, "{\"type\":\"user\"}\n{\"type\":\"assistant\"}\n")

	report, err := Copy(src, dst, transcript, sid)
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dst, "projects/-var-home-u-repo/"+sid+".jsonl")
	if got := read(t, target); got != "{\"type\":\"user\"}\n{\"type\":\"assistant\"}\n" {
		t.Fatalf("target = %q", got)
	}
	if len(report.Copied) != 1 || len(report.SetAside) != 1 || len(report.Skipped) != 4 {
		t.Fatalf("report = %+v", report)
	}
	aside := report.SetAside[0]
	if !strings.HasPrefix(filepath.Base(aside), sid+".jsonl.legato-replaced-") {
		t.Fatalf("set aside as %q", aside)
	}
	if got := read(t, aside); got != "{\"type\":\"user\"}\n" {
		t.Fatalf("set-aside copy = %q", got)
	}
	for _, path := range tree(t, dst) {
		if strings.Contains(path, ".legato-tmp-") {
			t.Fatalf("temporary file left: %s", path)
		}
	}
}

func TestCopyFollowsNoLinks(t *testing.T) {
	t.Parallel()
	src, dst, outside := t.TempDir(), t.TempDir(), t.TempDir()
	transcript := conversation(t, src)
	write(t, filepath.Join(outside, "secret"), "secret")
	link := filepath.Join(src, "projects/-var-home-u-repo", sid, "tool-results", "leak.txt")
	if err := os.Symlink(filepath.Join(outside, "secret"), link); err != nil {
		t.Fatal(err)
	}
	if _, err := Copy(src, dst, transcript, sid); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(dst, "projects/-var-home-u-repo", sid, "tool-results", "leak.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("link copied: %v", err)
	}
}

func TestCopyRefusesATranscriptOutsideTheSourceProjects(t *testing.T) {
	t.Parallel()
	src, dst := t.TempDir(), t.TempDir()
	conversation(t, src)
	elsewhere := filepath.Join(t.TempDir(), "projects", "x", sid+".jsonl")
	write(t, elsewhere, "{}")
	for _, path := range []string{elsewhere, filepath.Join(src, sid+".jsonl"), filepath.Join(src, "projects", "x", "other.jsonl")} {
		if _, err := Copy(src, dst, path, sid); err == nil {
			t.Fatalf("copied from %s", path)
		}
	}
	if got := tree(t, dst); len(got) != 0 {
		t.Fatalf("wrote %q", got)
	}
}

func TestCopyWithoutCheckpointsStillCopiesTheConversation(t *testing.T) {
	t.Parallel()
	src, dst := t.TempDir(), t.TempDir()
	transcript := conversation(t, src)
	if err := os.RemoveAll(filepath.Join(src, "file-history")); err != nil {
		t.Fatal(err)
	}
	report, err := Copy(src, dst, transcript, sid)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Copied) != 4 {
		t.Fatalf("report = %+v", report)
	}
}

func TestCopyLeavesNoTemporaryFileWhenAWriteFails(t *testing.T) {
	t.Parallel()
	if os.Getuid() == 0 {
		t.Skip("root writes anywhere")
	}
	src, dst := t.TempDir(), t.TempDir()
	transcript := conversation(t, src)
	sub := filepath.Join(dst, "projects/-var-home-u-repo", sid, "subagents")
	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(sub, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(sub, 0o700) })

	report, err := Copy(src, dst, transcript, sid)
	if err == nil {
		t.Fatalf("copied into a read-only folder: %+v", report)
	}
	for _, path := range tree(t, dst) {
		if strings.Contains(path, ".legato-tmp-") {
			t.Fatalf("temporary file left: %s", path)
		}
	}
}
