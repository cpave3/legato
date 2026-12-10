package server

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Streamed plugin files (LEG-1045). A plugin's page has no network: it gets
// a file's bytes as a Blob over its message channel (files.get). A video of
// hundreds of MB cannot wait for that, and a player must ask for ranges as
// it seeks. So the page may ask for a stream: Legato gives it a short-lived
// address at PluginMediaRoute that names one file of that plugin and agent
// by an unguessable token, and the page's policy allows media (and only
// media) from that route. A video element sends no Authorization header;
// the token stands in for it, as the hash does for /agent-ui-videos/.
//
// A service worker could not stand in: the page's frame has an opaque
// origin, where no service worker registers, and a MediaSource bridge over
// postMessage would need the page to demux the file itself.

// PluginMediaRoute is where a stream's address points: PluginMediaRoute +
// "<token>". It is outside /api/, so it asks for no Authorization header.
const PluginMediaRoute = "/plugin-media/"

// pluginMediaTTL is how long a stream's address works. The page asks for a
// new one each time it draws a video, and the modal opens fresh each time.
const pluginMediaTTL = time.Hour

// maxPluginMediaTokens bounds the addresses held at once; the oldest goes
// first.
const maxPluginMediaTokens = 1024

// pluginMediaGrant is what one address reaches: one file, of one plugin,
// for one agent, until it expires.
type pluginMediaGrant struct {
	plugin, agent, file string
	expires             time.Time
}

// pluginMediaTokens holds the addresses this server gave out, in memory:
// the server that gave one is the one asked for it.
type pluginMediaTokens struct {
	mu     sync.Mutex
	grants map[string]pluginMediaGrant
	order  []string
	now    func() time.Time
}

func newPluginMediaTokens() *pluginMediaTokens {
	return &pluginMediaTokens{grants: map[string]pluginMediaGrant{}, now: time.Now}
}

// grant makes an address for one file.
func (t *pluginMediaTokens) grant(plugin, agent, file string) (string, time.Time, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", time.Time{}, err
	}
	token := hex.EncodeToString(b)
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	kept := t.order[:0]
	for _, old := range t.order {
		if g, ok := t.grants[old]; ok && now.Before(g.expires) {
			kept = append(kept, old)
		} else {
			delete(t.grants, old)
		}
	}
	t.order = kept
	for len(t.order) >= maxPluginMediaTokens {
		delete(t.grants, t.order[0])
		t.order = t.order[1:]
	}
	expires := now.Add(pluginMediaTTL)
	t.grants[token] = pluginMediaGrant{plugin: plugin, agent: agent, file: file, expires: expires}
	t.order = append(t.order, token)
	return token, expires, nil
}

// lookup is what an address reaches, while it has not expired.
func (t *pluginMediaTokens) lookup(token string) (pluginMediaGrant, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	g, ok := t.grants[token]
	if !ok || !t.now().Before(g.expires) {
		return pluginMediaGrant{}, false
	}
	return g, true
}

// pluginFileStream gives the page an address to stream one of its files
// from: {url, expires_at}. The file must be one of this plugin's records'
// for this agent's task, as for …/files/{id}.
func (s *Server) pluginFileStream(r *http.Request) (any, error) {
	name, agent, id := r.PathValue("name"), r.PathValue("task_id"), r.PathValue("id")
	file, err := s.plugins.File(r.Context(), name, agent, id)
	if err != nil {
		return nil, err
	}
	file.File.Close()
	token, expires, err := s.pluginMedia.grant(name, agent, id)
	if err != nil {
		return nil, err
	}
	return map[string]any{"url": PluginMediaRoute + token, "media_type": file.MediaType, "size": file.Size,
		"expires_at": expires.UTC().Format(time.RFC3339)}, nil
}

// pluginMediaHandler serves a streamed file with ranges, for as long as its
// address works and the plugin may still read the file.
func (s *Server) pluginMediaHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	token := strings.TrimPrefix(r.URL.Path, PluginMediaRoute)
	grant, ok := s.pluginMedia.lookup(token)
	if !ok || s.plugins == nil {
		s.writeError(w, http.StatusNotFound, "no such file, or its address has expired")
		return
	}
	// Asked again each time: a plugin turned off, or a record gone, ends it.
	file, err := s.plugins.File(r.Context(), grant.plugin, grant.agent, grant.file)
	if err != nil {
		s.writeError(w, http.StatusNotFound, "no such file, or its address has expired")
		return
	}
	defer file.File.Close()
	info, err := file.File.Stat()
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	header := w.Header()
	header.Set("Content-Type", file.MediaType)
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	header.Set("Cache-Control", "private, no-store")
	// A kept file never changes: its ID names its content.
	header.Set("ETag", `"`+file.ID+`"`)
	http.ServeContent(w, r, "", info.ModTime(), file.File)
}
