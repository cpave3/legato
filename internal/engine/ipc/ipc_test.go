package ipc_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/ipc"
)

func TestBroadcastContextCancelsStalledSocketWrite(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", shortSocketDir(t))
	if err := os.MkdirAll(ipc.SocketDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("unix", filepath.Join(ipc.SocketDir(), "stalled.sock"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	accepted := make(chan net.Conn, 1)
	go func() {
		conn, err := listener.Accept()
		if err == nil {
			accepted <- conn
		}
	}()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	done := make(chan struct{})
	go func() {
		ipc.BroadcastContext(ctx, ipc.Message{Content: strings.Repeat("x", 4<<20)})
		close(done)
	}()
	select {
	case conn := <-accepted:
		t.Cleanup(func() { _ = conn.Close() })
	case <-time.After(time.Second):
		t.Fatal("broadcast did not reach isolated socket")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("cancel did not release stalled broadcast")
	}
}

func TestSocketDir_UsesXDGRuntimeDir(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", "/run/user/1000")

	got := ipc.SocketDir()

	if got != "/run/user/1000/legato" {
		t.Errorf("SocketDir() = %q, want %q", got, "/run/user/1000/legato")
	}
}

func TestSocketDir_FallsBackToTmp(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", "")

	got := ipc.SocketDir()

	want := "/tmp/legato-" + itoa(os.Getuid())
	if got != want {
		t.Errorf("SocketDir() = %q, want %q", got, want)
	}
}

func TestSocketPath_IncludesPID(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", "/run/user/1000")

	got := ipc.SocketPath()

	pid := itoa(os.Getpid())
	want := "/run/user/1000/legato/legato-" + pid + ".sock"
	if got != want {
		t.Errorf("SocketPath() = %q, want %q", got, want)
	}
}

func TestServerReceivesClientMessage(t *testing.T) {
	sockPath := shortSocketPath(t)

	received := make(chan ipc.Message, 1)
	srv := newIPCServer(t, sockPath, func(msg ipc.Message) {
		received <- msg
	})
	defer srv.Close()

	msg := ipc.Message{Type: "task_update", TaskID: "abc123", Status: "done"}
	if err := ipc.Send(sockPath, msg); err != nil {
		t.Fatalf("Send: %v", err)
	}

	select {
	case got := <-received:
		if got.Type != "task_update" || got.TaskID != "abc123" || got.Status != "done" {
			t.Errorf("received %+v, want %+v", got, msg)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for message")
	}
}

func TestServerCleansUpStaleSocket(t *testing.T) {
	sockPath := shortSocketPath(t)

	// Create a stale socket file (no one listening).
	if err := os.WriteFile(sockPath, []byte{}, 0o600); err != nil {
		t.Fatalf("creating stale file: %v", err)
	}

	received := make(chan ipc.Message, 1)
	srv := newIPCServer(t, sockPath, func(msg ipc.Message) {
		received <- msg
	})
	defer srv.Close()

	// Prove it works by doing a round-trip.
	msg := ipc.Message{Type: "task_note", TaskID: "def456", Content: "hello"}
	if err := ipc.Send(sockPath, msg); err != nil {
		t.Fatalf("Send: %v", err)
	}

	select {
	case got := <-received:
		if got.TaskID != "def456" || got.Content != "hello" {
			t.Errorf("received %+v, want %+v", got, msg)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for message")
	}
}

func TestConcurrentConnections(t *testing.T) {
	sockPath := shortSocketPath(t)

	var mu sync.Mutex
	var received []ipc.Message
	srv := newIPCServer(t, sockPath, func(msg ipc.Message) {
		mu.Lock()
		received = append(received, msg)
		mu.Unlock()
	})
	defer srv.Close()

	const n = 10
	var wg sync.WaitGroup
	wg.Add(n)
	for i := 0; i < n; i++ {
		go func(i int) {
			defer wg.Done()
			msg := ipc.Message{Type: "task_update", TaskID: itoa(i), Status: "done"}
			if err := ipc.Send(sockPath, msg); err != nil {
				t.Errorf("Send(%d): %v", i, err)
			}
		}(i)
	}
	wg.Wait()

	// Give the server a moment to process all messages.
	time.Sleep(100 * time.Millisecond)

	mu.Lock()
	defer mu.Unlock()
	if len(received) != n {
		t.Errorf("received %d messages, want %d", len(received), n)
	}
}

func TestServerIgnoresMalformedMessages(t *testing.T) {
	sockPath := shortSocketPath(t)

	received := make(chan ipc.Message, 2)
	srv := newIPCServer(t, sockPath, func(msg ipc.Message) {
		received <- msg
	})
	defer srv.Close()

	// Send garbage followed by a valid message over raw socket.
	conn, err := net.Dial("unix", sockPath)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	conn.Write([]byte("not json\n"))
	conn.Write([]byte(`{"type":"task_update","task_id":"ok"}` + "\n"))
	conn.Close()

	select {
	case got := <-received:
		if got.TaskID != "ok" {
			t.Errorf("got TaskID=%q, want %q", got.TaskID, "ok")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out — server may have crashed on malformed input")
	}
}

func TestSendReturnsNilWhenNoSocket(t *testing.T) {
	sockPath := filepath.Join(shortSocketDir(t), "nonexistent.sock")

	err := ipc.Send(sockPath, ipc.Message{Type: "task_update", TaskID: "x"})

	if err != nil {
		t.Errorf("Send to missing socket returned error: %v", err)
	}
}

func itoa(i int) string {
	return fmt.Sprintf("%d", i)
}

func shortSocketPath(t *testing.T) string {
	t.Helper()
	return filepath.Join(shortSocketDir(t), "legato.sock")
}

func shortSocketDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "legato-ipc-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

func newIPCServer(t *testing.T, path string, callback func(ipc.Message)) *ipc.Server {
	t.Helper()
	server, err := ipc.NewServer(path, callback)
	if errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EACCES) {
		t.Skipf("Unix sockets unavailable in restricted test environment: %v", err)
	}
	if err != nil {
		t.Fatal(err)
	}
	return server
}

// Listening names the processes whose Legato socket accepts a connection
// now: a stale socket left by one that died, and a socket of another name
// (a request's reply socket), are not among them.
func TestListeningNamesTheProcessesWhoseSocketAccepts(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", shortSocketDir(t))
	dir := ipc.SocketDir()
	srv := newIPCServer(t, filepath.Join(dir, "legato-4242.sock"), func(ipc.Message) {})
	reply := newIPCServer(t, filepath.Join(dir, "reply-77.sock"), func(ipc.Message) {})
	defer reply.Close()
	if err := os.WriteFile(filepath.Join(dir, "legato-4343.sock"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	if got := ipc.Listening(); len(got) != 1 || got[0] != 4242 {
		t.Fatalf("Listening() = %v, want [4242]", got)
	}
	srv.Close()
	if got := ipc.Listening(); len(got) != 0 {
		t.Fatalf("after Close, Listening() = %v, want none", got)
	}
}

// A socket that does not read a message keeps it from none after it.
func TestBroadcastEachGoesOnPastAStalledSocket(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", shortSocketDir(t))
	if err := os.MkdirAll(ipc.SocketDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	listen := func(name string) net.Listener {
		l, err := net.Listen("unix", filepath.Join(ipc.SocketDir(), name))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = l.Close() })
		return l
	}
	listen("a.sock") // never accepts, and the message fills its buffer
	reads := listen("b.sock")
	done := make(chan struct{})
	go func() {
		ipc.BroadcastEach(context.Background(), 100*time.Millisecond, ipc.Message{Content: strings.Repeat("x", 4<<20)})
		close(done)
	}()
	conn, err := reads.Accept()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if n, err := conn.Read(make([]byte, 64)); err != nil || n == 0 {
		t.Errorf("the second socket read %d, %v", n, err)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the broadcast waits for a socket that does not read")
	}
}
