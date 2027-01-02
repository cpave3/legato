package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/pibridge"
	"github.com/cpave3/legato/internal/service"
)

type usageFakeBridgeHost struct {
	fakeBridgeHost
	usageMu sync.Mutex
	usages  []service.ChimeraUsage
}

func (h *usageFakeBridgeHost) recordUsage(_ context.Context, reports []service.ChimeraUsage) error {
	h.usageMu.Lock()
	defer h.usageMu.Unlock()
	h.usages = append(h.usages, reports...)
	return nil
}

func (h *usageFakeBridgeHost) usageCount() int {
	h.usageMu.Lock()
	defer h.usageMu.Unlock()
	return len(h.usages)
}

type scriptedPi struct {
	t        *testing.T
	stdin    *io.PipeReader
	stdout   *io.PipeWriter
	writeMu  sync.Mutex
	exited   chan struct{}
	exitOnce sync.Once
	resumed  bool
}

func newScriptedPi(t *testing.T, resumed bool) (*scriptedPi, ACPAgentProcess) {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	p := &scriptedPi{t: t, stdin: inR, stdout: outW, exited: make(chan struct{}), resumed: resumed}
	go p.serve()
	proc := ACPAgentProcess{
		Stdin:  inW,
		Stdout: outR,
		Exited: p.exited,
		Err:    func() error { return nil },
		Kill: func() {
			p.exitOnce.Do(func() {
				_ = inR.Close()
				_ = outW.Close()
				close(p.exited)
			})
		},
	}
	return p, proc
}

func (p *scriptedPi) send(v any) {
	data, _ := json.Marshal(v)
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	_, _ = p.stdout.Write(append(data, '\n'))
}

func (p *scriptedPi) serve() {
	defer p.exitOnce.Do(func() {
		_ = p.stdout.Close()
		close(p.exited)
	})
	sc := bufio.NewScanner(p.stdin)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		var cmd map[string]any
		if json.Unmarshal(sc.Bytes(), &cmd) != nil {
			continue
		}
		id, _ := cmd["id"].(string)
		typ, _ := cmd["type"].(string)
		switch typ {
		case "get_state":
			sessID := "pi-sess-fresh"
			if p.resumed {
				sessID = "pi-sess-resumed"
			}
			p.send(map[string]any{
				"type": "response", "id": id, "command": "get_state", "success": true,
				"data": map[string]any{
					"sessionId":     sessID,
					"sessionFile":   "/tmp/" + sessID + ".jsonl",
					"model":         map[string]any{"provider": "citron", "id": "Muse Glimmer 1.5 30B INT4 (Q4_K)", "contextWindow": 32768},
					"thinkingLevel": "medium",
				},
			})
		case "get_available_models":
			p.send(map[string]any{
				"type": "response", "id": id, "command": "get_available_models", "success": true,
				"data": map[string]any{"models": []map[string]any{{"provider": "citron", "id": "Muse Glimmer 1.5 30B INT4 (Q4_K)", "contextWindow": 32768}}},
			})
		case "get_available_thinking_levels":
			p.send(map[string]any{
				"type": "response", "id": id, "command": "get_available_thinking_levels", "success": true,
				"data": map[string]any{"levels": []string{"off", "medium", "high"}},
			})
		case "get_commands":
			p.send(map[string]any{
				"type": "response", "id": id, "command": "get_commands", "success": true,
				"data": map[string]any{"commands": []any{}},
			})
		case "get_session_stats":
			p.send(map[string]any{
				"type": "response", "id": id, "command": "get_session_stats", "success": true,
				"data": map[string]any{"contextUsage": map[string]any{"tokens": 120, "contextWindow": 32768}},
			})
		case "get_messages":
			msgs := []map[string]any{}
			if p.resumed {
				msgs = []map[string]any{
					{"role": "user", "content": []map[string]any{{"type": "text", "text": "Earlier turn"}}},
					{"role": "assistant", "content": []map[string]any{{"type": "text", "text": "Earlier reply"}}},
				}
			}
			p.send(map[string]any{
				"type": "response", "id": id, "command": "get_messages", "success": true,
				"data": map[string]any{"messages": msgs},
			})
		case "prompt":
			text, _ := cmd["message"].(string)
			p.send(map[string]any{"type": "response", "id": id, "command": "prompt", "success": true})
			p.send(map[string]any{"type": "agent_start"})
			p.send(map[string]any{"type": "turn_start"})
			p.send(map[string]any{"type": "message_start", "message": map[string]any{"role": "assistant", "content": []any{}}})
			p.send(map[string]any{"type": "message_update", "assistantMessageEvent": map[string]any{"type": "text_start", "contentIndex": 0}})
			p.send(map[string]any{"type": "message_update", "assistantMessageEvent": map[string]any{"type": "text_delta", "contentIndex": 0, "delta": "Ack: " + text}})
			p.send(map[string]any{"type": "message_update", "assistantMessageEvent": map[string]any{"type": "text_end", "contentIndex": 0}})
			p.send(map[string]any{
				"type": "message_end",
				"message": map[string]any{
					"role":     "assistant",
					"provider": "citron",
					"model":    "Muse Glimmer 1.5 30B INT4 (Q4_K)",
					"usage":    map[string]any{"input": 120, "output": 45, "cacheRead": 10},
				},
			})
			p.send(map[string]any{"type": "turn_end"})
			p.send(map[string]any{"type": "agent_end"})
			p.send(map[string]any{"type": "agent_settled"})
		case "abort":
			p.send(map[string]any{"type": "response", "id": id, "command": "abort", "success": true})
		}
	}
}

func TestRunPiBridgeFreshLaunchMessageUsageAndShutdown(t *testing.T) {
	t.Setenv("PI_CODING_AGENT_DIR", filepath.Join(t.TempDir(), "pi-agent"))
	runtimeDir := t.TempDir()
	cwd := t.TempDir()
	host := &usageFakeBridgeHost{}
	var gotCmd, gotEnv []string
	var transcriptBuf bytes.Buffer

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	rolePrompt := filepath.Join(t.TempDir(), "role.md")
	if err := os.WriteFile(rolePrompt, []byte("You are the reviewer."), 0o644); err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() {
		done <- RunPiBridge(ctx, nil, PiBridgeOptions{
			TaskID:           "task-pi-1",
			RuntimeDir:       runtimeDir,
			CWD:              cwd,
			Command:          []string{"/opt/pi/bin/pi", "--mode", "rpc"},
			SystemPromptFile: rolePrompt,
			ExtensionPath:    "/data/pi-mod/legato/index.ts",
			LegatoBin:        "/usr/local/bin/legato",
			Host:             host,
			Transcript:       &transcriptBuf,
			StartAgent: func(_ context.Context, command, env []string, _ string) (ACPAgentProcess, error) {
				gotCmd = append([]string(nil), command...)
				gotEnv = append([]string(nil), env...)
				_, proc := newScriptedPi(t, false)
				return proc, nil
			},
		})
	}()

	waitFor := func(desc string, check func() bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			select {
			case err := <-done:
				t.Fatalf("RunPiBridge exited early while waiting for %s: %v", desc, err)
			default:
			}
			if check() {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %s", desc)
	}

	waitFor("bridge bind and identity", func() bool {
		return host.read(func(h *fakeBridgeHost) bool {
			return h.endpoint != "" && len(h.identities) == 1
		})
	})

	if !slices.Contains(gotCmd, "--append-system-prompt") || !slices.Contains(gotCmd, rolePrompt) {
		t.Fatalf("command missing --append-system-prompt: %v", gotCmd)
	}
	if !slices.Contains(gotCmd, "-e") || !slices.Contains(gotCmd, "/data/pi-mod/legato/index.ts") {
		t.Fatalf("command missing -e extension: %v", gotCmd)
	}
	if !slices.Contains(gotEnv, "LEGATO_PI_MCP=1") || !slices.Contains(gotEnv, "LEGATO_BIN=/usr/local/bin/legato") {
		t.Fatalf("env missing LEGATO_PI_MCP or LEGATO_BIN")
	}

	lock, err := pibridge.ReadLockfile(runtimeDir, "task-pi-1")
	if err != nil || lock.URL == "" {
		t.Fatalf("ReadLockfile = %+v, %v", lock, err)
	}

	resp, err := http.Post(lock.URL+"/v1/sessions/task-pi-1/messages", "application/json", strings.NewReader(`{"content":"hello pi"}`))
	if err != nil {
		t.Fatalf("POST /messages: %v", err)
	}
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("POST /messages status = %d, want 202", resp.StatusCode)
	}
	resp.Body.Close()

	waitFor("reply and usage", func() bool {
		return host.usageCount() == 1 && host.read(func(h *fakeBridgeHost) bool {
			return len(h.activities) >= 2 && h.activities[len(h.activities)-1] == ""
		})
	})

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("RunPiBridge: %v", err)
	}
	if !host.read(func(h *fakeBridgeHost) bool { return h.unbound }) {
		t.Fatal("expected bridge to unbind on shutdown")
	}
}

func TestRunPiBridgeResumeAndMissingSessionError(t *testing.T) {
	t.Setenv("PI_CODING_AGENT_DIR", filepath.Join(t.TempDir(), "pi-agent"))

	t.Run("resume omits system prompt and hydrates history", func(t *testing.T) {
		runtimeDir := t.TempDir()
		host := &usageFakeBridgeHost{}
		var gotCmd []string
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		done := make(chan error, 1)
		go func() {
			done <- RunPiBridge(ctx, nil, PiBridgeOptions{
				TaskID:           "task-pi-resume",
				RuntimeDir:       runtimeDir,
				CWD:              t.TempDir(),
				Command:          []string{"pi", "--mode", "rpc"},
				SystemPromptFile: "/tmp/should-not-pass.md",
				ResumeSessionID:  "pi-sess-resumed",
				Host:             host,
				StartAgent: func(_ context.Context, command, _ []string, _ string) (ACPAgentProcess, error) {
					gotCmd = append([]string(nil), command...)
					_, proc := newScriptedPi(t, true)
					return proc, nil
				},
			})
		}()

		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if host.read(func(h *fakeBridgeHost) bool { return len(h.identities) == 1 }) {
				break
			}
			time.Sleep(15 * time.Millisecond)
		}
		if slices.Contains(gotCmd, "--append-system-prompt") {
			t.Fatalf("resume must not pass --append-system-prompt: %v", gotCmd)
		}
		if !slices.Contains(gotCmd, "--session") || !slices.Contains(gotCmd, "pi-sess-resumed") {
			t.Fatalf("resume missing --session: %v", gotCmd)
		}
		cancel()
		if err := <-done; err != nil {
			t.Fatalf("RunPiBridge resume: %v", err)
		}
	})

	t.Run("missing resume session surfaces visible stderr error", func(t *testing.T) {
		runtimeDir := t.TempDir()
		host := &usageFakeBridgeHost{}
		var transcriptBuf bytes.Buffer
		err := RunPiBridge(context.Background(), nil, PiBridgeOptions{
			TaskID:          "task-pi-missing",
			RuntimeDir:      runtimeDir,
			CWD:             t.TempDir(),
			Command:         []string{"pi", "--mode", "rpc"},
			ResumeSessionID: "missing-id",
			Host:            host,
			Transcript:      &transcriptBuf,
			StartAgent: func(_ context.Context, _, _ []string, logPath string) (ACPAgentProcess, error) {
				_ = os.MkdirAll(filepath.Dir(logPath), 0o700)
				_ = os.WriteFile(logPath, []byte("No session found matching 'missing-id'\n"), 0o600)
				inR, inW := io.Pipe()
				outR, outW := io.Pipe()
				_ = inR.Close()
				_ = outW.Close()
				exited := make(chan struct{})
				close(exited)
				return ACPAgentProcess{
					Stdin:  inW,
					Stdout: outR,
					Exited: exited,
					Err:    func() error { return errors.New("exit status 1") },
					Kill:   func() {},
				}, nil
			},
		})
		if err == nil || !strings.Contains(err.Error(), "No session found matching 'missing-id'") {
			t.Fatalf("RunPiBridge err = %v, want missing session stderr surfaced", err)
		}
		if !host.read(func(h *fakeBridgeHost) bool { return slices.Contains(h.activities, "error") }) {
			t.Fatalf("expected ActivityError to be reported; got %v", host.activities)
		}
	})
}

func TestNativeSessionStorageDirPi(t *testing.T) {
	custom := filepath.Join(t.TempDir(), "custom-pi")
	t.Setenv("PI_CODING_AGENT_DIR", custom)
	got, err := nativeSessionStorageDir("pi")
	if err != nil || got != custom {
		t.Fatalf("with PI_CODING_AGENT_DIR: got (%q, %v), want %q", got, err, custom)
	}

	home := t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", "")
	t.Setenv("HOME", home)
	got, err = nativeSessionStorageDir("pi")
	want := filepath.Join(home, ".pi", "agent")
	if err != nil || got != want {
		t.Fatalf("default: got (%q, %v), want %q", got, err, want)
	}
}

type quaverHost struct{ fakeBridgeHost }

func (h *quaverHost) Session(context.Context, string, string) (BridgeSession, error) {
	return BridgeSession{AgentKind: "quaver", RecordsIdentity: true}, nil
}

func TestQuaverBridgeUsesHostIdentity(t *testing.T) {
	t.Setenv("PI_CODING_AGENT_DIR", t.TempDir())
	host := &quaverHost{}
	run, err := preparePiRun(t.Context(), nil, PiBridgeOptions{TaskID: "q", Command: []string{"pi"}, Host: host, RuntimeDir: t.TempDir(), ResumeSessionID: "prior"})
	if err != nil {
		t.Fatal(err)
	}
	defer run.out.close()
	if !slices.Contains(run.command, "--session-dir") || !slices.Contains(run.command, filepath.Join(os.Getenv("PI_CODING_AGENT_DIR"), "quaver-sessions")) {
		t.Fatal(run.command)
	}
	opts := run.bridgeOptions(t.Context(), ACPAgentProcess{})
	if !opts.Quaver || !opts.Resumed {
		t.Fatal("missing Quaver handshake or resume")
	}
	if err := opts.OnIdentity("prior", "/repo"); err != nil {
		t.Fatal(err)
	}
	if len(host.identities) != 1 || !strings.HasPrefix(host.identities[0], "quaver:prior@") {
		t.Fatal(host.identities)
	}
}

func TestQuaverDoesNotWaitOnAPlainPiProcess(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	err := RunPiBridge(ctx, nil, PiBridgeOptions{
		TaskID: "q", Host: &quaverHost{}, RuntimeDir: t.TempDir(), Command: []string{"pi"},
		StartAgent: func(context.Context, []string, []string, string) (ACPAgentProcess, error) {
			_, proc := newScriptedPi(t, false)
			return proc, nil
		},
	})
	if err == nil || !strings.Contains(err.Error(), "Quaver extension unavailable") {
		t.Fatalf("startup error: %v", err)
	}
}
