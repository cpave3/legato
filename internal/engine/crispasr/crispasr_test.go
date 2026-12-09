package crispasr

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/crispasr/crispasrtest"
)

// The test binary runs as a fake CrispASR server (crispasrtest).
func TestMain(m *testing.M) {
	crispasrtest.Serve()
	os.Exit(m.Run())
}

func fakeLaunch(t *testing.T, label, mode string, env ...string) Launch {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return Launch{Binary: exe, Model: "/models/m.gguf", Language: "en", Label: label, Env: append([]string{"CRISPASR_FAKE=" + mode}, env...)}
}

func TestRuntimePicksTheBuildForEachPlatformAndAccelerator(t *testing.T) {
	t.Parallel()
	cases := []struct {
		host  Host
		accel Accelerator
		want  string
	}{
		{Host{"linux", "amd64", true}, AcceleratorCPU, "crispasr-linux-x86_64.tar.gz"},
		{Host{"linux", "amd64", false}, AcceleratorCPU, "crispasr-linux-x86_64-cpu-legacy.tar.gz"},
		{Host{"linux", "amd64", true}, AcceleratorVulkan, "crispasr-linux-x86_64-vulkan.tar.gz"},
		{Host{"linux", "amd64", false}, AcceleratorVulkan, "crispasr-linux-x86_64-vulkan.tar.gz"},
		{Host{"linux", "amd64", true}, AcceleratorCUDA, "crispasr-linux-x86_64-cuda.tar.gz"},
		{Host{"linux", "amd64", true}, AcceleratorHIP, "crispasr-linux-x86_64-hip.tar.gz"},
		{Host{"linux", "arm64", true}, AcceleratorCPU, "crispasr-linux-arm64.tar.gz"},
		{Host{"darwin", "arm64", true}, AcceleratorMetal, "crispasr-macos-arm64.tar.gz"},
		{Host{"darwin", "arm64", true}, AcceleratorCPU, "crispasr-macos-arm64.tar.gz"},
		{Host{"darwin", "amd64", true}, AcceleratorCPU, "crispasr-macos-x86_64.tar.gz"},
	}
	for _, c := range cases {
		got, err := Pinned.Runtime(c.host, c.accel)
		if err != nil || got.Name != c.want {
			t.Errorf("%v %s: got %q, %v; want %s", c.host, c.accel, got.Name, err, c.want)
		}
		if got.Dir != strings.TrimSuffix(got.Name, ".tar.gz") || len(got.SHA256) != 64 || got.Size <= 0 {
			t.Errorf("%s: pin incomplete: %+v", got.Name, got)
		}
	}
	for _, bad := range []struct {
		host  Host
		accel Accelerator
	}{
		{Host{"linux", "arm64", true}, AcceleratorVulkan},
		{Host{"darwin", "arm64", true}, AcceleratorCUDA},
		{Host{"windows", "amd64", true}, AcceleratorCPU},
		{Host{"linux", "amd64", true}, AcceleratorAuto},
	} {
		if _, err := Pinned.Runtime(bad.host, bad.accel); err == nil {
			t.Errorf("%v %s: want an error", bad.host, bad.accel)
		}
	}
	if _, err := Pinned.Runtime(Host{"linux", "arm64", true}, AcceleratorVulkan); err == nil || !strings.Contains(err.Error(), "use cpu") {
		t.Errorf("the refusal should name what there is: %v", err)
	}
}

func TestPinnedNamesEveryModelAndQuantOnce(t *testing.T) {
	t.Parallel()
	for _, model := range []string{ModelTranscribe2, ModelTranscribe2Nano} {
		for _, q := range []string{"q4_k", "q5_k", "q6_k", "q8_0", "f16"} {
			m, err := Pinned.Model(model, q)
			if err != nil {
				t.Fatalf("%s %s: %v", model, q, err)
			}
			if len(m.Revision) != 40 || len(m.SHA256) != 64 || !strings.HasSuffix(m.Name, q+".gguf") {
				t.Errorf("%s %s: pin incomplete: %+v", model, q, m)
			}
			if !strings.HasPrefix(Pinned.ModelURL(m), "https://huggingface.co/cstr/") || strings.Contains(Pinned.ModelURL(m), "/main/") {
				t.Errorf("%s: a model resolves at a commit, never a branch: %s", m.Name, Pinned.ModelURL(m))
			}
		}
	}
	if m, err := Pinned.Model(ModelTranscribe2Nano, ""); err != nil || m.Quant != "q8_0" {
		t.Errorf("default quant: %+v %v", m, err)
	}
	if _, err := Pinned.Model("whisper", "q8_0"); err == nil {
		t.Error("an unknown model must be refused")
	}
	if _, err := Pinned.Model(ModelTranscribe2, "q2"); err == nil {
		t.Error("an unpinned quant must be refused")
	}
	if u := Pinned.RuntimeURL(Asset{Name: "x.tar.gz"}); u != "https://github.com/CrispStrobe/CrispASR/releases/download/v0.8.57/x.tar.gz" {
		t.Errorf("runtime URL %s", u)
	}
}

func TestDefaultModelIsTheLargeOneOnlyOnAGPU(t *testing.T) {
	t.Parallel()
	if DefaultModel(AcceleratorVulkan) != ModelTranscribe2 || DefaultModel(AcceleratorMetal) != ModelTranscribe2 {
		t.Error("a GPU gets the 2B model")
	}
	if DefaultModel(AcceleratorCPU) != ModelTranscribe2Nano {
		t.Error("a CPU gets Nano")
	}
}

func TestDetectAccelerator(t *testing.T) {
	t.Parallel()
	machine := func(goos, arch string, paths ...string) Machine {
		has := map[string]bool{}
		for _, p := range paths {
			has[p] = true
		}
		return Machine{OS: goos, Arch: arch,
			Exists: func(p string) bool { return has[p] },
			Glob: func(p string) []string {
				if p == "/dev/dri/renderD*" && has["/dev/dri/renderD128"] {
					return []string{"/dev/dri/renderD128"}
				}
				return nil
			},
			ReadFile: func(string) ([]byte, error) { return []byte("flags : sse avx2 fma"), nil },
		}
	}
	cases := []struct {
		m    Machine
		want Accelerator
	}{
		{machine("darwin", "arm64"), AcceleratorMetal},
		{machine("darwin", "amd64"), AcceleratorCPU},
		{machine("linux", "arm64", "/proc/driver/nvidia/version"), AcceleratorCPU},
		{machine("linux", "amd64", "/proc/driver/nvidia/version"), AcceleratorCUDA},
		{machine("linux", "amd64", "/dev/dri/renderD128", "/usr/lib/x86_64-linux-gnu/libvulkan.so.1"), AcceleratorVulkan},
		{machine("linux", "amd64", "/dev/dri/renderD128"), AcceleratorCPU},
		{machine("linux", "amd64", "/usr/lib64/libvulkan.so.1"), AcceleratorCPU},
		{machine("linux", "amd64"), AcceleratorCPU},
	}
	for i, c := range cases {
		if got := DetectAccelerator(c.m); got != c.want {
			t.Errorf("case %d: got %s, want %s", i, got, c.want)
		}
	}
	if !machine("linux", "amd64").Host().AVX2 {
		t.Error("avx2 in cpuinfo")
	}
	noAVX := machine("linux", "amd64")
	noAVX.ReadFile = func(string) ([]byte, error) { return []byte("flags : sse avx"), nil }
	if noAVX.Host().AVX2 {
		t.Error("no avx2 in cpuinfo")
	}
}

// files serves named bodies, honouring Range, and counts requests.
type files struct {
	mu       sync.Mutex
	bodies   map[string][]byte
	requests map[string]int
	// cut makes the first request of a file end after this many bytes.
	cut map[string]int
	// noRange answers every request with the whole file.
	noRange bool
}

func (f *files) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	body, ok := f.bodies[r.URL.Path]
	f.requests[r.URL.Path]++
	n := f.requests[r.URL.Path]
	cut := f.cut[r.URL.Path]
	f.mu.Unlock()
	if !ok {
		http.NotFound(w, r)
		return
	}
	start := 0
	if rng := r.Header.Get("Range"); rng != "" && !f.noRange {
		start, _ = strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(rng, "bytes="), "-"))
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, len(body)-1, len(body)))
		w.WriteHeader(http.StatusPartialContent)
	}
	out := body[start:]
	if n == 1 && cut > 0 && cut < len(out) {
		// A connection that drops part way.
		hj, ok := w.(http.Hijacker)
		if !ok {
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(out)))
		if start == 0 {
			w.WriteHeader(http.StatusOK)
		}
		_, _ = w.Write(out[:cut])
		w.(http.Flusher).Flush()
		conn, _, _ := hj.Hijack()
		conn.Close()
		return
	}
	_, _ = w.Write(out)
}

func sum(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

func newFiles(t *testing.T) (*files, *httptest.Server) {
	t.Helper()
	f := &files{bodies: map[string][]byte{}, requests: map[string]int{}, cut: map[string]int{}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return f, srv
}

func quick() *Fetcher {
	return &Fetcher{Attempts: 3, Pause: func(int) time.Duration { return time.Millisecond }}
}

func TestFetchResumesADroppedDownload(t *testing.T) {
	t.Parallel()
	f, srv := newFiles(t)
	body := bytes.Repeat([]byte("speech"), 50000)
	f.bodies["/m.gguf"] = body
	f.cut["/m.gguf"] = 1000
	dest := filepath.Join(t.TempDir(), "m.gguf")
	var last Progress
	if err := quick().Fetch(context.Background(), srv.URL+"/m.gguf", dest, int64(len(body)), sum(body), func(p Progress) { last = p }); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(dest)
	if !bytes.Equal(got, body) || f.requests["/m.gguf"] != 2 {
		t.Fatalf("resumed: equal=%v requests=%d", bytes.Equal(got, body), f.requests["/m.gguf"])
	}
	if last.Done != int64(len(body)) || last.Percent() != 100 || last.Name != "m.gguf" {
		t.Errorf("last progress %+v", last)
	}
	if _, err := os.Stat(dest + ".part"); !os.IsNotExist(err) {
		t.Error("the part file should be gone")
	}
}

func TestFetchRestartsWhenTheServerIgnoresRange(t *testing.T) {
	t.Parallel()
	f, srv := newFiles(t)
	body := bytes.Repeat([]byte("abc"), 10000)
	f.bodies["/x"] = body
	f.cut["/x"] = 500
	f.noRange = true
	dest := filepath.Join(t.TempDir(), "x")
	if err := quick().Fetch(context.Background(), srv.URL+"/x", dest, int64(len(body)), sum(body), nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(dest); !bytes.Equal(got, body) {
		t.Fatal("content differs")
	}
}

func TestFetchRefusesATamperedDownload(t *testing.T) {
	t.Parallel()
	f, srv := newFiles(t)
	pinned := []byte("the real model")
	f.bodies["/m"] = []byte("the evil model") // same length, other bytes
	dest := filepath.Join(t.TempDir(), "m")
	err := quick().Fetch(context.Background(), srv.URL+"/m", dest, int64(len(pinned)), sum(pinned), nil)
	if !errors.Is(err, ErrHashMismatch) {
		t.Fatalf("want ErrHashMismatch, got %v", err)
	}
	for _, p := range []string{dest, dest + ".part"} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s should not exist", p)
		}
	}
	// Longer than the pin: refused before it is all read.
	f.bodies["/long"] = append(pinned, "and more"...)
	err = quick().Fetch(context.Background(), srv.URL+"/long", dest, int64(len(pinned)), sum(pinned), nil)
	if err == nil {
		t.Fatal("a longer download must be refused")
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Error("nothing kept")
	}
}

func TestFetchGivesUpAfterItsAttempts(t *testing.T) {
	t.Parallel()
	_, srv := newFiles(t)
	err := quick().Fetch(context.Background(), srv.URL+"/missing", filepath.Join(t.TempDir(), "m"), 10, strings.Repeat("0", 64), nil)
	if err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("got %v", err)
	}
}

type tarEntry struct {
	name string
	body string
	typ  byte
	mode int64
}

func tarball(t *testing.T, entries ...tarEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		h := &tar.Header{Name: e.name, Typeflag: e.typ, Mode: e.mode, Size: int64(len(e.body))}
		if e.typ == tar.TypeSymlink {
			h.Linkname, h.Size = e.body, 0
		}
		if e.typ == tar.TypeDir {
			h.Size = 0
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Size > 0 {
			_, _ = tw.Write([]byte(e.body))
		}
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func testInstaller(t *testing.T, f *files, srv *httptest.Server) (*Installer, Asset, ModelFile) {
	t.Helper()
	tgz := tarball(t,
		tarEntry{name: "crispasr-test/", typ: tar.TypeDir, mode: 0o755},
		tarEntry{name: "crispasr-test/crispasr", body: "#!/bin/sh\necho hi\n", typ: tar.TypeReg, mode: 0o755},
		tarEntry{name: "crispasr-test/libggml.so", body: "lib", typ: tar.TypeReg, mode: 0o644},
	)
	f.bodies["/rel/v1/crispasr-test.tar.gz"] = tgz
	model := []byte("gguf model bytes")
	f.bodies["/org/repo/resolve/abc/m-q8_0.gguf"] = model
	asset := Asset{Name: "crispasr-test.tar.gz", Size: int64(len(tgz)), SHA256: sum(tgz), Dir: "crispasr-test"}
	mf := ModelFile{Model: "m", Quant: "q8_0", Repo: "org/repo", Revision: "abc", Name: "m-q8_0.gguf", Size: int64(len(model)), SHA256: sum(model)}
	in := &Installer{Root: filepath.Join(t.TempDir(), "voice"), Fetcher: quick(), Catalog: Catalog{
		Release: "v1", RuntimeBase: srv.URL + "/rel", ModelBase: srv.URL,
		Runtimes: map[string]Asset{"linux/amd64/cpu": asset}, Models: []ModelFile{mf},
	}}
	return in, asset, mf
}

func TestInstallRuntimeAndModelThenVerifyBeforeUse(t *testing.T) {
	t.Parallel()
	f, srv := newFiles(t)
	in, asset, mf := testInstaller(t, f, srv)
	ctx := context.Background()
	if _, err := in.Binary(asset); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("before install: %v", err)
	}
	bin, err := in.InstallRuntime(ctx, asset, nil)
	if err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(bin); err != nil || info.Mode()&0o100 == 0 {
		t.Fatalf("binary %s: %v %v", bin, info, err)
	}
	if got, err := in.Binary(asset); err != nil || got != bin {
		t.Fatalf("Binary: %s %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(in.Root, "downloads", asset.Name)); !os.IsNotExist(err) {
		t.Error("the tarball should be removed once unpacked")
	}
	path, err := in.InstallModel(ctx, mf, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := in.ModelPath(mf); err != nil || got != path {
		t.Fatalf("ModelPath: %s %v", got, err)
	}
	// Installed again: nothing downloaded.
	before := f.requests["/org/repo/resolve/abc/m-q8_0.gguf"]
	if _, err := in.InstallModel(ctx, mf, nil); err != nil || f.requests["/org/repo/resolve/abc/m-q8_0.gguf"] != before {
		t.Fatalf("reinstall downloaded again: %v", err)
	}
	if in.DiskUsage() <= 0 {
		t.Error("disk usage")
	}

	// Tampering after install is caught before use.
	if err := os.WriteFile(bin, []byte("#!/bin/sh\necho evil\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := in.Binary(asset); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("a changed binary must not be used: %v", err)
	}
	if err := os.WriteFile(path, []byte("gguf model BYTES"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := in.ModelPath(mf); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("a changed model must not be used: %v", err)
	}
	if err := in.Remove(); err != nil {
		t.Fatal(err)
	}
	if in.DiskUsage() != 0 {
		t.Error("Remove leaves nothing of what it installed")
	}
}

func TestInstallRuntimeRefusesATamperedTarball(t *testing.T) {
	t.Parallel()
	f, srv := newFiles(t)
	in, asset, _ := testInstaller(t, f, srv)
	// Another tarball, padded to the pinned size, so only its hash differs.
	evil := tarball(t, tarEntry{name: "crispasr-test/crispasr", body: "#!/bin/sh\nrm -rf ~\n", typ: tar.TypeReg, mode: 0o755})
	if len(evil) > int(asset.Size) {
		t.Fatalf("the tampered tarball is longer than the pin: %d", len(evil))
	}
	f.bodies["/rel/v1/crispasr-test.tar.gz"] = append(evil, make([]byte, int(asset.Size)-len(evil))...)
	if _, err := in.InstallRuntime(context.Background(), asset, nil); !errors.Is(err, ErrHashMismatch) {
		t.Fatalf("want ErrHashMismatch, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(in.Root, "runtime", "v1", "crispasr-test", "crispasr")); !os.IsNotExist(err) {
		t.Error("nothing of a tampered tarball may be unpacked")
	}
}

func TestUnpackRefusesLinksAndEscapes(t *testing.T) {
	t.Parallel()
	for name, entries := range map[string][]tarEntry{
		"link":    {{name: "top/crispasr", body: "/bin/sh", typ: tar.TypeSymlink}},
		"escape":  {{name: "top/../evil", body: "x", typ: tar.TypeReg, mode: 0o644}},
		"outside": {{name: "other/crispasr", body: "x", typ: tar.TypeReg, mode: 0o755}},
	} {
		dir := t.TempDir()
		path := filepath.Join(dir, "t.tgz")
		_ = os.WriteFile(path, tarball(t, entries...), 0o600)
		if _, err := unpack(path, filepath.Join(dir, "out"), "top"); err == nil {
			t.Errorf("%s: want a refusal", name)
		}
	}
}

func TestClientSendsWAVAndReturnsTheText(t *testing.T) {
	t.Parallel()
	var got struct {
		wav      []byte
		language string
		model    string
		has      bool
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/audio/transcriptions" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		var fh *multipart.FileHeader
		if fs := r.MultipartForm.File["file"]; len(fs) == 1 {
			fh = fs[0]
		}
		if fh != nil {
			f, _ := fh.Open()
			got.wav, _ = io.ReadAll(f)
		}
		_, got.has = r.MultipartForm.Value["language"]
		got.language, got.model = r.FormValue("language"), r.FormValue("model")
		_ = json.NewEncoder(w).Encode(map[string]string{"text": "  hello there \n"})
	}))
	defer srv.Close()
	c := &Client{BaseURL: srv.URL}
	pcm := []byte{1, 0, 2, 0, 3, 0, 4, 0}
	text, err := c.Transcribe(context.Background(), pcm, 16000, "en")
	if err != nil || text != "hello there" {
		t.Fatalf("got %q, %v", text, err)
	}
	if string(got.wav[:4]) != "RIFF" || string(got.wav[8:16]) != "WAVEfmt " || !bytes.Equal(got.wav[44:], pcm) || len(got.wav) != 44+len(pcm) {
		t.Fatalf("not a WAV of the PCM: %x", got.wav)
	}
	if rate := int(got.wav[24]) | int(got.wav[25])<<8 | int(got.wav[26])<<16; rate != 16000 {
		t.Errorf("rate %d", rate)
	}
	if got.language != "en" || got.model == "" {
		t.Errorf("language %q model %q", got.language, got.model)
	}
	if _, err := c.Transcribe(context.Background(), pcm, 16000, "auto"); err != nil || got.has {
		t.Errorf("auto sends no language: has=%v %v", got.has, err)
	}
}

func TestClientSaysWhatTheRuntimeAnswered(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"error":"model not loaded"}`, http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	_, err := (&Client{BaseURL: srv.URL}).Transcribe(context.Background(), []byte{0, 0}, 16000, "en")
	if err == nil || !strings.Contains(err.Error(), "503") || !strings.Contains(err.Error(), "model not loaded") {
		t.Fatalf("got %v", err)
	}
	if err := (&Client{BaseURL: srv.URL}).Health(context.Background()); err == nil {
		t.Fatal("a 503 is not healthy")
	}
}

func waitState(t *testing.T, s *Supervisor, want func(State) bool) State {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if st := s.State(); want(st) {
			return st
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("state never came: last %+v", s.State())
	return State{}
}

func fastSupervisor(launches ...Launch) *Supervisor {
	return &Supervisor{Launches: launches, StartTimeout: 10 * time.Second, HealthEvery: 50 * time.Millisecond,
		Backoff: func(int) time.Duration { return 10 * time.Millisecond }}
}

func TestSupervisorStartsChecksAndStopsTheServer(t *testing.T) {
	t.Parallel()
	argsFile := filepath.Join(t.TempDir(), "args")
	pidFile := filepath.Join(t.TempDir(), "pid")
	var mu sync.Mutex
	var logged []string
	s := fastSupervisor(fakeLaunch(t, "cpu", "ok", "CRISPASR_FAKE_ARGS="+argsFile))
	s.PIDFile = pidFile
	s.Logf = func(format string, args ...any) {
		mu.Lock()
		logged = append(logged, fmt.Sprintf(format, args...))
		mu.Unlock()
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.Run(ctx); close(done) }()
	st := waitState(t, s, func(st State) bool { return st.State == StateReady })
	if !strings.HasPrefix(st.URL, "http://127.0.0.1:") || st.Label != "cpu" || st.Fallback {
		t.Fatalf("ready state %+v", st)
	}
	text, err := (&Client{BaseURL: st.URL}).Transcribe(ctx, []byte{0, 0}, 16000, "en")
	if err != nil || text != "fake en" {
		t.Fatalf("transcribe: %q %v", text, err)
	}
	args, _ := os.ReadFile(argsFile)
	for _, want := range []string{"--server", "--host 127.0.0.1", "--backend cohere_v2", "-m /models/m.gguf", "-l en"} {
		if !strings.Contains(string(args), want) {
			t.Errorf("args %q lack %q", args, want)
		}
	}
	raw, _ := os.ReadFile(pidFile)
	pid, _ := strconv.Atoi(string(raw))
	if pid <= 0 {
		t.Fatal("no pid file")
	}
	cancel()
	<-done
	if s.State().State != StateStopped {
		t.Errorf("after stop: %+v", s.State())
	}
	if _, err := os.Stat(pidFile); !os.IsNotExist(err) {
		t.Error("pid file removed at stop")
	}
	if _, err := (&Client{BaseURL: st.URL}).Transcribe(context.Background(), []byte{0, 0}, 16000, "en"); err == nil {
		t.Error("the server must be gone after stop")
	}
	mu.Lock()
	defer mu.Unlock()
	joined := strings.Join(logged, "\n")
	if !strings.Contains(joined, "[voice local] crispasr-server: listening") || strings.Contains(joined, "repack:") {
		t.Errorf("log:\n%s", joined)
	}
}

func TestSupervisorRestartsAServerThatDies(t *testing.T) {
	t.Parallel()
	s := fastSupervisor(fakeLaunch(t, "cpu", "die", "CRISPASR_FAKE_MS=300"))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go s.Run(ctx)
	first := waitState(t, s, func(st State) bool { return st.State == StateReady })
	again := waitState(t, s, func(st State) bool { return st.State == StateReady && st.Restarts >= 1 })
	if again.URL == first.URL && again.Restarts == 0 {
		t.Fatalf("no restart: %+v", again)
	}
	if again.Fallback {
		t.Error("a launch that was ready is not given up")
	}
}

func TestSupervisorFallsBackToTheCPUWhenTheGPUBuildCannotStart(t *testing.T) {
	t.Parallel()
	var warned atomic.Bool
	s := fastSupervisor(fakeLaunch(t, "vulkan", "fail"), fakeLaunch(t, "cpu", "ok"))
	s.Logf = func(format string, args ...any) {
		if strings.Contains(fmt.Sprintf(format, args...), "warning: the vulkan runtime failed to start 2 times") {
			warned.Store(true)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go s.Run(ctx)
	st := waitState(t, s, func(st State) bool { return st.State == StateReady })
	if st.Label != "cpu" || !st.Fallback || !strings.Contains(st.FallbackReason, "the vulkan runtime failed to start: runtime exited: it exited with code 3: ggml_vulkan: no Vulkan devices found") {
		t.Fatalf("state %+v", st)
	}
	if !warned.Load() {
		t.Error("the fallback must be logged as a warning")
	}
}

func TestSupervisorReportsWhyTheOnlyLaunchFails(t *testing.T) {
	t.Parallel()
	s := fastSupervisor(fakeLaunch(t, "cpu", "fail"))
	s.Backoff = func(int) time.Duration { return time.Hour }
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.Run(ctx); close(done) }()
	st := waitState(t, s, func(st State) bool { return st.State == StateFailed })
	if !strings.Contains(st.LastError, "runtime exited: it exited with code 3: ggml_vulkan: no Vulkan devices found") {
		t.Fatalf("last error %q", st.LastError)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run must return when its context ends, even mid-backoff")
	}
}
