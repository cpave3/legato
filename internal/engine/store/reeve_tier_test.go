package store

import (
	"context"
	"path/filepath"
	"testing"
)

func TestAReeveSessionKeepsItsTierAcrossAResume(t *testing.T) {
	ctx := context.Background()
	s, err := New(filepath.Join(t.TempDir(), "legato.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	taskID, err := s.CreateReeveTask(ctx, "The Reeve")
	if err != nil {
		t.Fatal(err)
	}
	row := ReeveSession{TaskID: taskID, State: ReeveRunning, AgentKind: "claude-code", Tier: "fast", LaunchArgs: "[]", APIToken: "t", APITokenHash: "h"}
	if err := s.InsertReeveSession(ctx, row); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetReeveSession(ctx, taskID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Tier != "fast" {
		t.Fatalf("tier after insert = %q", got.Tier)
	}
	if err := s.SetReeveSessionState(ctx, taskID, ReeveEnded); err != nil {
		t.Fatal(err)
	}
	got.Tier = "deep"
	got.APIToken, got.APITokenHash = "t2", "h2"
	if err := s.ResumeReeveSession(ctx, *got); err != nil {
		t.Fatal(err)
	}
	got, err = s.GetReeveSession(ctx, taskID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Tier != "deep" {
		t.Fatalf("tier after resume = %q", got.Tier)
	}
}
