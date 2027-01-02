package transcript_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/transcript"
)

func TestPiTranscriptFindReadAndScan(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	storage := filepath.Join(home, ".pi", "agent")
	cwd := "/work/my-repo"
	folder := transcript.PiProjectFolder(cwd)
	if folder != "--work-my-repo--" {
		t.Fatalf("PiProjectFolder(%q) = %q, want --work-my-repo--", cwd, folder)
	}
	sessionID := "01a2ca66-c0b8-7532-889c-1594a4f3db4f"
	dir := filepath.Join(storage, "sessions", folder)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "2026-12-31T04-41-01-369Z_"+sessionID+".jsonl")
	lines := "" +
		`{"type":"session","version":3,"id":"` + sessionID + `","timestamp":"2026-12-31T04:41:01.369Z","cwd":"` + cwd + `"}` + "\n" +
		`{"type":"message","id":"m1","parentId":null,"timestamp":"2026-12-31T04:41:02.000Z","message":{"role":"user","content":[{"type":"text","text":"Fix the flaky test"}]}}` + "\n" +
		`{"type":"message","id":"m2","parentId":"m1","timestamp":"2026-12-31T04:41:05.000Z","message":{"role":"assistant","content":[{"type":"thinking","thinking":"Inspecting"},{"type":"text","text":"Fixed the race condition."}]}}` + "\n"
	if err := os.WriteFile(file, []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}

	reader := transcript.Reader{Home: home}
	if path, err := reader.Find(transcript.Quaver, "", cwd, sessionID); err == nil {
		t.Fatalf("Quaver found Pi transcript %s", path)
	}
	quaverFile := filepath.Join(storage, "quaver-sessions", filepath.Base(file))
	if err := os.MkdirAll(filepath.Dir(quaverFile), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(quaverFile, []byte(lines), 0600); err != nil {
		t.Fatal(err)
	}
	if path, err := reader.Find(transcript.Quaver, "", cwd, sessionID); err != nil || path != quaverFile {
		t.Fatalf("Quaver path = %q, %v", path, err)
	}
	found, err := reader.Find(transcript.Pi, "", cwd, sessionID)
	if err != nil {
		t.Fatalf("Find: %v", err)
	}
	if found != file {
		t.Fatalf("Find = %q, want %q", found, file)
	}

	tr, err := transcript.Read(transcript.Pi, found, 5)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if tr.SessionID != sessionID || tr.CWD != cwd {
		t.Fatalf("header = (%q, %q)", tr.SessionID, tr.CWD)
	}
	if len(tr.FirstUser) != 1 || tr.FirstUser[0] != "Fix the flaky test" {
		t.Fatalf("FirstUser = %v", tr.FirstUser)
	}
	if tr.LastAssistant != "Fixed the race condition." {
		t.Fatalf("LastAssistant = %q", tr.LastAssistant)
	}

	from := time.Date(2026, 12, 31, 4, 0, 0, 0, time.UTC)
	to := time.Date(2026, 12, 31, 5, 0, 0, 0, time.UTC)
	scanned, err := reader.Scan(transcript.Pi, "", cwd, from, to)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if len(scanned) != 1 || scanned[0].SessionID != sessionID {
		t.Fatalf("Scan = %+v", scanned)
	}
}
