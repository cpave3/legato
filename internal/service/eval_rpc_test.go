package service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/hooks"
	"github.com/cpave3/legato/internal/engine/pibridge"
	"github.com/cpave3/legato/internal/leaf/evalsession"
)

// Opt in with an absolute path to Pi. Real RPC and tools, a deterministic
// local provider and the usual pure test spawner instead of tmux and bwrap.
func TestPureTrialOfflineRPC(t *testing.T) {
	pi := os.Getenv("LEGATO_TEST_PI")
	if pi == "" {
		t.Skip("set LEGATO_TEST_PI for offline RPC")
	}
	if !filepath.IsAbs(pi) {
		t.Fatal("need an absolute Pi path")
	}
	for _, window := range []int{262144, 131072, 32768} {
		t.Run(fmt.Sprint(window), func(t *testing.T) {
			f := retentionFixture(t, window)
			for _, agent := range []string{"pi", "quaver"} {
				t.Run(agent, func(t *testing.T) {
					runOfflineTrial(t, f, pi, agent, window)

				})
			}
		})
	}
}

func runOfflineTrial(t *testing.T, f *pureFixture, pi, agent string, window int) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	f.pure.StartPending(ctx)
	o := f.spawner.byStep["work"]
	if o.AgentKind != agent || o.EvalSession == nil {
		t.Fatalf("expected %s, got %s", agent, o.AgentKind)
	}
	id := "rpc-" + agent
	f.recordControlledAgent(t, id, o)
	for _, name := range []string{"price.py", "report.py", "check.py"} {
		data, err := os.ReadFile("../../examples/session-eval/fixture/" + name)
		if err != nil {
			t.Fatal(err)
		}
		writeAt(t, o.WorkingDir, name, string(data))
	}
	var summaries, edits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var request struct {
			Tools    []any
			Messages json.RawMessage
		}
		if err := json.Unmarshal(raw, &request); err != nil {
			t.Error(err)
			return
		}
		history := string(request.Messages)
		delta := map[string]any{"role": "assistant", "content": "OK"}
		finish := "stop"
		if len(request.Tools) == 0 {
			summaries.Add(1)
			if strings.Contains(history, "Correction") {
				delta["content"] = "Correction. The only output key must be net."
			}
		} else if strings.Contains(history, "Apply the corrected requirement") && strings.Contains(history, "only output key must be net") && edits.Load() < 2 {
			index := edits.Add(1)
			name := []string{"price.py", "report.py"}[index-1]
			args, _ := json.Marshal(map[string]string{"path": name, "content": o.EvalSession.Verify[name]})
			delta["tool_calls"] = []any{map[string]any{"index": 0, "id": fmt.Sprint("edit", index), "type": "function", "function": map[string]string{"name": "write", "arguments": string(args)}}}
			finish = "tool_calls"
		}
		w.Header().Set("Content-Type", "text/event-stream")
		data, _ := json.Marshal(map[string]any{"id": "chatcmpl-offline", "object": "chat.completion.chunk", "model": "coder", "choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}}})
		fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", data)
	}))
	defer server.Close()
	home := t.TempDir()
	writeAt(t, home, "settings.json", `{"compaction":{"keepRecentTokens":1}}`)
	writeAt(t, home, "models.json", fmt.Sprintf(`{"providers":{"local":{"api":"openai-completions","apiKey":"fixture","baseUrl":"%s/v1","models":[{"id":"coder","name":"coder","contextWindow":524288,"maxTokens":8192}]}}}`, server.URL))
	common, err := hooks.InstallPiMod(home)
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"--offline", "--mode", "rpc", "--no-approve", "--no-extensions", "--model", o.Model, "-e", filepath.Join(common, "index.ts")}
	if agent == "quaver" {
		dir, err := hooks.InstallQuaverMod(home)
		if err != nil {
			t.Fatal(err)
		}
		args = append(args, "-e", filepath.Join(dir, "index.ts"))
	}
	cmd := exec.CommandContext(ctx, pi, args...)
	cmd.Dir = o.WorkingDir
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "PI_CODING_AGENT_DIR=" + home, fmt.Sprintf("LEGATO_PI_EVAL_WINDOW=%d", *o.EvalSession.ContextWindow)}
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		in.Close()
		if err := cmd.Wait(); err != nil {
			t.Error(err)
		}
	}()
	done := make(chan error, 1)
	b := pibridge.New(pibridge.Options{CWD: o.WorkingDir, AgentInput: in, AgentOutput: out, Quaver: agent == "quaver", Eval: o.EvalSession, Prompt: o.Assignment,
		OnToolResult: func() error { return ObserveEvalSession(ctx, f.db, id, nil) },
		OnEval: func(r evalsession.Report) error {
			err := ObserveEvalSession(ctx, f.db, id, &r)
			done <- err
			return err
		},
		OnEvent: func(e map[string]any) {
			if e["type"] == "error" {
				select {
				case done <- fmt.Errorf("bridge error: %v", e["error"]):
				default:
				}
			}
		},
	})
	defer b.Close()
	if err := b.Start(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := f.workflows.CheckAgentWaits(ctx); err != nil {
		t.Fatal(err)
	}
	trace, err := NewTraceReader(f.db).Trace(ctx, o.WorkflowRunID)
	if err != nil {
		t.Fatal(err)
	}
	r := trace.Steps[0].Attempts[0].Session
	if r == nil || r.Verified == nil || !*r.Verified || r.FirstVerifiedMS == nil || len(r.Compactions) != 2 || r.Reopens != 1 || edits.Load() != 2 || (agent == "pi" && summaries.Load() < 2) || (agent == "quaver" && summaries.Load() != 0) || r.Observed != window {
		t.Fatalf("report %+v, edits %d summaries %d", r, edits.Load(), summaries.Load())
	}
}
