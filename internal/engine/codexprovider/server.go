package codexprovider

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/leaf/bridgelock"
)

// Options configures one run of the provider adapter.
type Options struct {
	// Providers maps a Codex provider id to the upstream base URL its
	// requests are forwarded to, path included: an upstream of
	// http://127.0.0.1:1234/v1 is reached at <adapter>/<id>/v1/….
	Providers map[string]string
	// Logf writes one line per request: method, path, status, duration and
	// translation counts. Bodies, headers and credentials are never logged.
	// Nil drops the lines.
	Logf func(format string, args ...any)
	// Ready is called with the adapter's base URL once it is listening.
	Ready func(baseURL string)
}

// Serve listens on 127.0.0.1 of its own choosing and serves the providers
// until ctx ends. Every request to <base>/<provider-id>/<rest> is forwarded
// to that provider's upstream origin with <rest>, its tools flattened on the
// way out and the model's calls namespaced on the way back.
func Serve(ctx context.Context, opts Options) error {
	if len(opts.Providers) == 0 {
		return fmt.Errorf("no providers configured")
	}
	providers := make(map[string]upstream, len(opts.Providers))
	for id, base := range opts.Providers {
		parsed, err := url.Parse(base)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return fmt.Errorf("provider %s: %q is not an absolute http or https address", id, base)
		}
		providers[id] = upstream{origin: parsed.Scheme + "://" + parsed.Host}
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("listening for the provider adapter: %w", err)
	}
	defer listener.Close()

	adapter := &adapter{
		providers:  providers,
		translator: New(),
		logf:       opts.Logf,
		client:     &http.Client{},
	}
	server := &http.Server{Handler: adapter}
	serveErr := make(chan error, 1)
	go func() { serveErr <- server.Serve(listener) }()
	if opts.Ready != nil {
		opts.Ready(fmt.Sprintf("http://127.0.0.1:%d", listener.Addr().(*net.TCPAddr).Port))
	}
	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdownCtx)
		return nil
	case err := <-serveErr:
		if err == http.ErrServerClosed {
			return nil
		}
		return fmt.Errorf("serving the provider adapter: %w", err)
	}
}

// upstream is one configured provider: the origin its requests go to. The
// base URL's path is already part of the address Codex is pointed at, so
// only the origin is needed here.
type upstream struct {
	origin string
}

// hopByHopHeaders have no meaning across a proxy.
var hopByHopHeaders = []string{
	"Connection", "Keep-Alive", "Proxy-Authenticate", "Proxy-Authorization",
	"Te", "Trailer", "Transfer-Encoding", "Upgrade",
}

// adapter is the HTTP handler one session's traffic goes through.
type adapter struct {
	providers  map[string]upstream
	translator *Translator
	logf       func(format string, args ...any)
	client     *http.Client
}

func (a *adapter) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	id, rest, ok := splitProviderPath(r.URL.Path)
	up, known := a.providers[id]
	if !ok || !known {
		http.Error(w, "no such provider: "+id, http.StatusNotFound)
		return
	}

	// The request, flattened. Whatever is not JSON passes through as it is.
	var requestCounts Counts
	body, _ := io.ReadAll(r.Body)
	if len(body) > 0 {
		body, requestCounts = a.translator.TranslateRequest(body)
	}
	forwarded, err := http.NewRequestWithContext(r.Context(), r.Method, up.origin+rest, bytes.NewReader(body))
	if err != nil {
		http.Error(w, "the provider address is unusable", http.StatusBadGateway)
		return
	}
	forwarded.Header = r.Header.Clone()
	// The answer must stay readable to translate, and the translated body is
	// not the length the caller sent.
	forwarded.Header.Set("Accept-Encoding", "identity")
	forwarded.Header.Del("Content-Length")
	for _, header := range hopByHopHeaders {
		forwarded.Header.Del(header)
	}
	forwarded.ContentLength = int64(len(body))

	response, err := a.client.Do(forwarded)
	if err != nil {
		http.Error(w, "the provider is unreachable", http.StatusBadGateway)
		a.log(r, started, 0, requestCounts, Counts{})
		return
	}
	defer response.Body.Close()

	responseCounts, translateErr := a.writeResponse(w, response)
	a.log(r, started, response.StatusCode, requestCounts, responseCounts)
	_ = translateErr // a translation failure degrades to the body as it came, never a broken answer
}

// writeResponse copies the provider's answer to the client, restoring the
// model's calls: streamed answers event by event, whole bodies at once.
func (a *adapter) writeResponse(w http.ResponseWriter, response *http.Response) (Counts, error) {
	for _, header := range hopByHopHeaders {
		response.Header.Del(header)
	}
	response.Header.Del("Content-Length")
	for name, values := range response.Header {
		for _, value := range values {
			w.Header().Add(name, value)
		}
	}

	if strings.HasPrefix(response.Header.Get("Content-Type"), "text/event-stream") {
		w.WriteHeader(response.StatusCode)
		flush := func() {
			if flusher, ok := w.(http.Flusher); ok {
				flusher.Flush()
			}
		}
		return a.translator.TranslateSSE(w, response.Body, flush)
	}

	body, err := io.ReadAll(response.Body)
	if err != nil {
		return Counts{}, err
	}
	body, counts := a.translator.TranslateJSONBody(body)
	w.Header().Set("Content-Length", fmt.Sprint(len(body)))
	w.WriteHeader(response.StatusCode)
	_, err = w.Write(body)
	return counts, err
}

// log writes the one line a request leaves behind: what came in, what went
// out, how long it took and what the translation changed. Never a body, a
// header or a credential.
func (a *adapter) log(r *http.Request, started time.Time, status int, requestCounts, responseCounts Counts) {
	if a.logf == nil {
		return
	}
	a.logf("codexprovider: %s %s -> %d in %s (tools flattened %d, history rewritten %d, calls restored %d)",
		r.Method, r.URL.Path, status, time.Since(started).Round(time.Millisecond),
		requestCounts.Flattened, requestCounts.History, responseCounts.Restored)
}

// splitProviderPath splits an adapter path into its provider id and the rest
// to forward: /lmstudio/v1/responses becomes lmstudio and /v1/responses.
func splitProviderPath(path string) (id, rest string, ok bool) {
	trimmed := strings.TrimPrefix(path, "/")
	if trimmed == "" {
		return "", "", false
	}
	id, rest, found := strings.Cut(trimmed, "/")
	if !found {
		return id, "/", true
	}
	return id, "/" + rest, true
}

// stateDir is the adapters' folder under Legato's runtime directory: their
// logs, one file per session.
var stateDir = bridgelock.Dir{Name: "codex-provider"}

// StatePath is the file of taskID's adapter with the given suffix (".log"
// for its log).
func StatePath(runtimeDir, taskID, suffix string) string {
	return stateDir.File(runtimeDir, taskID, suffix)
}
