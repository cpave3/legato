package acpbridge

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// TestLiveAgy runs the bridge on a real `agy acp`, when LEGATO_AGY_LIVE
// names the agy to run. Signed in (LEGATO_AGY_LIVE_SIGNED_IN=1) it opens a
// session and runs one short turn; otherwise it checks that agy's refusal
// reaches the person as the sign-in hint. It spends a model turn.
func TestLiveAgy(t *testing.T) {
	agy := os.Getenv("LEGATO_AGY_LIVE")
	if agy == "" {
		t.Skip("set LEGATO_AGY_LIVE=/path/to/agy to run against a real agy")
	}
	signedIn := os.Getenv("LEGATO_AGY_LIVE_SIGNED_IN") == "1"
	work := t.TempDir()
	cmd := exec.Command(agy, "acp")
	cmd.Dir = work
	cmd.Env = append(os.Environ(), "AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1")
	stdin, _ := cmd.StdinPipe()
	stdout, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()

	var events []map[string]any
	b := New(Options{
		TaskID: "live", CWD: work, AgentInput: stdin, AgentOutput: stdout,
		Profile: Profile{Kind: "antigravity", Label: "Antigravity", ModelProvider: "google", SteerWhileBusy: true, SignInHint: "sign in",
			SystemPromptMeta: func(prompt string) map[string]any {
				return map[string]any{"antigravity": map[string]any{"systemPrompt": map[string]any{"append": prompt}}}
			}},
		SystemPrompt: "Answer in one word.",
		OnEvent:      func(event map[string]any) { events = append(events, event) },
	})
	defer b.Close()
	ctx, stop := context.WithTimeout(context.Background(), 90*time.Second)
	defer stop()
	err := b.Start(ctx)
	b.mu.Lock()
	t.Logf("capabilities: %+v", b.capabilities)
	b.mu.Unlock()
	if !signedIn {
		var signIn *SignInError
		if !errors.As(err, &signIn) {
			t.Fatalf("start = %v, want the sign-in error", err)
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	b.Send("Say ok.")
	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) {
		b.mu.Lock()
		done := b.session.turns > 0
		b.mu.Unlock()
		if done {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	snap := b.session.snapshot("live", "google")
	t.Logf("model %q, mode %q, %d messages", snap.Model.ModelID, snap.Mode, len(snap.Messages))
	var kinds []string
	for _, event := range events {
		kinds = append(kinds, event["type"].(string))
	}
	t.Logf("events: %s", strings.Join(kinds, " "))
	shut, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	b.Shutdown(shut)
}
