package service

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/cpave3/legato/internal/engine/gitrepo"
	"github.com/cpave3/legato/internal/engine/plugins"
	"github.com/cpave3/legato/internal/engine/store"
)

// A plugin's tools (LEG-1042) are offered to agents by Legato's MCP server,
// named plugin_<plugin>__<tool>. A store tool keeps the call's input as a
// record for the agent's task, with copies of the files it names from the
// agent's work tree; an action tool runs one of the plugin's actions, in its
// own sandbox, with the input as its arguments. Neither can do what a
// plugin's page could not already: a store tool writes only to the plugin's
// own records of the task. See docs/ai/plugins.md.

// What a plugin keeps for a task, and the bounds of a call.
const (
	PluginMaxRecords     = 500
	PluginMaxRecordBytes = 1 << 20
	// PluginMaxFileBytes is a file property's limit when it names none
	// (x-legato-file: true); one may name up to plugins.MaxFileBytes.
	PluginMaxFileBytes = plugins.DefaultFileBytes
	// PluginMaxFilesBytes is what a plugin keeps in files for a task, and
	// what one call copies; PluginMaxFilesBytesLarge for a plugin with a file
	// property over PluginMaxFileBytes (LEG-1045).
	PluginMaxFilesBytes      int64 = 100 << 20
	PluginMaxFilesBytesLarge int64 = 2 << 30
	PluginMaxFilesACall            = 50
	// PluginMaxToolOutput is what an action tool's answer keeps of its
	// stdout.
	PluginMaxToolOutput = 256 << 10
	// pluginRecordsPage is the most records one listing gives.
	pluginRecordsPage = 500
)

var (
	// ErrPluginTool is a tool name with no tool of a usable plugin.
	ErrPluginTool = errors.New("no such plugin tool, or its plugin is off")
	// ErrPluginInput is a tool's input that does not fit its schema.
	ErrPluginInput = plugins.ErrBadInput
	// ErrPluginFile is a file a call names that Legato will not copy.
	ErrPluginFile = errors.New("the plugin cannot keep this file")
	// ErrPluginStoreFull: the task already holds all a plugin may keep.
	ErrPluginStoreFull = errors.New("the plugin keeps all it may for this task")
)

// PluginCaller is the agent session that calls a plugin's tool.
type PluginCaller struct {
	TaskID      string
	ExecutionID string
}

// PluginTool is a tool of a plugin that is on, as agents are offered it.
type PluginTool struct {
	// Name is what agents call it: plugin_<plugin>__<tool>.
	Name        string
	Plugin      string
	Description string
	// InputSchema is its input_schema as JSON Schema.
	InputSchema json.RawMessage
	Store       bool
}

// Tools are the tools of every plugin that is on and usable. A plugin
// turned off is gone from the next listing, and its tools are refused at
// once.
func (s *PluginService) Tools(ctx context.Context) ([]PluginTool, error) {
	list, err := s.List(ctx)
	if err != nil {
		return nil, err
	}
	out := []PluginTool{}
	for _, p := range list {
		if p.Err != "" || !p.Enabled {
			continue
		}
		for _, t := range p.plugin.Tools {
			schema, err := json.Marshal(t.Input)
			if err != nil {
				return nil, err
			}
			out = append(out, PluginTool{Name: plugins.ToolName(p.Name, t.Name), Plugin: p.Name, Description: t.Description, InputSchema: schema, Store: t.Store})
		}
	}
	return out, nil
}

// PluginRecordView is a record as the page reads it.
type PluginRecordView struct {
	ID        string          `json:"id"`
	Tool      string          `json:"tool"`
	Input     json.RawMessage `json:"input"`
	CreatedAt string          `json:"created_at"`
	Agent     PluginAgent     `json:"agent"`
	Branch    string          `json:"branch,omitempty"`
	Head      string          `json:"head,omitempty"`
	// Truncated are the JSON pointers of the strings that were cut to
	// their maxLength.
	Truncated []string         `json:"truncated"`
	Files     []PluginFileView `json:"files"`
}

// PluginFileView is a file a record holds.
type PluginFileView struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Size      int64  `json:"size"`
	MediaType string `json:"media_type"`
}

// CallTool runs one call of a plugin's tool for an agent session. Its
// answer is what the agent reads; an error is too.
func (s *PluginService) CallTool(ctx context.Context, caller PluginCaller, name string, args json.RawMessage) (string, error) {
	pluginName, toolName, ok := plugins.SplitToolName(name)
	if !ok {
		return "", ErrPluginTool
	}
	p, err := s.usable(ctx, pluginName)
	if errors.Is(err, ErrPluginNotFound) {
		return "", ErrPluginTool
	}
	if err != nil {
		return "", err
	}
	tool, ok := p.plugin.Tool(toolName)
	if !ok {
		return "", ErrPluginTool
	}
	if len(args) > PluginMaxRecordBytes {
		return "", fmt.Errorf("%w: the input is larger than %d MiB", ErrPluginInput, PluginMaxRecordBytes>>20)
	}
	input, err := plugins.DecodeInput(args)
	if err != nil {
		return "", err
	}
	// Checked first with nothing copied, so a call that does not fit
	// copies nothing.
	if _, err := tool.Input.Check(input, plugins.KeepFileNames); err != nil {
		return "", err
	}
	execution, err := s.store.GetExecution(ctx, caller.ExecutionID)
	if err != nil {
		return "", fmt.Errorf("Legato cannot find this session's execution %s: %w", caller.ExecutionID, err)
	}
	if tool.Store {
		return s.storeCall(ctx, p.plugin, tool, caller, execution, input)
	}
	return s.actionCall(ctx, p, tool, caller, execution, input)
}

// storeCall keeps a store tool's call as a record of the agent's task.
func (s *PluginService) storeCall(ctx context.Context, p plugins.Plugin, tool plugins.Tool, caller PluginCaller, execution *store.Execution, input any) (string, error) {
	task := cmp.Or(execution.TaskID, caller.TaskID)
	workTree := workTreeOf(execution.WorkingDir)
	id, err := pluginID("rec")
	if err != nil {
		return "", err
	}
	limit := pluginFilesLimit(p)
	copier := &fileCopier{dir: s.files, workTree: workTree, limit: limit}
	defer copier.discard()
	checked, err := tool.Input.Check(input, copier.copy)
	if err != nil {
		return "", err
	}
	value, err := json.Marshal(checked.Value)
	if err != nil {
		return "", err
	}
	if checked.Truncated == nil {
		checked.Truncated = []string{}
	}
	truncated, err := json.Marshal(checked.Truncated)
	if err != nil {
		return "", err
	}
	branch, head, _ := gitrepo.HeadOf(cmp.Or(workTree, execution.WorkingDir))
	record := store.PluginRecord{ID: id, Plugin: p.Name, TaskID: task, Tool: tool.Name, Input: string(value), AgentID: caller.TaskID, ExecutionID: execution.ID,
		Branch: branch, Head: head, Truncated: string(truncated)}
	for i := range copier.files {
		copier.files[i].Plugin, copier.files[i].TaskID = p.Name, task
	}
	err = s.store.AddPluginRecord(ctx, record, copier.files, store.PluginRecordLimits{Records: PluginMaxRecords, FileBytes: limit})
	if errors.Is(err, store.ErrPluginStoreFull) {
		return "", fmt.Errorf("%w: at most %d records and %s of files for a task", ErrPluginStoreFull, PluginMaxRecords, sizeText(limit))
	}
	if err != nil {
		return "", err
	}
	copier.keep()
	if s.onRecords != nil {
		s.onRecords(caller.TaskID, p.Name)
	}
	answer := fmt.Sprintf("Kept as record %s. The operator can read it in Legato.", id)
	if len(checked.Truncated) > 0 {
		answer += fmt.Sprintf(" These were longer than the tool takes and were cut: %s.", strings.Join(checked.Truncated, ", "))
	}
	return answer, nil
}

// workTreeOf is the checkout holding dir, else dir itself; "" for none.
func workTreeOf(dir string) string {
	if dir == "" {
		return ""
	}
	if place, err := gitrepo.PlaceOf(dir); err == nil {
		return place.Checkout
	}
	return dir
}

// actionCall runs an action tool's action with the call's input.
func (s *PluginService) actionCall(ctx context.Context, p PluginListing, tool plugins.Tool, caller PluginCaller, execution *store.Execution, input any) (string, error) {
	if missing := p.missing(); len(missing) > 0 {
		return "", fmt.Errorf("%w: %s", ErrPluginRequires, strings.Join(missing, ", "))
	}
	if err := s.sandbox.available(); err != nil {
		return "", err
	}
	done, ok := s.running.start(p.Name + "\x00" + caller.TaskID)
	if !ok {
		return "", ErrPluginBusy
	}
	defer done()
	pluginContext, err := s.context(ctx, p.Name, caller.TaskID, ChangesFromBase)
	if err != nil {
		return "", err
	}
	// The calling session's own work tree, whichever slot it is in.
	if tree := workTreeOf(execution.WorkingDir); tree != "" {
		pluginContext.WorkTree = tree
	}
	if pluginContext.WorkTree == "" {
		return "", ErrPluginNoWorkTree
	}
	stdin, err := json.Marshal(pluginInput{Version: PluginContextVersion, Plugin: p.Name, Action: tool.Action, Tool: tool.Name, Args: input, Context: pluginContext})
	if err != nil {
		return "", err
	}
	run, err := s.runIn(ctx, pluginContext.WorkTree, p.plugin, tool.Action, stdin)
	switch {
	case err != nil:
		return "", err
	case run.TimedOut:
		return "", fmt.Errorf("the action %s did not end within its time limit", tool.Action)
	case run.ExitCode != 0:
		return "", fmt.Errorf("the action %s exited with %d: %s", tool.Action, run.ExitCode, tail(run.Stderr, 2048))
	}
	out := run.Stdout
	if len(out) > PluginMaxToolOutput {
		out = strings.ToValidUTF8(out[:PluginMaxToolOutput], "") + "\n[cut: the action wrote more than Legato passes on]"
	}
	return out, nil
}

func tail(text string, n int) string {
	text = strings.TrimSpace(text)
	if len(text) > n {
		text = "…" + strings.ToValidUTF8(text[len(text)-n:], "")
	}
	if text == "" {
		return "it wrote nothing to stderr"
	}
	return text
}

func pluginID(prefix string) (string, error) {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return prefix + "_" + hex.EncodeToString(b), nil
}

// pluginFilesLimit is what a plugin keeps in files for a task: more for one
// whose tools take files over the default limit, such as videos.
func pluginFilesLimit(p plugins.Plugin) int64 {
	if p.LargestFile() > PluginMaxFileBytes {
		return PluginMaxFilesBytesLarge
	}
	return PluginMaxFilesBytes
}

// sizeText says a size in MiB, or in bytes when it is not a whole MiB.
func sizeText(n int64) string {
	switch {
	case n >= 1<<30 && n%(1<<30) == 0:
		return fmt.Sprintf("%d GiB", n>>30)
	case n%(1<<20) == 0:
		return fmt.Sprintf("%d MiB", n>>20)
	}
	return fmt.Sprintf("%d bytes", n)
}

// fileCopier copies the files a call names out of the agent's work tree.
// A copy is discarded unless the record that holds it is kept.
type fileCopier struct {
	dir, workTree string
	// limit is what the call's files may come to in all.
	limit int64
	files []store.PluginFile
	kept  bool
	bytes int64
}

func (c *fileCopier) copy(path, name string, rule plugins.FileRule) (any, error) {
	switch {
	case c.dir == "":
		return nil, fmt.Errorf("%w: %s: Legato has nowhere to keep files here", ErrPluginFile, path)
	case c.workTree == "":
		return nil, fmt.Errorf("%w: %s: this session has no work tree to take files from", ErrPluginFile, path)
	case len(c.files) >= PluginMaxFilesACall:
		return nil, fmt.Errorf("%w: a call names at most %d files", ErrPluginFile, PluginMaxFilesACall)
	}
	id, err := pluginID("file")
	if err != nil {
		return nil, err
	}
	file, err := copyFromWorkTree(c.workTree, name, filepath.Join(c.dir, id), rule)
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %w", ErrPluginFile, path, err)
	}
	file.ID = id
	c.files = append(c.files, file)
	if c.bytes += file.Size; c.bytes > c.limit {
		return nil, fmt.Errorf("%w: the files of a call are more than %s", ErrPluginFile, sizeText(c.limit))
	}
	return id, nil
}

func (c *fileCopier) keep() { c.kept = true }

func (c *fileCopier) discard() {
	if c.kept {
		return
	}
	for _, f := range c.files {
		_ = os.Remove(filepath.Join(c.dir, f.ID))
	}
}

// errOutsideWorkTree is a path that is not in the work tree.
var errOutsideWorkTree = errors.New("it is not a file in your work tree")

// copyFromWorkTree copies the regular file name, a path in workTree
// (absolute, or relative to it), to dst. A path out of the work tree, a
// link that leads out of it, and anything but a regular file are refused,
// and so is a file over the rule's limit or of a type it does not take.
func copyFromWorkTree(workTree, name, dst string, rule plugins.FileRule) (store.PluginFile, error) {
	rel, err := workTreePath(workTree, name)
	if err != nil {
		return store.PluginFile{}, err
	}
	root, err := os.OpenRoot(workTree)
	if err != nil {
		return store.PluginFile{}, err
	}
	defer root.Close()
	src, err := openWorkTreeFile(root, rel, rule.Limit())
	if err != nil {
		return store.PluginFile{}, err
	}
	defer src.Close()
	file, err := copyOut(src, dst, rule)
	file.Name = filepath.Base(rel)
	return file, err
}

// openWorkTreeFile opens a regular file of at most limit bytes in the work
// tree. os.Root follows a link only while it stays inside it.
func openWorkTreeFile(root *os.Root, rel string, limit int64) (*os.File, error) {
	src, err := root.OpenFile(rel, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if errors.Is(err, os.ErrNotExist) {
		return nil, errors.New("there is no such file in your work tree")
	}
	if err != nil {
		// Among others, a link that leads out of the work tree.
		return nil, errOutsideWorkTree
	}
	info, err := src.Stat()
	switch {
	case err != nil:
	case !info.Mode().IsRegular():
		err = errors.New("it is not a regular file")
	case info.Size() > limit:
		err = fmt.Errorf("it is larger than %s", sizeText(limit))
	}
	if err != nil {
		src.Close()
		return nil, err
	}
	return src, nil
}

// copyOut copies src to dst, through dst.part, with its size, SHA-256 and
// media type, sniffed from its first bytes. A type the rule does not take is
// refused before the rest is copied; a file that grew past the rule's limit
// while read is refused.
func copyOut(src io.Reader, dst string, rule plugins.FileRule) (store.PluginFile, error) {
	limit := rule.Limit()
	src = io.LimitReader(src, limit+1)
	head := make([]byte, 512)
	n, err := io.ReadFull(src, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return store.PluginFile{}, err
	}
	head = head[:n]
	mediaType := http.DetectContentType(head)
	if !rule.Accepts(mediaType) {
		return store.PluginFile{}, fmt.Errorf("it is %s, and this takes %s", mediaType, strings.Join(rule.Accept, ", "))
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return store.PluginFile{}, err
	}
	out, err := os.OpenFile(dst+".part", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return store.PluginFile{}, err
	}
	defer os.Remove(dst + ".part")
	hash := sha256.New()
	size, err := io.Copy(io.MultiWriter(out, hash), io.MultiReader(bytes.NewReader(head), src))
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err == nil && size > limit {
		err = fmt.Errorf("it is larger than %s", sizeText(limit))
	}
	if err == nil {
		err = os.Rename(dst+".part", dst)
	}
	if err != nil {
		return store.PluginFile{}, err
	}
	return store.PluginFile{Size: size, MediaType: mediaType, SHA256: hex.EncodeToString(hash.Sum(nil))}, nil
}

// workTreePath is name as a path inside workTree, refused when it leads out.
func workTreePath(workTree, name string) (string, error) {
	if !filepath.IsAbs(name) {
		if !filepath.IsLocal(name) {
			return "", errOutsideWorkTree
		}
		return name, nil
	}
	for _, top := range []string{workTree, HostFS{}.Real(workTree)} {
		if rel, err := filepath.Rel(top, filepath.Clean(name)); err == nil && filepath.IsLocal(rel) {
			return rel, nil
		}
	}
	return "", errOutsideWorkTree
}

// recordTask is the task a plugin keeps records for: the card the agent's
// work concerns.
func (s *PluginService) recordTask(ctx context.Context, name, agentID string) (string, error) {
	return s.valueTask(ctx, name, agentID)
}

// Records lists a plugin's records for an agent's task, newest first; with
// since, only those kept after that record.
func (s *PluginService) Records(ctx context.Context, name, agentID, since string, limit int) ([]PluginRecordView, error) {
	task, err := s.recordTask(ctx, name, agentID)
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > pluginRecordsPage {
		limit = pluginRecordsPage
	}
	records, err := s.store.PluginRecords(ctx, name, task, since, limit)
	if err != nil {
		return nil, err
	}
	out := make([]PluginRecordView, 0, len(records))
	for _, r := range records {
		out = append(out, recordView(r))
	}
	return out, nil
}

// Record reads one record.
func (s *PluginService) Record(ctx context.Context, name, agentID, id string) (*PluginRecordView, error) {
	task, err := s.recordTask(ctx, name, agentID)
	if err != nil {
		return nil, err
	}
	r, err := s.store.PluginRecord(ctx, name, task, id)
	if err != nil {
		return nil, err
	}
	view := recordView(*r)
	return &view, nil
}

func recordView(r store.PluginRecord) PluginRecordView {
	view := PluginRecordView{ID: r.ID, Tool: r.Tool, Input: json.RawMessage(r.Input), CreatedAt: r.CreatedAt,
		Agent: PluginAgent{ID: r.AgentID, ExecutionID: r.ExecutionID}, Branch: r.Branch, Head: r.Head, Truncated: []string{}, Files: []PluginFileView{}}
	_ = json.Unmarshal([]byte(r.Truncated), &view.Truncated)
	for _, f := range r.Files {
		view.Files = append(view.Files, PluginFileView{ID: f.ID, Name: f.Name, Size: f.Size, MediaType: f.MediaType})
	}
	return view
}

// PluginFileOpen is a kept file, open for reading.
type PluginFileOpen struct {
	PluginFileView
	File *os.File
}

// File opens a file one of a plugin's records holds for an agent's task.
func (s *PluginService) File(ctx context.Context, name, agentID, id string) (*PluginFileOpen, error) {
	task, err := s.recordTask(ctx, name, agentID)
	if err != nil {
		return nil, err
	}
	f, err := s.store.PluginFile(ctx, name, task, id)
	if err != nil {
		return nil, err
	}
	if s.files == "" {
		return nil, store.ErrNotFound
	}
	file, err := os.Open(filepath.Join(s.files, f.ID))
	if errors.Is(err, os.ErrNotExist) {
		return nil, store.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &PluginFileOpen{PluginFileView: PluginFileView{ID: f.ID, Name: f.Name, Size: f.Size, MediaType: f.MediaType}, File: file}, nil
}

// RemoveOrphanFiles removes the kept files whose records are gone, with
// their tasks; a copy a crash left half written goes too.
func (s *PluginService) RemoveOrphanFiles(ctx context.Context) error {
	if s.files == "" {
		return nil
	}
	entries, err := os.ReadDir(s.files)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	ids, err := s.store.PluginFileIDs(ctx)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		// A file being copied now is .part, and a kept one's row is
		// written after it: only an hour-old copy can be an orphan.
		info, err := entry.Info()
		if err != nil || ids[entry.Name()] || time.Since(info.ModTime()) < pluginScratchAge {
			continue
		}
		_ = os.Remove(filepath.Join(s.files, entry.Name()))
	}
	return nil
}
