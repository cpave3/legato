package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/engine/chimera"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// agentImageMaxBytes bounds an image the web UI may ask for.
const agentImageMaxBytes = 25 << 20

// agentImageTypes are the kinds of file the image endpoint gives out, as
// read from a file's own first bytes. SVG is left out on purpose: it is a
// document, and one opened from Legato's own address could run script there.
var agentImageTypes = map[string]bool{
	"image/png":  true,
	"image/jpeg": true,
	"image/gif":  true,
	"image/webp": true,
	"image/bmp":  true,
}

// The extension a stored image gets, by the type read from its content.
var agentImageExtensions = map[string]string{
	"image/png":  ".png",
	"image/jpeg": ".jpg",
	"image/gif":  ".gif",
	"image/webp": ".webp",
	"image/bmp":  ".bmp",
}

// pastedImageMaxBytes bounds one image the person pastes for an agent, and
// pastedImagesKept how many of them a task keeps.
const (
	pastedImageMaxBytes = 10 << 20
	pastedImagesKept    = 20
)

// agentImageHandler is the two halves of images in a conversation: GET
// serves an image file an agent read, so the web UI can show it, and POST
// stores an image the person pasted, so an agent can read it.
func (s *Server) agentImageHandler() http.HandlerFunc {
	read, store := s.readAgentImage, s.storePastedImage
	return func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			read(w, r)
		case http.MethodPost:
			store(w, r)
		default:
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		}
	}
}

// storePastedImage keeps the image in the request's body as a file and
// answers with its path. An agent tool takes a message as text, so the
// message names the file and the agent reads it with its own tools: that
// works for every agent, whatever it can be sent directly.
func (s *Server) storePastedImage(w http.ResponseWriter, r *http.Request) {
	taskID := r.PathValue("task_id")
	if !service.ValidPastedImageTaskID(taskID) {
		s.writeError(w, http.StatusBadRequest, "the task ID is not valid")
		return
	}
	// A task away on a worker has its agent there, where a path on this
	// machine names nothing. The person sends the image from the worker's
	// own page instead.
	if away, ok := s.board.(interface {
		RefuseAway(ctx context.Context, taskID string) error
	}); ok {
		if err := away.RefuseAway(r.Context(), taskID); err != nil {
			var onWorker *service.TaskAwayError
			if errors.As(err, &onWorker) {
				s.writeError(w, http.StatusConflict, fmt.Sprintf("images can't reach the agent from here: task %s is away on %s, so send the image from %s's own page", taskID, onWorker.Worker, onWorker.Worker))
				return
			}
			s.writeError(w, taskErrorStatus(err), err.Error())
			return
		}
	}
	content, err := io.ReadAll(http.MaxBytesReader(w, r.Body, pastedImageMaxBytes))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			s.writeError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("the image is larger than %d MB", pastedImageMaxBytes>>20))
			return
		}
		s.writeError(w, http.StatusBadRequest, "the image could not be read")
		return
	}
	// What the browser calls it does not count: the content decides.
	extension, ok := agentImageExtensions[http.DetectContentType(content)]
	if !ok {
		s.writeError(w, http.StatusUnsupportedMediaType, "only PNG, JPEG, GIF, WebP and BMP images can be pasted")
		return
	}

	// A pasted image may be private: the folder and the file are the user's only.
	dir, err := service.EnsurePastedImageDir(taskID)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, "the image could not be stored: "+err.Error())
		return
	}
	suffix := make([]byte, 3)
	if _, err := rand.Read(suffix); err != nil {
		s.writeError(w, http.StatusInternalServerError, "the image could not be stored: "+err.Error())
		return
	}
	path := filepath.Join(dir, fmt.Sprintf("pasted-%s-%s%s", time.Now().UTC().Format("20060102-150405.000"), hex.EncodeToString(suffix), extension))
	if err := os.WriteFile(path, content, 0o600); err != nil {
		s.writeError(w, http.StatusInternalServerError, "the image could not be stored: "+err.Error())
		return
	}
	prunePastedImages(dir)

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(map[string]string{"path": path})
}

// prunePastedImages removes a task's oldest pasted images past the number it
// keeps. The temporary directory is often memory, and a long session must
// not fill it.
func prunePastedImages(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type stored struct {
		name    string
		written time.Time
	}
	var images []stored
	for _, entry := range entries {
		if info, err := entry.Info(); err == nil && info.Mode().IsRegular() {
			images = append(images, stored{entry.Name(), info.ModTime()})
		}
	}
	// By when each was written: two pastes can share the millisecond in
	// their names.
	sort.Slice(images, func(a, b int) bool { return images[a].written.Before(images[b].written) })
	for index := 0; index < len(images)-pastedImagesKept; index++ {
		_ = os.Remove(filepath.Join(dir, images[index].name))
	}
}

// readAgentImage serves an image file an agent read. The file is on the
// machine Legato runs on, which is not always the one the browser is on, so
// Legato reads it.
//
// Any path may be asked for: an agent's screenshots are seldom inside its
// worktree. What limits the door is what it gives out. Only a file whose
// content is an image leaves through it, whatever the file is called.
// A path under a sandboxed agent's /tmp is read from that execution's
// own scratch folder (see openAgentImage), bound by the tool call when
// it was captured, never from a same-named host file.

// toolCallExecutionResolver is an agent service that can name the
// execution a recorded tool call belongs to: the preview's binding to
// the call that made the image, not to whatever runs in the slot now.
type toolCallExecutionResolver interface {
	ToolCallExecution(ctx context.Context, agentID, callID string) (executionID string, sandboxed bool, found bool, err error)
}

// openedImage is a file opened for the preview, with the root it was
// opened through when it was opened inside a sandbox's /tmp.
type openedImage struct {
	file *os.File
	root *os.Root
}

func (o *openedImage) close() {
	_ = o.file.Close()
	if o.root != nil {
		_ = o.root.Close()
	}
}

// sandboxTmpPath says whether a cleaned absolute path is the sandbox's
// /tmp, and what of it is left under /tmp. On Linux a sandbox binds its
// execution's scratch folder at /tmp; on macOS Seatbelt has no bind, so
// /tmp (and /private/tmp, the same folder) stays the host's read-only
// one and TMPDIR names the execution's folder as a host path instead.
func sandboxTmpPath(goos, clean string) (remainder string, isTmp, darwin bool) {
	if goos == "darwin" {
		for _, root := range []string{"/private/tmp", "/tmp"} {
			if clean == root {
				return "", true, true
			}
			if rest, ok := strings.CutPrefix(clean, root+"/"); ok {
				return rest, true, true
			}
		}
		return "", false, false
	}
	if clean == "/tmp" {
		return "", true, false
	}
	if rest, ok := strings.CutPrefix(clean, "/tmp/"); ok {
		return rest, true, false
	}
	return "", false, false
}

// isPastedImagePath says whether a cleaned path is a pasted image of the
// task: those are stored under the host's temporary directory and mounted
// read-only at the same path over a sandbox's /tmp, so they are host
// files, not execution-private ones.
func isPastedImagePath(taskID, clean string) bool {
	if !service.ValidPastedImageTaskID(taskID) {
		return false
	}
	dir := filepath.Clean(service.PastedImageDir(taskID))
	return clean == dir || strings.HasPrefix(clean, dir+string(filepath.Separator))
}

func validExecutionFolder(id string) bool {
	return id != "" && id != "." && id != ".." && !strings.ContainsAny(id, `/\\`)
}

// openAgentImage opens the file a preview asks for. An absolute path
// under a sandboxed execution's /tmp is opened through that execution's
// scratch folder with os.Root, so a link in it cannot leave it and a
// same-named host file is never served; every other absolute path is
// opened as it is, and a relative one in the session's directory.
// Returns a status and message when the file cannot be shown.
func (s *Server) openAgentImage(r *http.Request, taskID, rawPath, callID string) (*openedImage, int, string) {
	path := filepath.Clean(rawPath)
	if !filepath.IsAbs(path) {
		dir, err := s.agentSessionDirectory(r, taskID)
		if err != nil {
			return nil, http.StatusNotFound, "the session's working directory is not known, so a relative path cannot be found"
		}
		path = filepath.Join(dir, path)
	}
	if remainder, isTmp, darwin := sandboxTmpPath(runtime.GOOS, path); isTmp && !isPastedImagePath(taskID, path) {
		if file, decided := s.openSandboxTmp(r, taskID, callID, remainder, darwin); decided {
			if file == nil {
				return nil, http.StatusNotFound, "no such file"
			}
			return file, 0, ""
		}
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, http.StatusNotFound, "no such file"
	}
	return &openedImage{file: file}, 0, ""
}

// openSandboxTmp decides a sandbox /tmp path. decided false means the
// caller opens it as a host path: either the path is not bound to a
// sandboxed execution, or it is on macOS, where Seatbelt has no bind
// and /tmp is the host's read-only folder, so the file the agent read
// is the host file. decided true carries the file, or nil when the
// execution's own file is unavailable (missing, gone with its
// execution) and the host must not stand in for it. A stale binding
// (an uncaptured call the live session cannot prove its own) is
// decided unavailable too, on darwin as well: the host open for /tmp
// must not stand in for a previous execution's row.
func (s *Server) openSandboxTmp(r *http.Request, taskID, callID, remainder string, darwin bool) (*openedImage, bool) {
	executionID, sandboxed, bound, stale := s.imageBinding(r, taskID, callID)
	if stale {
		return nil, true
	}
	if !bound || !sandboxed {
		return nil, false
	}
	if darwin {
		return nil, false
	}
	if !validExecutionFolder(executionID) || s.sandboxScratchRoot == "" {
		return nil, true
	}
	root, err := os.OpenRoot(filepath.Join(s.sandboxScratchRoot, executionID, "tmp"))
	if err != nil {
		return nil, true
	}
	file, err := root.OpenFile(remainder, os.O_RDONLY, 0)
	if err != nil {
		_ = root.Close()
		return nil, true
	}
	return &openedImage{file: file, root: root}, true
}

// imageBinding names the execution a preview belongs to and whether it
// ran in the sandbox, and whether a named call is stale: the call was
// not captured and the session now running cannot prove it is its own,
// so a /tmp path is unavailable rather than resolved against the
// current session or a host file. A capture that names an execution is
// never replaced by the current session; an ambiguous capture (one
// call ID, several executions) binds as sandboxed with no execution, so
// a /tmp path is unavailable rather than resolved against a host file.
// A request with no call ID has no identity to be stale about, so it
// takes the session now running in the slot.
func (s *Server) imageBinding(r *http.Request, taskID, callID string) (executionID string, sandboxed, bound, stale bool) {
	if callID != "" && s.agents != nil {
		if resolver, ok := s.agents.(toolCallExecutionResolver); ok {
			id, sb, found, err := resolver.ToolCallExecution(r.Context(), taskID, callID)
			if err == nil && found && id != "" {
				return id, sb, true, false
			}
			if errors.Is(err, store.ErrAmbiguousToolCall) {
				// One call ID for several executions: the preview must
				// not pick one, and a /tmp path must not fall through to
				// a host file, so bind it as sandboxed with no execution
				// (openSandboxTmp answers unavailable).
				return "", true, true, false
			}
		}
		// Uncaptured (Pi, Codex, a named slot without a capture): the
		// current session is a claim, not a proof. Only a call the
		// session's own live snapshot holds, started within that
		// session, belongs to it; anything else (gone from the
		// snapshot, started before the session, no endpoint to ask)
		// is a previous execution's row and is stale. No client
		// identity is trusted: the endpoint and the session row are
		// Legato's, and the execution comes from the session row.
		return s.liveCallBinding(r, taskID, callID)
	}
	if s.agents == nil {
		return "", false, false, false
	}
	session, err := s.agents.GetAgentSession(r.Context(), taskID)
	if err != nil || session == nil {
		return "", false, false, false
	}
	return session.ExecutionID, session.Sandboxed, true, false
}

// liveCallBinding proves an uncaptured call belongs to the session
// now running in the slot, from that session's own live snapshot. It
// returns stale when the proof fails for any reason: no bound
// endpoint, a snapshot that is not the bound session's, a call the
// snapshot no longer holds, a call started before the session, or a
// call with no start recorded (identity ambiguous).
func (s *Server) liveCallBinding(r *http.Request, taskID, callID string) (executionID string, sandboxed, bound, stale bool) {
	if s.agents == nil {
		return "", false, false, true
	}
	session, err := s.agents.GetAgentSession(r.Context(), taskID)
	if err != nil || session == nil || session.ChimeraEndpoint == nil || session.ChimeraSessionID == nil {
		return "", false, false, true
	}
	snapshot, err := chimera.NewClient(*session.ChimeraEndpoint).GetSession(r.Context(), *session.ChimeraSessionID)
	if err != nil || snapshot.ID != *session.ChimeraSessionID {
		return "", false, false, true
	}
	startedMs, ok := sessionStartedMs(session)
	if !ok {
		return "", false, false, true
	}
	var calls []struct {
		CallID    string `json:"callId"`
		StartedAt int64  `json:"startedAt"`
	}
	if json.Unmarshal(snapshot.ToolCalls, &calls) != nil {
		return "", false, false, true
	}
	for _, call := range calls {
		if call.CallID == callID {
			if call.StartedAt <= 0 || call.StartedAt < startedMs {
				return "", false, false, true
			}
			return session.ExecutionID, session.Sandboxed, true, false
		}
	}
	return "", false, false, true
}

// sessionStartedMs is when a session row began, as a snapshot's
// startedAt counts it (milliseconds since the epoch). Session rows
// record it as a store time, in one of these layouts.
func sessionStartedMs(session *store.AgentSession) (int64, bool) {
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05"} {
		if started, err := time.Parse(layout, session.StartedAt); err == nil {
			return started.UnixMilli(), true
		}
	}
	return 0, false
}

func (s *Server) readAgentImage(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Query().Get("path")
	if path == "" {
		s.writeError(w, http.StatusBadRequest, "path is required")
		return
	}
	opened, status, message := s.openAgentImage(r, r.PathValue("task_id"), path, r.URL.Query().Get("call"))
	if opened == nil {
		s.writeError(w, status, message)
		return
	}
	defer opened.close()
	file := opened.file
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		s.writeError(w, http.StatusNotFound, "no such file")
		return
	}
	if info.Size() > agentImageMaxBytes {
		s.writeError(w, http.StatusRequestEntityTooLarge, "the image is too large to show")
		return
	}

	head := make([]byte, 512)
	n, err := io.ReadFull(file, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		s.writeError(w, http.StatusNotFound, "the file cannot be read")
		return
	}
	contentType := http.DetectContentType(head[:n])
	if !agentImageTypes[contentType] {
		s.writeError(w, http.StatusUnsupportedMediaType, "the file is not an image Legato can show")
		return
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		s.writeError(w, http.StatusNotFound, "the file cannot be read")
		return
	}

	header := w.Header()
	header.Set("Content-Type", contentType)
	// The type is the one read from the content, and the browser must not
	// guess another. A screenshot is often written again under the same
	// name, so no copy is kept.
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Cache-Control", "no-store")
	header.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.WriteHeader(http.StatusOK)
	// Bounded again: the file may have grown since it was measured.
	_, _ = io.Copy(w, io.LimitReader(file, agentImageMaxBytes))
}

// agentSessionDirectory is the working directory of a session, as its
// native endpoint reports it when it has one, else the directory its
// execution was started in.
func (s *Server) agentSessionDirectory(r *http.Request, taskID string) (string, error) {
	if s.agents == nil {
		return "", errors.New("agent service not available")
	}
	session, err := s.agents.GetAgentSession(r.Context(), taskID)
	if err != nil {
		return "", err
	}
	if session == nil {
		return "", errors.New("the session is not known")
	}
	if session.ChimeraEndpoint != nil && session.ChimeraSessionID != nil {
		snapshot, err := chimera.NewClient(*session.ChimeraEndpoint).GetSession(r.Context(), *session.ChimeraSessionID)
		if err != nil {
			return "", err
		}
		if snapshot.CWD != "" {
			return snapshot.CWD, nil
		}
	}
	if session.WorkingDir != "" {
		return session.WorkingDir, nil
	}
	return "", errors.New("the session reports no working directory")
}
