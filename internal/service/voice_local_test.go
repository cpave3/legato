package service

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/crispasr"
	"github.com/cpave3/legato/internal/engine/crispasr/crispasrtest"
)

func hexSum(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

// runtimeTarball is a runtime whose crispasr runs this test binary as the
// fake server in mode.
func runtimeTarball(t *testing.T, dir, mode string) []byte {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	script := crispasrtest.Script(exe, mode)
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	_ = tw.WriteHeader(&tar.Header{Name: dir + "/", Typeflag: tar.TypeDir, Mode: 0o755})
	_ = tw.WriteHeader(&tar.Header{Name: dir + "/crispasr", Typeflag: tar.TypeReg, Mode: 0o755, Size: int64(len(script))})
	_, _ = tw.Write([]byte(script))
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

// voiceCatalog serves a catalog of fake runtimes and models: the cpu
// runtime serves, the cuda one serves or fails (gpuMode).
type voiceCatalog struct {
	catalog *crispasr.Catalog
	mu      sync.Mutex
	bodies  map[string][]byte
}

func newVoiceCatalog(t *testing.T, gpuMode string) *voiceCatalog {
	t.Helper()
	vc := &voiceCatalog{bodies: map[string][]byte{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		vc.mu.Lock()
		body, ok := vc.bodies[r.URL.Path]
		vc.mu.Unlock()
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)
	cat := &crispasr.Catalog{Release: "v9", RuntimeBase: srv.URL + "/rel", ModelBase: srv.URL, Runtimes: map[string]crispasr.Asset{}}
	for key, mode := range map[string]string{"cpu": "ok", "cuda": gpuMode} {
		dir := "crispasr-" + key
		tgz := runtimeTarball(t, dir, mode)
		vc.bodies["/rel/v9/"+dir+".tar.gz"] = tgz
		cat.Runtimes["linux/amd64/"+key] = crispasr.Asset{Name: dir + ".tar.gz", Size: int64(len(tgz)), SHA256: hexSum(tgz), Dir: dir}
	}
	for _, model := range []string{crispasr.ModelTranscribe2, crispasr.ModelTranscribe2Nano} {
		for _, q := range []string{"q8_0", "q4_k"} {
			body := []byte("gguf " + model + " " + q)
			name := model + "-" + q + ".gguf"
			vc.bodies["/org/"+model+"/resolve/rev/"+name] = body
			cat.Models = append(cat.Models, crispasr.ModelFile{Model: model, Quant: q, Repo: "org/" + model, Revision: "rev", Name: name, Size: int64(len(body)), SHA256: hexSum(body)})
		}
	}
	vc.catalog = cat
	return vc
}

func (vc *voiceCatalog) tamper(path string, body []byte) {
	vc.mu.Lock()
	vc.bodies[path] = body
	vc.mu.Unlock()
}

func voiceMachine(nvidia bool) crispasr.Machine {
	return crispasr.Machine{OS: "linux", Arch: "amd64",
		Exists:   func(p string) bool { return nvidia && p == "/proc/driver/nvidia/version" },
		Glob:     func(string) []string { return nil },
		ReadFile: func(string) ([]byte, error) { return []byte("flags : avx2"), nil },
	}
}

func newTestLocalVoice(t *testing.T, root string, vc *voiceCatalog, nvidia bool, voice config.VoiceConfig) *LocalVoice {
	t.Helper()
	return NewLocalVoice(LocalVoiceOptions{
		Root: root, Voice: voice, Machine: voiceMachine(nvidia), Catalog: vc.catalog,
		Fetcher: &crispasr.Fetcher{Attempts: 2, Pause: func(int) time.Duration { return time.Millisecond }},
		Supervise: func(s *crispasr.Supervisor) {
			s.HealthEvery, s.StartTimeout = 50*time.Millisecond, 10*time.Second
			s.Backoff = func(int) time.Duration { return 10 * time.Millisecond }
		},
		Logf: func(string, ...any) {}, Poll: 50 * time.Millisecond,
	})
}

func localVoiceConfig() config.VoiceConfig {
	return config.VoiceConfig{Enabled: true, Backend: config.VoiceBackendLocal}
}

func TestLocalVoicePlanDefaultsByAccelerator(t *testing.T) {
	t.Parallel()
	vc := newVoiceCatalog(t, "ok")
	cpu := newTestLocalVoice(t, t.TempDir(), vc, false, localVoiceConfig())
	p, err := cpu.Plan(localVoiceConfig(), LocalVoiceChoice{})
	if err != nil {
		t.Fatal(err)
	}
	if p.Model != crispasr.ModelTranscribe2Nano || p.Accelerator != "cpu" || p.Quant != "q8_0" || p.CPU != nil || p.Requested != "auto" {
		t.Errorf("cpu plan %+v", p)
	}
	gpu := newTestLocalVoice(t, t.TempDir(), vc, true, localVoiceConfig())
	p, err = gpu.Plan(localVoiceConfig(), LocalVoiceChoice{})
	if err != nil {
		t.Fatal(err)
	}
	if p.Model != crispasr.ModelTranscribe2 || p.Accelerator != "cuda" || p.CPU == nil || p.CPU.Dir != "crispasr-cpu" {
		t.Errorf("gpu plan %+v", p)
	}
	if p.Download != p.Runtime.Size+p.CPU.Size+p.File.Size {
		t.Errorf("download %d", p.Download)
	}
	// Named values win: the choice, then the configuration.
	cfg := localVoiceConfig()
	cfg.Local = config.VoiceLocalConfig{Model: "transcribe-2-nano", Quant: "q4_k"}
	p, _ = gpu.Plan(cfg, LocalVoiceChoice{})
	if p.Model != crispasr.ModelTranscribe2Nano || p.Quant != "q4_k" || p.Accelerator != "cuda" {
		t.Errorf("configured %+v", p)
	}
	p, _ = gpu.Plan(cfg, LocalVoiceChoice{Model: "transcribe-2", Accelerator: "cpu"})
	if p.Model != crispasr.ModelTranscribe2 || p.Accelerator != "cpu" || p.Requested != "cpu" {
		t.Errorf("chosen %+v", p)
	}
	if _, err := gpu.Plan(cfg, LocalVoiceChoice{Accelerator: "metal"}); err == nil {
		t.Error("no metal build for linux")
	}
}

func TestLocalVoiceSetsUpRunsTranscribesAndRemoves(t *testing.T) {
	t.Parallel()
	vc := newVoiceCatalog(t, "ok")
	root := filepath.Join(t.TempDir(), "voice")
	lv := newTestLocalVoice(t, root, vc, false, localVoiceConfig())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	if _, err := lv.Transcribe(ctx, []byte{0, 0}, 16000); !errors.Is(err, ErrLocalVoiceNotSetUp) {
		t.Fatalf("before setup: %v", err)
	}
	if !strings.Contains(ErrLocalVoiceNotSetUp.Error(), "run legato voice setup") {
		t.Fatal("the error says what to do")
	}
	if info := lv.Info(ctx); info.State != "not_set_up" || info.Model != crispasr.ModelTranscribe2Nano {
		t.Fatalf("info before setup %+v", info)
	}

	runDone := make(chan struct{})
	go func() { lv.Run(ctx); close(runDone) }()

	var steps []LocalVoiceSetup
	plan, err := lv.Setup(ctx, LocalVoiceChoice{}, func(s LocalVoiceSetup) { steps = append(steps, s) })
	if err != nil {
		t.Fatal(err)
	}
	last := steps[len(steps)-1]
	done, total := last.Bytes()
	if !last.Done || last.Running || done != total || total != plan.Download {
		t.Fatalf("last progress %+v (%d/%d)", last, done, total)
	}

	deadline := time.Now().Add(15 * time.Second)
	var text string
	for time.Now().Before(deadline) {
		if text, err = lv.Transcribe(ctx, []byte{0, 0}, 16000); err == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err != nil || text != "fake en" {
		t.Fatalf("transcribe: %q %v", text, err)
	}
	if err := lv.Probe(ctx); err != nil {
		t.Fatalf("probe: %v", err)
	}
	info := lv.Info(ctx)
	if info.Backend != "local" || info.State != crispasr.StateReady || info.Model != crispasr.ModelTranscribe2Nano || info.Quant != "q8_0" || info.Accelerator != "cpu" {
		t.Fatalf("info %+v", info)
	}

	// Another process on the data folder transcribes with the same server.
	other := newTestLocalVoice(t, root, vc, false, localVoiceConfig())
	if text, err := other.Transcribe(ctx, []byte{0, 0}, 16000); err != nil || text != "fake en" {
		t.Fatalf("another process: %q %v", text, err)
	}
	st := other.Status(ctx, true)
	if !st.Ready || st.Disk <= 0 || st.Plan == nil || st.Info.State != crispasr.StateReady {
		t.Fatalf("status %+v", st)
	}

	freed, err := lv.Remove(ctx)
	if err != nil || freed <= 0 {
		t.Fatalf("remove: %d %v", freed, err)
	}
	if _, err := os.Stat(filepath.Join(root, "models")); !os.IsNotExist(err) {
		t.Error("models removed")
	}
	deadline = time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if _, err = lv.Transcribe(ctx, []byte{0, 0}, 16000); errors.Is(err, ErrLocalVoiceNotSetUp) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !errors.Is(err, ErrLocalVoiceNotSetUp) {
		t.Fatalf("after remove: %v", err)
	}
	cancel()
	<-runDone
}

func TestLocalVoiceSetupRefusesATamperedModel(t *testing.T) {
	t.Parallel()
	vc := newVoiceCatalog(t, "ok")
	vc.tamper("/org/transcribe-2-nano/resolve/rev/transcribe-2-nano-q8_0.gguf", []byte("gguf transcribe-2-nano EVIL"))
	root := filepath.Join(t.TempDir(), "voice")
	lv := newTestLocalVoice(t, root, vc, false, localVoiceConfig())
	_, err := lv.Setup(context.Background(), LocalVoiceChoice{}, nil)
	if !errors.Is(err, crispasr.ErrHashMismatch) {
		t.Fatalf("want a hash mismatch, got %v", err)
	}
	if lv.Status(context.Background(), true).Ready {
		t.Error("nothing tampered may count as set up")
	}
	if _, err := os.Stat(filepath.Join(root, "installed.json")); !os.IsNotExist(err) {
		t.Error("a failed setup records nothing")
	}
}

func TestLocalVoiceFallsBackToTheCPUWhenTheGPURuntimeFails(t *testing.T) {
	t.Parallel()
	vc := newVoiceCatalog(t, "fail")
	root := filepath.Join(t.TempDir(), "voice")
	lv := newTestLocalVoice(t, root, vc, true, localVoiceConfig())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	plan, err := lv.Setup(ctx, LocalVoiceChoice{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Accelerator != "cuda" || plan.Model != crispasr.ModelTranscribe2 {
		t.Fatalf("plan %+v", plan)
	}
	go lv.Run(ctx)
	deadline := time.Now().Add(15 * time.Second)
	var info TranscriptionInfo
	for time.Now().Before(deadline) {
		if info = lv.Info(ctx); info.State == crispasr.StateReady {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if info.State != crispasr.StateReady || !info.Fallback || info.Accelerator != "cpu" || info.Model != crispasr.ModelTranscribe2 {
		t.Fatalf("info %+v", info)
	}
	if !strings.Contains(info.Detail, "GPU runtime failed to start") || !strings.Contains(info.Detail, "no Vulkan devices found") {
		t.Errorf("detail %q", info.Detail)
	}
	if text, err := lv.Transcribe(ctx, []byte{0, 0}, 16000); err != nil || text != "fake en" {
		t.Fatalf("transcribe on the fallback: %q %v", text, err)
	}
}

func TestLocalVoiceStartSetupReportsProgress(t *testing.T) {
	t.Parallel()
	vc := newVoiceCatalog(t, "ok")
	lv := newTestLocalVoice(t, filepath.Join(t.TempDir(), "voice"), vc, false, localVoiceConfig())
	if err := lv.StartSetup(LocalVoiceChoice{Model: "bogus"}); err == nil {
		t.Fatal("an unknown model is refused before anything starts")
	}
	if err := lv.StartSetup(LocalVoiceChoice{Quant: "q4_k"}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	var s LocalVoiceSetup
	for time.Now().Before(deadline) {
		if s = lv.SetupState(); !s.Running {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !s.Done || s.Error != "" || s.Plan == nil || s.Plan.Quant != "q4_k" {
		t.Fatalf("setup %+v", s)
	}
}

func TestVoiceLocalSettingsMatchThePins(t *testing.T) {
	t.Parallel()
	quants := slices.DeleteFunc(slices.Clone(config.VoiceLocalQuants), func(s string) bool { return s == "" })
	slices.Sort(quants)
	if !slices.Equal(quants, crispasr.Pinned.Quants()) {
		t.Errorf("voice.local.quant offers %v, the pins %v", quants, crispasr.Pinned.Quants())
	}
	for _, m := range config.VoiceLocalModels[1:] {
		if _, err := crispasr.Pinned.Model(m, ""); err != nil {
			t.Errorf("voice.local.model %s: %v", m, err)
		}
	}
	for _, a := range config.VoiceLocalAccelerators[1:] {
		if !slices.Contains(crispasr.Accelerators(), crispasr.Accelerator(a)) {
			t.Errorf("voice.local.accelerator %s is unknown to crispasr", a)
		}
	}
}

func TestReeveVoiceSaysWhyLocalTranscriptionIsNotReady(t *testing.T) {
	t.Parallel()
	vc := newVoiceCatalog(t, "ok")
	cfg := readyVoiceConfig()
	cfg.Voice = localVoiceConfig()
	lv := newTestLocalVoice(t, filepath.Join(t.TempDir(), "voice"), vc, false, cfg.Voice)
	voice, _, _, _ := newReeveVoiceFixture(t, cfg, NewVoiceService(lv, nil, nil, VoiceServiceOptions{}))
	st, err := voice.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if st.Ready || st.Setting != "voice.backend" || !strings.Contains(st.Reason, "Local transcription isn't ready on tessitura: local transcription is not set up") {
		t.Fatalf("status %+v", st)
	}
	if st.Transcription.Backend != "local" || st.Transcription.State != "not_set_up" || st.Transcription.Model != crispasr.ModelTranscribe2Nano {
		t.Fatalf("transcription %+v", st.Transcription)
	}
}
