package acpbridge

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

// message is one JSON-RPC 2.0 message of ACP: a request (id and method), a
// notification (method alone) or an answer (id with result or error).
type message struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

// RPCError is an error an ACP agent answered a request with.
type RPCError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *RPCError) Error() string {
	return fmt.Sprintf("ACP agent: %s (code %d)", e.Message, e.Code)
}

// The JSON-RPC and ACP error codes the bridge acts on.
const (
	codeMethodNotFound = -32601
	// CodeAuthRequired is ACP's "authentication required".
	CodeAuthRequired = -32000
	// CodeNotFound is ACP's "resource not found", such as an unknown session.
	CodeNotFound = -32002
)

// IsCode reports whether err is an agent's answer with the given code.
func IsCode(err error, code int) bool {
	var rpc *RPCError
	return errors.As(err, &rpc) && rpc.Code == code
}

// lineLimit bounds one message from the agent. A diff of a big file or a
// replayed history arrives on one line; a longer line is skipped, not fatal.
const lineLimit = 16 << 20

// errClosed is a call made, or still waiting, when the agent's output ended.
var errClosed = errors.New("the ACP agent's connection is closed")

// conn is the bridge's side of one ACP connection: the agent's stdin and
// stdout, one JSON message per line.
type conn struct {
	w       io.Writer
	writeMu sync.Mutex

	mu      sync.Mutex
	next    int64
	waiting map[string]chan message
	done    chan struct{}
	doneErr error
}

func newConn(w io.Writer) *conn {
	return &conn{w: w, waiting: map[string]chan message{}, done: make(chan struct{})}
}

func (c *conn) write(m message) error {
	m.JSONRPC = "2.0"
	data, err := json.Marshal(m)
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

// call makes a request and waits for its answer. It must not be made from
// the goroutine that reads the connection, which is what delivers answers.
func (c *conn) call(ctx context.Context, method string, params, result any) error {
	encoded, err := json.Marshal(params)
	if err != nil {
		return err
	}
	c.mu.Lock()
	select {
	case <-c.done:
		c.mu.Unlock()
		return errClosed
	default:
	}
	c.next++
	id := strconv.FormatInt(c.next, 10)
	answer := make(chan message, 1)
	c.waiting[id] = answer
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.waiting, id)
		c.mu.Unlock()
	}()
	if err := c.write(message{ID: json.RawMessage(id), Method: method, Params: encoded}); err != nil {
		return fmt.Errorf("sending %s: %w", method, err)
	}
	select {
	case got := <-answer:
		if got.Error != nil {
			return got.Error
		}
		if result != nil && len(got.Result) > 0 && string(got.Result) != "null" {
			if err := json.Unmarshal(got.Result, result); err != nil {
				return fmt.Errorf("reading the answer to %s: %w", method, err)
			}
		}
		return nil
	case <-c.done:
		return errClosed
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (c *conn) notify(method string, params any) error {
	encoded, err := json.Marshal(params)
	if err != nil {
		return err
	}
	return c.write(message{Method: method, Params: encoded})
}

// respond answers a request the agent made of the bridge.
func (c *conn) respond(id json.RawMessage, result any) error {
	encoded, err := json.Marshal(result)
	if err != nil {
		return err
	}
	return c.write(message{ID: id, Result: encoded})
}

func (c *conn) respondError(id json.RawMessage, code int, text string) error {
	return c.write(message{ID: id, Error: &RPCError{Code: code, Message: text}})
}

// serve reads the agent's output until it ends, handing requests and
// notifications to handle in the order they came and answers to the calls
// waiting for them. Lines that are not JSON-RPC are skipped: an agent may
// print to stdout by mistake.
func (c *conn) serve(r io.Reader, handle func(message)) error {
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
		var m message
		if json.Unmarshal(line, &m) != nil {
			continue
		}
		if m.Method == "" {
			if len(m.ID) == 0 {
				continue
			}
			c.mu.Lock()
			answer := c.waiting[normalID(m.ID)]
			c.mu.Unlock()
			if answer != nil {
				answer <- m
			}
			continue
		}
		handle(m)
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

// normalID is the key a call waits under: ids the bridge makes are numbers,
// which an agent may echo back as strings.
func normalID(id json.RawMessage) string {
	var text string
	if json.Unmarshal(id, &text) == nil {
		return text
	}
	return string(id)
}

// readLine reads one line of at most lineLimit bytes. A longer line is read
// to its end and dropped: it comes back empty.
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
