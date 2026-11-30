package transcript

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func readUsage(t *testing.T, path string, from UsageMark) ([]Request, UsageMark) {
	t.Helper()
	requests, mark, err := ReadUsage(path, from, 0)
	if err != nil {
		t.Fatal(err)
	}
	return requests, mark
}

// The fixtures are cut from real transcripts (Claude Code 2.1.318), with
// every text, path and account removed and the IDs renumbered.
func TestReadUsageReadsEachRequestOfARealTranscriptOnce(t *testing.T) {
	requests, mark := readUsage(t, filepath.Join("testdata", "usage", "main", "session.jsonl"), UsageMark{})
	seen := map[string]Request{}
	for _, r := range requests {
		if _, twice := seen[r.ID]; twice {
			t.Errorf("request %s read twice", r.ID)
		}
		seen[r.ID] = r
		if r.Model != "claude-opus-5-5" {
			t.Errorf("request %s is of model %q: an error Claude Code wrote itself is no request", r.ID, r.Model)
		}
	}
	// 8 requests of 22 lines, and the compaction.
	if len(requests) != 9 {
		t.Fatalf("read %d requests, want 9: %+v", len(requests), requests)
	}
	var compactions []Request
	for _, r := range requests {
		if r.Compaction {
			compactions = append(compactions, r)
		} else if r.Estimated || r.Subagent {
			t.Errorf("a main request is flagged: %+v", r)
		}
	}
	if len(compactions) != 1 || !compactions[0].Estimated || compactions[0].OutputTokens != 17909 ||
		compactions[0].InputTokens+compactions[0].CacheReadTokens != 313519 {
		t.Fatalf("compactions = %+v", compactions)
	}
	again, _ := readUsage(t, filepath.Join("testdata", "usage", "main", "session.jsonl"), mark)
	if len(again) != 0 {
		t.Fatalf("reading on from the end gave %d requests", len(again))
	}
}

func TestReadUsageMarksASubagentsRequests(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("testdata", "usage", "main", "session", "subagents", "*.jsonl"))
	if err != nil || len(files) != 2 {
		t.Fatalf("files = %v, %v", files, err)
	}
	for _, file := range files {
		requests, _ := readUsage(t, file, UsageMark{})
		if len(requests) == 0 {
			t.Errorf("%s has no requests", file)
		}
		for _, r := range requests {
			if !r.Subagent || r.CacheWriteTokens+r.CacheReadTokens+r.InputTokens == 0 {
				t.Errorf("request = %+v", r)
			}
		}
	}
}

// A transcript still being written ends in half a line, and may name a
// request with part of its output: reading in any pieces gives what reading
// it whole gives.
func TestReadUsageInPiecesGivesWhatReadingItWholeGives(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "usage", "main", "session.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	whole, _ := readUsage(t, filepath.Join("testdata", "usage", "main", "session.jsonl"), UsageMark{})
	want := map[string]Request{}
	for _, r := range whole {
		want[r.ID] = r
	}
	path := filepath.Join(t.TempDir(), "session.jsonl")
	got := map[string]Request{}
	var mark UsageMark
	for size := 700; ; size += 700 {
		if size > len(raw) {
			size = len(raw)
		}
		if err := os.WriteFile(path, raw[:size], 0o600); err != nil {
			t.Fatal(err)
		}
		var requests []Request
		requests, mark = readUsage(t, path, mark)
		for _, r := range requests {
			if have, ok := got[r.ID]; !ok || r.Total() > have.Total() {
				got[r.ID] = r
			}
		}
		if size == len(raw) {
			break
		}
	}
	if len(got) != len(want) {
		t.Fatalf("read %d requests in pieces, want %d", len(got), len(want))
	}
	for id, r := range want {
		if got[id] != r {
			t.Errorf("request %s = %+v in pieces, %+v whole", id, got[id], r)
		}
	}
}

func TestReadUsageKeepsTheLargerOfAPartlyWrittenRequest(t *testing.T) {
	line := func(output string) string {
		return `{"type":"assistant","timestamp":"2026-11-30T04:00:00Z","message":{"id":"msg_1","model":"claude-opus-5-5","usage":{"input_tokens":2,"output_tokens":` + output + `}}}` + "\n"
	}
	path := filepath.Join(t.TempDir(), "s.jsonl")
	if err := os.WriteFile(path, []byte(line("1")+line("40")+line("3")), 0o600); err != nil {
		t.Fatal(err)
	}
	requests, _ := readUsage(t, path, UsageMark{})
	if len(requests) != 1 || requests[0].OutputTokens != 40 {
		t.Fatalf("requests = %+v", requests)
	}
}

// A compaction's prompt is the session's cached one while the last request
// is recent, else it is read anew.
func TestACompactionsPromptIsCachedWhileTheCacheLives(t *testing.T) {
	line := func(at time.Time) string {
		return `{"type":"assistant","timestamp":"` + at.Format(time.RFC3339Nano) + `","message":{"id":"msg_1","model":"claude-opus-5-5","usage":{"input_tokens":1,"output_tokens":1,"cache_creation":{"ephemeral_1h_input_tokens":5}}}}` + "\n"
	}
	boundary := func(at time.Time) string {
		return `{"type":"system","subtype":"compact_boundary","uuid":"u1","timestamp":"` + at.Format(time.RFC3339Nano) + `","compactMetadata":{"preTokens":100,"postTokens":10}}` + "\n"
	}
	start := time.Date(2026, 11, 30, 4, 0, 0, 0, time.UTC)
	for gap, cached := range map[time.Duration]bool{time.Minute: true, 50 * time.Minute: true, 2 * time.Hour: false} {
		path := filepath.Join(t.TempDir(), "s.jsonl")
		if err := os.WriteFile(path, []byte(line(start)+boundary(start.Add(gap))), 0o600); err != nil {
			t.Fatal(err)
		}
		requests, _ := readUsage(t, path, UsageMark{})
		if len(requests) != 2 || (requests[1].CacheReadTokens == 100) != cached {
			t.Errorf("after %s: %+v, want cached %t", gap, requests, cached)
		}
	}
}

// A read stops after its limit of bytes and goes on from there, so a long
// transcript never holds the reader up.
func TestReadUsageStopsAtItsLimit(t *testing.T) {
	path := filepath.Join("testdata", "usage", "main", "session.jsonl")
	total := 0
	var mark UsageMark
	for range 1000 {
		requests, next, err := ReadUsage(path, mark, 2000)
		if err != nil {
			t.Fatal(err)
		}
		if next.Offset == mark.Offset {
			break
		}
		total += len(requests)
		mark = next
	}
	info, _ := os.Stat(path)
	if mark.Offset != info.Size() || total < 9 {
		t.Fatalf("offset %d of %d, %d requests", mark.Offset, info.Size(), total)
	}
}
