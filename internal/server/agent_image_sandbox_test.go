package server

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// imageAgents answers GetAgentSession per task, and ToolCallExecution per
// call, for the sandbox tests: two agents, and a call from an execution
// that has been replaced.
type imageAgents struct {
	service.AgentService
	sessions map[string]*store.AgentSession
	calls    map[string]imageCallBinding
}

type imageCallBinding struct {
	executionID string
	sandboxed   bool
	found       bool
	ambiguous   bool
}

func (f *imageAgents) GetAgentSession(_ context.Context, taskID string) (*store.AgentSession, error) {
	if session, ok := f.sessions[taskID]; ok {
		return session, nil
	}
	return nil, fmt.Errorf("no session for %s", taskID)
}

func (f *imageAgents) ToolCallExecution(_ context.Context, _ string, callID string) (string, bool, bool, error) {
	if binding, ok := f.calls[callID]; ok {
		if binding.ambiguous {
			return "", false, false, store.ErrAmbiguousToolCall
		}
		return binding.executionID, binding.sandboxed, binding.found, nil
	}
	return "", false, false, nil
}

func sandboxSession(id int, taskID, executionID string) *store.AgentSession {
	return &store.AgentSession{ID: id, TaskID: taskID, ExecutionID: executionID, Sandboxed: true, Status: "running"}
}

// A sandboxed agent's /tmp is its execution's own folder on the host, not
// the host's /tmp: the preview must serve the execution's bytes, even when
// a different image sits at the same path on the host.
func TestAgentImageServesASandboxedTmpImageFromItsExecution(t *testing.T) {
	t.Parallel()
	scratch := t.TempDir()
	sandboxContent := pngBytes(t)
	hostContent := append([]byte(nil), pngBytes(t)...)
	hostContent = append(hostContent, []byte("host-only")...)
	// A real host /tmp file, at the same relative path.
	hostDir, err := os.MkdirTemp("/tmp", "legato-host-tmp-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(hostDir) })
	writeFile(t, filepath.Join(hostDir, "shot.png"), hostContent)
	writeFile(t, filepath.Join(scratch, "ex-1", "tmp", filepath.Base(hostDir), "shot.png"), sandboxContent)

	server := New(nil, &imageAgents{sessions: map[string]*store.AgentSession{"task-1": sandboxSession(1, "task-1", "ex-1")}}, nil, ":0")
	server.SetSandboxScratchRoot(scratch)

	response := getAgentImage(t, server, "task-1", filepath.Join(hostDir, "shot.png"))

	if response.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	if len(response.Body.Bytes()) != len(sandboxContent) || string(response.Body.Bytes()) != string(sandboxContent) {
		t.Fatalf("served %d bytes, want the execution's %d, not the host's %d", response.Body.Len(), len(sandboxContent), len(hostContent))
	}
}

// With no host counterpart at all, the preview still shows the image.
func TestAgentImageServesASandboxedTmpImageWithNoHostFile(t *testing.T) {
	t.Parallel()
	scratch := t.TempDir()
	content := pngBytes(t)
	writeFile(t, filepath.Join(scratch, "ex-1", "tmp", "private", "shot.png"), content)
	server := New(nil, &imageAgents{sessions: map[string]*store.AgentSession{"task-1": sandboxSession(1, "task-1", "ex-1")}}, nil, ":0")
	server.SetSandboxScratchRoot(scratch)

	response := getAgentImage(t, server, "task-1", "/tmp/private/shot.png")

	if response.Code != http.StatusOK || len(response.Body.Bytes()) != len(content) {
		t.Fatalf("status=%d, %d bytes: %s", response.Code, response.Body.Len(), response.Body.String())
	}
}

// Two executions, each with its own image at the same /tmp path: each
// preview resolves only its own.
func TestAgentImageKeepsConcurrentExecutionsApart(t *testing.T) {
	t.Parallel()
	scratch := t.TempDir()
	first, second := pngBytes(t), append(append([]byte(nil), pngBytes(t)...), []byte("second")...)
	writeFile(t, filepath.Join(scratch, "ex-1", "tmp", "shot.png"), first)
	writeFile(t, filepath.Join(scratch, "ex-2", "tmp", "shot.png"), second)
	server := New(nil, &imageAgents{sessions: map[string]*store.AgentSession{
		"task-1": sandboxSession(1, "task-1", "ex-1"),
		"task-2": sandboxSession(2, "task-2", "ex-2"),
	}}, nil, ":0")
	server.SetSandboxScratchRoot(scratch)

	if response := getAgentImage(t, server, "task-1", "/tmp/shot.png"); response.Code != http.StatusOK || len(response.Body.Bytes()) != len(first) {
		t.Fatalf("task-1: status=%d, %d bytes", response.Code, response.Body.Len())
	}
	if response := getAgentImage(t, server, "task-2", "/tmp/shot.png"); response.Code != http.StatusOK || len(response.Body.Bytes()) != len(second) {
		t.Fatalf("task-2: status=%d, %d bytes", response.Code, response.Body.Len())
	}
}

// A preview bound to a call from a replaced execution serves that
// execution's image, and never the replacement's, even when the original
// file has gone.
func TestAgentImageBindsACallToItsOriginalExecution(t *testing.T) {
	t.Parallel()
	scratch := t.TempDir()
	original, replacement := pngBytes(t), append(append([]byte(nil), pngBytes(t)...), []byte("replacement")...)
	writeFile(t, filepath.Join(scratch, "ex-1", "tmp", "shot.png"), original)
	writeFile(t, filepath.Join(scratch, "ex-2", "tmp", "shot.png"), replacement)
	agents := &imageAgents{
		sessions: map[string]*store.AgentSession{"task-1": sandboxSession(1, "task-1", "ex-2")},
		calls:    map[string]imageCallBinding{"c-old": {executionID: "ex-1", sandboxed: true, found: true}},
	}
	server := New(nil, agents, nil, ":0")
	server.SetSandboxScratchRoot(scratch)

	if response := getAgentImageWithCall(t, server, "task-1", "/tmp/shot.png", "c-old"); response.Code != http.StatusOK || len(response.Body.Bytes()) != len(original) {
		t.Fatalf("bound call: status=%d, %d bytes", response.Code, response.Body.Len())
	}
	if response := getAgentImage(t, server, "task-1", "/tmp/shot.png"); response.Code != http.StatusOK || len(response.Body.Bytes()) != len(replacement) {
		t.Fatalf("current session: status=%d, %d bytes", response.Code, response.Body.Len())
	}
	// The original execution's folder is gone: unavailable, not the new one.
	if err := os.Remove(filepath.Join(scratch, "ex-1", "tmp", "shot.png")); err != nil {
		t.Fatal(err)
	}
	if response := getAgentImageWithCall(t, server, "task-1", "/tmp/shot.png", "c-old"); response.Code != http.StatusNotFound {
		t.Fatalf("gone original: status=%d body=%s", response.Code, response.Body.String())
	}
}

// A sandboxed /tmp image missing from the execution is unavailable, even
// when the host has a file at the same path.
func TestAgentImageDoesNotServeTheHostForAMissingSandboxedTmpImage(t *testing.T) {
	t.Parallel()
	hostDir, err := os.MkdirTemp("/tmp", "legato-host-tmp-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(hostDir) })
	writeFile(t, filepath.Join(hostDir, "shot.png"), pngBytes(t))
	server := New(nil, &imageAgents{sessions: map[string]*store.AgentSession{"task-1": sandboxSession(1, "task-1", "ex-1")}}, nil, ":0")
	server.SetSandboxScratchRoot(t.TempDir())

	if response := getAgentImage(t, server, "task-1", filepath.Join(hostDir, "shot.png")); response.Code != http.StatusNotFound {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
}

// A link inside the execution's /tmp that leads out of it is refused.
func TestAgentImageRefusesASymlinkOutOfTheSandboxedTmp(t *testing.T) {
	t.Parallel()
	scratch := t.TempDir()
	secret := writeFile(t, filepath.Join(t.TempDir(), "secret.png"), pngBytes(t))
	if err := os.MkdirAll(filepath.Join(scratch, "ex-1", "tmp"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(scratch, "ex-1", "tmp", "link.png")); err != nil {
		t.Fatal(err)
	}
	server := New(nil, &imageAgents{sessions: map[string]*store.AgentSession{"task-1": sandboxSession(1, "task-1", "ex-1")}}, nil, ":0")
	server.SetSandboxScratchRoot(scratch)

	if response := getAgentImage(t, server, "task-1", "/tmp/link.png"); response.Code != http.StatusNotFound {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
}

// A relative path resolves in the session's recorded working directory,
// without a native endpoint to ask.
func TestAgentImageResolvesARelativePathInTheSessionsWorkingDir(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	content := pngBytes(t)
	writeFile(t, filepath.Join(dir, "docs", "shot.png"), content)
	server := New(nil, &imageAgents{sessions: map[string]*store.AgentSession{"task-1": {ID: 1, TaskID: "task-1", WorkingDir: dir}}}, nil, ":0")

	response := getAgentImage(t, server, "task-1", "docs/shot.png")

	if response.Code != http.StatusOK || len(response.Body.Bytes()) != len(content) {
		t.Fatalf("status=%d, %d bytes: %s", response.Code, response.Body.Len(), response.Body.String())
	}
}

// The macOS layout is not the Linux one: /tmp is the host's, read-only,
// and TMPDIR names the execution's folder directly.
func TestSandboxTmpPath(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		goos, path string
		remainder  string
		isTmp      bool
		darwin     bool
	}{
		"linux /tmp":        {"linux", "/tmp/shot.png", "shot.png", true, false},
		"linux /tmp itself": {"linux", "/tmp", "", true, false},
		"linux workspace":   {"linux", "/repo/shot.png", "", false, false},
		"darwin /tmp":       {"darwin", "/tmp/shot.png", "shot.png", true, true},
		"darwin /private":   {"darwin", "/private/tmp/shot.png", "shot.png", true, true},
		"darwin TMPDIR":     {"darwin", "/Users/me/sandbox/ex-1/tmp/shot.png", "", false, false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			remainder, isTmp, darwin := sandboxTmpPath(tc.goos, tc.path)
			if remainder != tc.remainder || isTmp != tc.isTmp || darwin != tc.darwin {
				t.Errorf("sandboxTmpPath(%q, %q) = %q, %v, %v; want %q, %v, %v", tc.goos, tc.path, remainder, isTmp, darwin, tc.remainder, tc.isTmp, tc.darwin)
			}
		})
	}
}

// A call ID recorded for several executions names no one of them: the
// preview is unavailable, not the current session's file at that path.
func TestAgentImageRefusesAnAmbiguousCallBinding(t *testing.T) {
	t.Parallel()
	scratch := t.TempDir()
	writeFile(t, filepath.Join(scratch, "ex-2", "tmp", "shot.png"), pngBytes(t))
	agents := &imageAgents{
		sessions: map[string]*store.AgentSession{"task-1": sandboxSession(1, "task-1", "ex-2")},
		calls:    map[string]imageCallBinding{"c-dup": {ambiguous: true}},
	}
	server := New(nil, agents, nil, ":0")
	server.SetSandboxScratchRoot(scratch)

	if response := getAgentImageWithCall(t, server, "task-1", "/tmp/shot.png", "c-dup"); response.Code != http.StatusNotFound {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
}

// Pasted images are stored under the host's temporary directory and
// mounted at the same path over a sandbox's /tmp: a sandboxed session
// still previews them from the host file.
func TestAgentImageServesAPastedImageForASandboxedSession(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	content := pngBytes(t)
	dir := filepath.Join(tmp, fmt.Sprintf("legato-%d", os.Getuid()), "pasted-images", "task-1")
	writeFile(t, filepath.Join(dir, "pasted-1.png"), content)
	server := New(nil, &imageAgents{sessions: map[string]*store.AgentSession{"task-1": sandboxSession(1, "task-1", "ex-1")}}, nil, ":0")
	server.SetSandboxScratchRoot(t.TempDir())

	response := getAgentImage(t, server, "task-1", filepath.Join(dir, "pasted-1.png"))

	if response.Code != http.StatusOK || len(response.Body.Bytes()) != len(content) {
		t.Fatalf("status=%d, %d bytes: %s", response.Code, response.Body.Len(), response.Body.String())
	}
}
