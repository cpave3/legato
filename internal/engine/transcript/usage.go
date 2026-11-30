package transcript

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/leaf/regularfile"
)

// Request is one model request of a Claude Code session, as its transcript
// records it.
type Request struct {
	// ID is the API's message ID, or a compaction's own: the same in every
	// file the request is copied to (a forked session).
	ID    string
	Model string
	At    time.Time
	// InputTokens are those neither read from the prompt cache nor written
	// to it. CacheWrite1hTokens is the part of CacheWriteTokens kept an
	// hour, which costs more.
	InputTokens        int64
	OutputTokens       int64
	CacheReadTokens    int64
	CacheWriteTokens   int64
	CacheWrite1hTokens int64
	// Fast says it ran in the model's fast mode.
	Fast     bool
	Subagent bool
	// Compaction is the request that summarized the conversation. Claude
	// Code records no usage for it, so its tokens are Estimated from the
	// context's size before and after.
	Compaction bool
	Estimated  bool
}

// Total is every token of a request.
func (r Request) Total() int64 {
	return r.InputTokens + r.OutputTokens + r.CacheReadTokens + r.CacheWriteTokens
}

// UsageMark is how far a transcript's usage was read, and what reading on
// needs of the part before.
type UsageMark struct {
	Offset int64     `json:"-"`
	Model  string    `json:"model,omitempty"`
	LastAt time.Time `json:"last_at,omitzero"`
	// LongCache says the last request wrote the hour-long cache.
	LongCache bool `json:"long_cache,omitempty"`
}

// maxUsageLine bounds one line of a transcript: a longer one is passed over.
const maxUsageLine = 16 << 20

type usageLine struct {
	Type        string    `json:"type"`
	Subtype     string    `json:"subtype"`
	UUID        string    `json:"uuid"`
	RequestID   string    `json:"requestId"`
	IsSidechain bool      `json:"isSidechain"`
	Timestamp   time.Time `json:"timestamp"`
	Message     struct {
		ID    string `json:"id"`
		Model string `json:"model"`
		Usage *struct {
			Input         int64  `json:"input_tokens"`
			Output        int64  `json:"output_tokens"`
			CacheRead     int64  `json:"cache_read_input_tokens"`
			CacheCreation int64  `json:"cache_creation_input_tokens"`
			Speed         string `json:"speed"`
			Creation      struct {
				Hour int64 `json:"ephemeral_1h_input_tokens"`
			} `json:"cache_creation"`
		} `json:"usage"`
	} `json:"message"`
	Compact struct {
		Pre  int64 `json:"preTokens"`
		Post int64 `json:"postTokens"`
	} `json:"compactMetadata"`
}

// ReadUsage reads the model requests of a Claude Code transcript from a mark
// on, at most limit bytes of it (0 for all), and the mark to read on from.
// A last line still being written is left for the next read. A transcript
// shorter than the mark was written anew and is read from its start.
//
// A request is written as a line per content block, all with its message ID
// and usage; a line written before the answer ended may have less output.
// Each request is returned once, with the largest usage this read saw: the
// caller keeps the larger when a later read returns it again.
func ReadUsage(path string, from UsageMark, limit int64) ([]Request, UsageMark, error) {
	f, from, err := openUsage(path, from)
	if err != nil || f == nil {
		return nil, from, err
	}
	defer f.Close()
	mark := from
	var found requestSet
	reader := bufio.NewReaderSize(f, 256<<10)
	for limit <= 0 || mark.Offset-from.Offset < limit {
		line, size, err := readUsageLine(reader)
		if errors.Is(err, io.EOF) {
			break // what is left is half a line
		}
		if err != nil {
			return nil, from, err
		}
		mark.Offset += size
		if request, ok := mark.read(line); ok {
			found.add(request)
		}
	}
	return found.requests, mark, nil
}

// openUsage opens a transcript where a mark left it, or at its start when it
// is shorter; nil when there is nothing more to read.
func openUsage(path string, from UsageMark) (*os.File, UsageMark, error) {
	f, err := regularfile.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, from, ErrNotFound
	}
	if err != nil {
		return nil, from, err
	}
	info, err := f.Stat()
	if err == nil && info.Size() < from.Offset {
		from = UsageMark{}
	}
	if err == nil && info.Size() > from.Offset {
		if _, err = f.Seek(from.Offset, io.SeekStart); err == nil {
			return f, from, nil
		}
	}
	f.Close()
	return nil, from, err
}

// requestSet is requests by ID, each with the largest usage seen.
type requestSet struct {
	requests []Request
	index    map[string]int
}

func (s *requestSet) add(request Request) {
	if i, seen := s.index[request.ID]; seen {
		if request.Total() > s.requests[i].Total() {
			s.requests[i] = request
		}
		return
	}
	if s.index == nil {
		s.index = map[string]int{}
	}
	s.index[request.ID] = len(s.requests)
	s.requests = append(s.requests, request)
}

// readUsageLine reads one whole line and how long it was; io.EOF when the
// rest is not a whole line. A line past maxUsageLine is read but not
// returned.
func readUsageLine(r *bufio.Reader) ([]byte, int64, error) {
	var line []byte
	var size int64
	for {
		part, err := r.ReadSlice('\n')
		size += int64(len(part))
		if size <= maxUsageLine {
			line = append(line, part...)
		} else {
			line = nil
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		return line, size, err
	}
}

// read is a line's request, false when it has none. Most lines are told
// apart before they are parsed.
func (m *UsageMark) read(line []byte) (Request, bool) {
	assistant := bytes.Contains(line, []byte(`"assistant"`)) && bytes.Contains(line, []byte(`"usage"`))
	if !assistant && !bytes.Contains(line, []byte(`"compact_boundary"`)) {
		return Request{}, false
	}
	var l usageLine
	if json.Unmarshal(line, &l) != nil || l.Timestamp.IsZero() {
		return Request{}, false
	}
	if l.Type == "system" && l.Subtype == "compact_boundary" {
		return m.compaction(l)
	}
	return m.answer(l)
}

// answer is an assistant line's request. Claude Code writes an answer of its
// own (an API error) as a model named <synthetic>, which is none.
func (m *UsageMark) answer(l usageLine) (Request, bool) {
	u, id := l.Message.Usage, cmp.Or(l.Message.ID, l.RequestID, l.UUID)
	if l.Type != "assistant" || u == nil || id == "" || l.Message.Model == "" || strings.HasPrefix(l.Message.Model, "<") {
		return Request{}, false
	}
	m.Model, m.LastAt, m.LongCache = l.Message.Model, l.Timestamp, u.Creation.Hour > 0 || (m.LongCache && u.CacheCreation == 0)
	return Request{
		ID: id, Model: l.Message.Model, At: l.Timestamp.UTC(), InputTokens: u.Input, OutputTokens: u.Output, CacheReadTokens: u.CacheRead,
		CacheWriteTokens: u.CacheCreation, CacheWrite1hTokens: min(u.Creation.Hour, u.CacheCreation), Fast: u.Speed == "fast", Subagent: l.IsSidechain,
	}, true
}

// compaction estimates a compaction's request: it read the context as it
// was and wrote the one after it (which keeps a few of the newest messages,
// so this is at most what it wrote). Its prompt came from the prompt cache
// when the session's last request is within the cache's life.
func (m *UsageMark) compaction(l usageLine) (Request, bool) {
	if l.UUID == "" || l.Compact.Pre <= 0 {
		return Request{}, false
	}
	r := Request{ID: "compact:" + l.UUID, Model: m.Model, At: l.Timestamp.UTC(), OutputTokens: l.Compact.Post, Subagent: l.IsSidechain, Compaction: true, Estimated: true}
	life := 5 * time.Minute
	if m.LongCache {
		life = time.Hour
	}
	if !m.LastAt.IsZero() && l.Timestamp.Sub(m.LastAt) <= life {
		r.CacheReadTokens = l.Compact.Pre
	} else {
		r.InputTokens = l.Compact.Pre
	}
	return r, true
}

// SubagentFiles lists the transcripts of a Claude Code session's subagents,
// at any depth under the folder beside its own.
func SubagentFiles(sessionPath string) []string {
	var files []string
	root := filepath.Join(strings.TrimSuffix(sessionPath, ".jsonl"), "subagents")
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() && strings.HasPrefix(d.Name(), "agent-") && strings.HasSuffix(d.Name(), ".jsonl") {
			files = append(files, path)
		}
		return nil
	})
	return files
}
