package pibridge

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"sync"
)

// RPCError is a failure returned by Pi for an RPC command.
type RPCError struct {
	Command string
	Message string
}

func (e *RPCError) Error() string {
	if e.Command != "" {
		return fmt.Sprintf("pi %s: %s", e.Command, e.Message)
	}
	return "pi: " + e.Message
}

// rpcResponse is Pi's response envelope for a stdin command.
type rpcResponse struct {
	ID      string          `json:"id,omitempty"`
	Type    string          `json:"type"`
	Command string          `json:"command"`
	Success bool            `json:"success"`
	Data    json.RawMessage `json:"data,omitempty"`
	Error   string          `json:"error,omitempty"`
}

// lineLimit bounds one JSONL record read from Pi stdout. Large tool results
// or resumed conversation histories arrive on one line.
const lineLimit = 32 << 20

// errClosed is returned when a call is made or still waiting after Pi exits.
var errClosed = errors.New("pi RPC connection is closed")

// conn manages strict LF-delimited JSONL I/O with a `pi --mode rpc` child.
type conn struct {
	w       io.Writer
	writeMu sync.Mutex

	mu      sync.Mutex
	next    int64
	waiting map[string]chan rpcResponse
	done    chan struct{}
	doneErr error
}

func newConn(w io.Writer) *conn {
	return &conn{w: w, waiting: map[string]chan rpcResponse{}, done: make(chan struct{})}
}

func (c *conn) writeJSON(payload any) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	select {
	case <-c.done:
		return errClosed
	default:
	}
	_, err = c.w.Write(data)
	return err
}

// call sends a Pi RPC command with a fresh correlation ID and waits for its
// matching response record. Must not be called from the serve goroutine.
func (c *conn) call(ctx context.Context, command string, fields map[string]any, result any) error {
	c.mu.Lock()
	select {
	case <-c.done:
		c.mu.Unlock()
		return errClosed
	default:
	}
	c.next++
	id := "req-" + strconv.FormatInt(c.next, 10)
	answer := make(chan rpcResponse, 1)
	c.waiting[id] = answer
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.waiting, id)
		c.mu.Unlock()
	}()

	payload := map[string]any{"id": id, "type": command}
	for k, v := range fields {
		payload[k] = v
	}
	if err := c.writeJSON(payload); err != nil {
		return fmt.Errorf("sending %s: %w", command, err)
	}
	select {
	case resp := <-answer:
		if !resp.Success {
			msg := resp.Error
			if msg == "" {
				msg = "command failed"
			}
			return &RPCError{Command: command, Message: msg}
		}
		if result != nil && len(resp.Data) > 0 && string(resp.Data) != "null" {
			if err := json.Unmarshal(resp.Data, result); err != nil {
				return fmt.Errorf("decoding %s response: %w", command, err)
			}
		}
		return nil
	case <-c.done:
		return errClosed
	case <-ctx.Done():
		return ctx.Err()
	}
}

// serve reads LF-delimited JSONL records from Pi stdout until EOF, routing
// command responses to waiting callers and events/UI requests to handle.
func (c *conn) serve(r io.Reader, handle func(typ string, raw json.RawMessage)) error {
	reader := bufio.NewReaderSize(r, 64<<10)
	var err error
	for {
		var line []byte
		line, err = readLine(reader)
		if err != nil && len(line) == 0 {
			break
		}
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		var header struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(line, &header) != nil || header.Type == "" {
			continue
		}
		if header.Type == "response" {
			var resp rpcResponse
			if json.Unmarshal(line, &resp) != nil {
				continue
			}
			if resp.ID != "" {
				c.mu.Lock()
				ch := c.waiting[resp.ID]
				c.mu.Unlock()
				if ch != nil {
					ch <- resp
				}
			}
			continue
		}
		raw := make(json.RawMessage, len(line))
		copy(raw, line)
		handle(header.Type, raw)
	}
	if errors.Is(err, io.EOF) {
		err = nil
	}
	c.mu.Lock()
	c.doneErr = err
	close(c.done)
	c.mu.Unlock()
	return err
}

// readLine splits strictly on LF (\n), honoring Pi's JSONL framing rule
// (Unicode U+2028/U+2029 inside strings are never record boundaries).
func readLine(reader *bufio.Reader) ([]byte, error) {
	var line []byte
	tooLong := false
	for {
		chunk, err := reader.ReadSlice('\n')
		if !tooLong {
			if len(line)+len(chunk) > lineLimit {
				tooLong, line = true, nil
			} else {
				line = append(line, chunk...)
			}
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if tooLong {
			return []byte{}, err
		}
		return line, err
	}
}
