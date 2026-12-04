package ipc

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Message is the IPC protocol unit between CLI clients and the TUI server.
type Message struct {
	Type           string `json:"type"`
	TaskID         string `json:"task_id"`
	Status         string `json:"status,omitempty"`
	Content        string `json:"content,omitempty"`
	ReplySocket    string `json:"reply_socket,omitempty"`     // for request/reply requests, the requester's listening socket
	Notes          string `json:"notes,omitempty"`            // free-form supplementary text (e.g. plan rejection notes)
	PlanPath       string `json:"plan_path,omitempty"`        // canonical path to the plan file (plan_proposed)
	Mode           string `json:"mode,omitempty"`             // e.g. "extension" for plan-proposed messages
	TourID         string `json:"tour_id,omitempty"`          // review tour identity for review_changed
	StepID         string `json:"step_id,omitempty"`          // review step identity for review_changed
	Kind           string `json:"kind,omitempty"`             // mutation kind for review_changed/plan_changed
	PlanID         string `json:"plan_id,omitempty"`          // durable plan identity for plan_changed
	DesignID       string `json:"design_id,omitempty"`        // design identity for design_changed
	RevisionID     string `json:"revision_id,omitempty"`      // plan revision identity for plan_changed
	WorkflowRunID  string `json:"workflow_run_id,omitempty"`  // workflow identity for workflow_changed
	WorkflowStepID string `json:"workflow_step_id,omitempty"` // workflow step identity for workflow_changed
	ItemID         string `json:"item_id,omitempty"`          // agent UI item identity for agent_ui_changed
	Placement      string `json:"placement,omitempty"`        // where the item is drawn, for agent_ui_changed
	Revision       int    `json:"revision,omitempty"`         // item revision for agent_ui_changed
	PID            int    `json:"pid,omitempty"`              // the sender, which does not act on its own broadcast again
	Schema         int    `json:"schema,omitempty"`           // the sender's newest schema revision, for upgrade_exit
}

// SocketDir returns the directory for Legato IPC sockets.
// Uses $XDG_RUNTIME_DIR/legato/, falling back to /tmp/legato-<uid>/.
func SocketDir() string {
	if dir := os.Getenv("XDG_RUNTIME_DIR"); dir != "" {
		return filepath.Join(dir, "legato")
	}
	return fmt.Sprintf("/tmp/legato-%d", os.Getuid())
}

// SocketPath returns a unique socket path for this process.
func SocketPath() string {
	return filepath.Join(SocketDir(), fmt.Sprintf("legato-%d.sock", os.Getpid()))
}

// Server listens on a Unix domain socket for IPC messages.
type Server struct {
	listener   net.Listener
	callback   func(Message)
	socketPath string
	wg         sync.WaitGroup
	done       chan struct{}
}

// NewServer creates and starts an IPC server on the given socket path.
// The callback is invoked for each valid message received.
// Stale socket files are cleaned up automatically.
func NewServer(socketPath string, callback func(Message)) (*Server, error) {
	// Clean up stale socket if present.
	if _, err := os.Stat(socketPath); err == nil {
		conn, dialErr := net.Dial("unix", socketPath)
		if dialErr != nil {
			// No one listening — stale file.
			os.Remove(socketPath)
		} else {
			conn.Close()
			return nil, fmt.Errorf("another instance is already listening on %s", socketPath)
		}
	}

	if err := os.MkdirAll(filepath.Dir(socketPath), 0o700); err != nil {
		return nil, fmt.Errorf("creating socket directory: %w", err)
	}

	ln, err := net.Listen("unix", socketPath)
	if err != nil {
		return nil, fmt.Errorf("listening on %s: %w", socketPath, err)
	}

	s := &Server{
		listener:   ln,
		callback:   callback,
		socketPath: socketPath,
		done:       make(chan struct{}),
	}

	s.wg.Add(1)
	go s.accept()

	return s, nil
}

func (s *Server) accept() {
	defer s.wg.Done()
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			select {
			case <-s.done:
				return
			default:
				continue
			}
		}
		s.wg.Add(1)
		go s.handle(conn)
	}
}

func (s *Server) handle(conn net.Conn) {
	defer s.wg.Done()
	defer conn.Close()

	scanner := bufio.NewScanner(conn)
	for scanner.Scan() {
		var msg Message
		if err := json.Unmarshal(scanner.Bytes(), &msg); err != nil {
			continue // skip malformed messages
		}
		s.callback(msg)
	}
}

// Close stops the server and removes the socket file.
func (s *Server) Close() error {
	close(s.done)
	err := s.listener.Close()
	s.wg.Wait()
	os.Remove(s.socketPath)
	return err
}

// Send connects to a single IPC socket, sends a message, and disconnects.
// Returns nil silently if the socket doesn't exist or the connection is refused.
func Send(socketPath string, msg Message) error {
	return sendContext(context.Background(), socketPath, msg)
}

func sendContext(ctx context.Context, socketPath string, msg Message) error {
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", socketPath)
	// codeeval-ignore lost-errors/error-to-success: documented above: a socket with no listener is a Legato that has gone, and a message to it is dropped
	if err != nil {
		return nil
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()

	data, err := json.Marshal(msg)
	if err != nil {
		return fmt.Errorf("marshalling message: %w", err)
	}
	data = append(data, '\n')

	_, err = conn.Write(data)
	return err
}

// Listening returns the PIDs of the processes whose Legato socket in
// SocketDir (legato-<pid>.sock, SocketPath) accepts a connection now. A
// socket left by a process that died, or of another name, is not counted.
// It connects and closes, sending nothing.
func Listening() []int {
	dir := SocketDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var pids []int
	for _, e := range entries {
		var pid int
		if e.IsDir() || filepath.Ext(e.Name()) != ".sock" {
			continue
		}
		if _, err := fmt.Sscanf(e.Name(), "legato-%d.sock", &pid); err != nil || pid <= 0 || e.Name() != fmt.Sprintf("legato-%d.sock", pid) {
			continue
		}
		conn, err := net.DialTimeout("unix", filepath.Join(dir, e.Name()), time.Second)
		if err != nil {
			continue
		}
		conn.Close()
		pids = append(pids, pid)
	}
	return pids
}

// Broadcast sends a message to all Legato IPC sockets in the socket directory.
// Best-effort: silently skips sockets that can't be reached.
func Broadcast(msg Message) {
	BroadcastContext(context.Background(), msg)
}

// BroadcastContext is a best-effort broadcast whose dials and writes stop
// when ctx is cancelled, including when a peer accepts but does not read.
func BroadcastContext(ctx context.Context, msg Message) {
	dir := SocketDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if ctx.Err() != nil {
			return
		}
		if e.IsDir() || filepath.Ext(e.Name()) != ".sock" {
			continue
		}
		sendContext(ctx, filepath.Join(dir, e.Name()), msg)
	}
}

// BroadcastEach is a best-effort broadcast that waits for each socket no
// longer than wait, so that one which does not read keeps it from no other.
func BroadcastEach(ctx context.Context, wait time.Duration, msg Message) {
	dir := SocketDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".sock" || ctx.Err() != nil {
			continue
		}
		each, cancel := context.WithTimeout(ctx, wait)
		_ = sendContext(each, filepath.Join(dir, e.Name()), msg)
		cancel()
	}
}

// BroadcastRequest sends a message that requires a reply. It opens a temporary
// listening socket, sets msg.ReplySocket to that path, broadcasts to all running
// instances, and waits up to `timeout` for a reply matching `replyType`. Returns
// the first matching reply or context.DeadlineExceeded if none arrives.
//
// Use this for request/reply patterns like plan approval, where the CLI needs
// to wait for a verdict from a TUI instance.
func BroadcastRequest(ctx context.Context, msg Message, replyType string, timeout time.Duration) (Message, error) {
	// Create a temp socket in the same directory as legato sockets so it
	// has the right permissions and cleanup conventions.
	dir := SocketDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Message{}, fmt.Errorf("create socket dir: %w", err)
	}
	socketPath := filepath.Join(dir, fmt.Sprintf("reply-%d-%d.sock", os.Getpid(), time.Now().UnixNano()))
	os.Remove(socketPath) // best-effort cleanup of any stale file

	replyCh := make(chan Message, 1)
	server, err := NewServer(socketPath, func(reply Message) {
		if reply.Type == replyType {
			select {
			case replyCh <- reply:
			default:
			}
		}
	})
	if err != nil {
		return Message{}, fmt.Errorf("listen on reply socket: %w", err)
	}
	defer server.Close()

	msg.ReplySocket = socketPath
	Broadcast(msg)

	// Honor both the explicit timeout and the caller's context.
	if timeout <= 0 {
		select {
		case reply := <-replyCh:
			return reply, nil
		case <-ctx.Done():
			return Message{}, ctx.Err()
		}
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case reply := <-replyCh:
		return reply, nil
	case <-timer.C:
		return Message{}, fmt.Errorf("ipc reply timeout after %s", timeout)
	case <-ctx.Done():
		return Message{}, ctx.Err()
	}
}
