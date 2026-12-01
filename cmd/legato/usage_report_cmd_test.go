package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/storetest"
)

func TestUsageReportCommand(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "legato.db")
	cfg := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(cfg, []byte("db:\n  path: "+path+"\ndata_dir: "+dir+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LEGATO_CONFIG", cfg)
	ctx := context.Background()
	db, err := storetest.Open(t, path)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := db.AddUsageSpan(ctx, store.UsageSpan{ExecutionID: "ex-1", StartedAt: now.Add(-time.Minute), TaskID: "t", TaskKey: "LEG-1", TaskTitle: "Fix it", Role: "author", Tool: "claude-code"}); err != nil {
		t.Fatal(err)
	}
	cost := int64(1_250_000)
	if err := db.RecordUsageEvents(ctx, []store.UsageEvent{{ExecutionID: "ex-1", At: now, Tool: "claude-code", Model: "claude-opus-5-5", RequestID: "a", InputTokens: 500, CacheReadTokens: 1500, CostMicroUSD: &cost}}); err != nil {
		t.Fatal(err)
	}
	for minute, percent := range []float64{10, 14} {
		if err := db.RecordUsageMeters(ctx, "claude", now.Add(time.Duration(minute)*time.Minute-30*time.Second), []store.UsageMeterReading{{Meter: "weekly", Percent: percent}}); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()

	out, code := runCLICaptured(t, "usage", "report", "--group-by", "task", "--task", "LEG-1")
	if code != 0 || !strings.Contains(out, "2.0k tokens in 1 requests: 500 input, 0 output, 1.5k cache read, 0 cache write.") || strings.Contains(out, "$") || !strings.Contains(out, "LEG-1  Fix it") || !strings.Contains(out, "75%") {
		t.Fatalf("%d:\n%s", code, out)
	}
	if !strings.Contains(out, "Used 4.0% of Claude weekly.") || strings.Count(out, "4.0% of Claude weekly") != 2 {
		t.Fatalf("no share of the window:\n%s", out)
	}
	if out, code = runCLICaptured(t, "usage", "report", "--group-by", "task", "--api-equivalent"); code != 0 || !strings.Contains(out, "API-EQUIVALENT") || !strings.Contains(out, "$1.25") {
		t.Fatalf("%d:\n%s", code, out)
	}
	out, code = runCLICaptured(t, "usage", "report", "--group-by", "role", "--json")
	var envelope struct {
		Data struct {
			Rows []struct {
				Key string `json:"key"`
			} `json:"rows"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &envelope); err != nil || code != 0 || len(envelope.Data.Rows) != 1 || envelope.Data.Rows[0].Key != "author" {
		t.Fatalf("%d: %v\n%s", code, err, out)
	}
	if out, code = runCLICaptured(t, "usage", "report", "--group-by", "moon"); code == 0 || !strings.Contains(out, "moon") {
		t.Fatalf("%d:\n%s", code, out)
	}
}

func TestClaudeUsageRootsAreTheDefaultLoginAndEachAccount(t *testing.T) {
	t.Parallel()
	cfg := &config.Config{ClaudeAccounts: []config.ClaudeAccount{{Name: "work", ConfigDir: "/a/work"}}}
	got := claudeUsageRoots(cfg, func(string) string { return "/env" }, "/home/me")
	if strings.Join(got, " ") != "/home/me/.claude /env /a/work" {
		t.Fatalf("roots = %v", got)
	}
}
