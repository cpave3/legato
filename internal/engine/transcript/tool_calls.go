package transcript

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"time"

	"github.com/cpave3/legato/internal/leaf/regularfile"
)

// ToolCall is one tool call of a Claude Code session, as its transcript
// records it: the assistant's tool_use block, and the tool_result a later
// user line answers it with (LEG-907).
type ToolCall struct {
	// ID is the tool_use block's ID, the call ID the session's bridge
	// reports for the same call.
	ID string
	// Name is the tool's name as Claude Code gave it; Input its arguments.
	Name  string
	Input json.RawMessage
	// Subagent is the sub-agent whose transcript holds the call (its
	// agentId), "" for the session's own.
	Subagent  string
	StartedAt time.Time
	// Answered says a result was read: EndedAt is when, and Failed whether
	// it was an error. An unanswered call has neither.
	Answered bool
	Failed   bool
	EndedAt  time.Time
}

// ToolCallRead is what reading a transcript's tool calls found.
type ToolCallRead struct {
	// Calls are in the order they were made, each once.
	Calls []ToolCall
	// Unreadable counts the whole lines that could not be read (not JSON,
	// or longer than a line may be). A last line still being written is
	// not one: it is left for a later read.
	Unreadable int
}

type toolCallLine struct {
	Type        string    `json:"type"`
	Timestamp   time.Time `json:"timestamp"`
	IsSidechain bool      `json:"isSidechain"`
	AgentID     string    `json:"agentId"`
	Message     struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

type toolCallBlock struct {
	Type      string          `json:"type"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	IsError   bool            `json:"is_error"`
}

// ReadToolCalls reads every tool call of a Claude Code transcript (a
// session's file or a sub-agent's), read only, the whole file. A block
// written twice is read once; the first result of a call answers it.
// ErrNotFound when the file is not there.
func ReadToolCalls(path string) (ToolCallRead, error) {
	f, err := regularfile.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return ToolCallRead{}, ErrNotFound
	}
	if err != nil {
		return ToolCallRead{}, err
	}
	defer f.Close()
	var read ToolCallRead
	index := map[string]int{}
	reader := bufio.NewReaderSize(f, 256<<10)
	for {
		line, size, err := readUsageLine(reader)
		if errors.Is(err, io.EOF) {
			break // what is left is half a line
		}
		if err != nil {
			return ToolCallRead{}, err
		}
		if line == nil && size > maxUsageLine {
			read.Unreadable++
			continue
		}
		if !bytes.Contains(line, []byte(`"tool_use"`)) && !bytes.Contains(line, []byte(`"tool_result"`)) {
			if len(bytes.TrimSpace(line)) > 0 && !json.Valid(line) {
				read.Unreadable++
			}
			continue
		}
		var l toolCallLine
		if json.Unmarshal(line, &l) != nil {
			read.Unreadable++
			continue
		}
		var blocks []toolCallBlock
		if json.Unmarshal(l.Message.Content, &blocks) != nil {
			continue // a prompt's text, which holds no call
		}
		subagent := ""
		if l.IsSidechain {
			subagent = l.AgentID
		}
		for _, block := range blocks {
			switch {
			case l.Type == "assistant" && block.Type == "tool_use" && block.ID != "":
				if _, seen := index[block.ID]; seen {
					continue
				}
				index[block.ID] = len(read.Calls)
				read.Calls = append(read.Calls, ToolCall{ID: block.ID, Name: block.Name, Input: block.Input, Subagent: subagent, StartedAt: l.Timestamp.UTC()})
			case l.Type == "user" && block.Type == "tool_result" && block.ToolUseID != "":
				i, seen := index[block.ToolUseID]
				if !seen || read.Calls[i].Answered {
					continue
				}
				read.Calls[i].Answered, read.Calls[i].Failed, read.Calls[i].EndedAt = true, block.IsError, l.Timestamp.UTC()
			}
		}
	}
	return read, nil
}
