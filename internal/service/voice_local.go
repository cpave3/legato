package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/crispasr"
)

// Errors of the local backend, in the operator's words.
var (
	ErrLocalVoiceNotSetUp   = errors.New("local transcription is not set up: run legato voice setup, or Set up local transcription in Settings")
	ErrLocalVoiceLoading    = errors.New("the model is still loading: try again in a moment")
	ErrLocalVoiceSettingUp  = errors.New("local transcription is being set up")
	ErrLocalVoiceNotRunning = errors.New("the local transcription runtime is not running in any Legato process")
	// ErrLocalVoiceChoice is a model, quantisation or accelerator with no
	// pinned build.
	ErrLocalVoiceChoice = errors.New("cannot set that up")
)

// LocalVoiceOptions configures local transcription.
type LocalVoiceOptions struct {
	// Root holds the runtime, the models and the state shared by Legato's
	// processes: <data_dir>/voice.
	Root string
	// Voice is the voice configuration this process started with; the
	// runtime runs what it names (its settings take a restart).
	Voice config.VoiceConfig
	// Settings is the voice configuration now, read for setup and status;
	// Voice when nil.
	Settings func(ctx context.Context) config.VoiceConfig
	// Machine is this machine (crispasr.HostMachine when zero); Catalog
	// what may be installed (crispasr.Pinned when zero).
	Machine crispasr.Machine
	Catalog *crispasr.Catalog
	Fetcher *crispasr.Fetcher
	// Supervise adjusts each supervisor before it runs (tests shorten its
	// waits).
	Supervise func(*crispasr.Supervisor)
	// Logf is Legato's log; log.Printf when nil.
	Logf func(format string, args ...any)
	// Poll is how often a process that does not run the runtime tries to
	// take it over, and a runtime not set up looks again; 10s when 0.
	Poll time.Duration
}

// LocalVoice is the local transcription backend: Cohere Transcribe 2 in a
// CrispASR server that Legato downloads (Setup), runs (Run) and removes
// (Remove). One process per data folder runs the server, the one holding
// <root>/runtime.lock; every process transcribes with it through the
// address it keeps in <root>/server.json.
type LocalVoice struct {
	opts      LocalVoiceOptions
	installer *crispasr.Installer

	mu       sync.Mutex
	setup    LocalVoiceSetup
	cancel   context.CancelFunc // of a setup in progress
	poke     chan struct{}      // tells Run to look at the install again
	running  *crispasr.Supervisor
	removing bool
}

// NewLocalVoice makes the local backend. Nothing runs until Run.
func NewLocalVoice(opts LocalVoiceOptions) *LocalVoice {
	if opts.Machine.OS == "" {
		opts.Machine = crispasr.HostMachine()
	}
	if opts.Catalog == nil {
		opts.Catalog = &crispasr.Pinned
	}
	if opts.Fetcher == nil {
		opts.Fetcher = &crispasr.Fetcher{}
	}
	if opts.Logf == nil {
		opts.Logf = log.Printf
	}
	if opts.Poll <= 0 {
		opts.Poll = 10 * time.Second
	}
	return &LocalVoice{
		opts:      opts,
		installer: &crispasr.Installer{Root: opts.Root, Catalog: *opts.Catalog, Fetcher: opts.Fetcher},
		poke:      make(chan struct{}, 1),
	}
}

// LocalVoiceChoice is what to set up or run; an empty field takes the
// configuration's value, then what was set up last, then the default.
type LocalVoiceChoice struct {
	Model       string `json:"model,omitempty"`
	Quant       string `json:"quant,omitempty"`
	Accelerator string `json:"accelerator,omitempty"`
}

// LocalVoicePlan is a choice resolved to files: the model, the runtime
// build for the accelerator and, on a GPU, the CPU build to fall back to.
type LocalVoicePlan struct {
	Model       string `json:"model"`
	Quant       string `json:"quant"`
	Accelerator string `json:"accelerator"`
	// Requested is the accelerator asked for (auto, or one named).
	Requested string             `json:"requested"`
	Runtime   crispasr.Asset     `json:"-"`
	CPU       *crispasr.Asset    `json:"-"`
	File      crispasr.ModelFile `json:"-"`
	// Download is how many bytes the plan's files take.
	Download int64 `json:"download_bytes"`
}

// installed is what the last setup put on disk, for the runtime to run
// when the configuration names nothing.
type installed struct {
	Model       string `json:"model"`
	Quant       string `json:"quant"`
	Accelerator string `json:"accelerator"`
}

func (l *LocalVoice) settings(ctx context.Context) config.VoiceConfig {
	if l.opts.Settings != nil {
		return l.opts.Settings(ctx)
	}
	return l.opts.Voice
}

func (l *LocalVoice) lastInstalled() installed {
	var in installed
	if raw, err := os.ReadFile(filepath.Join(l.opts.Root, "installed.json")); err == nil {
		_ = json.Unmarshal(raw, &in)
	}
	return in
}

// Plan resolves a choice against v and the last setup. auto is resolved
// on this machine; with auto and no model named, the 2B model goes with a
// GPU and Nano with a CPU.
func (l *LocalVoice) Plan(v config.VoiceConfig, c LocalVoiceChoice) (LocalVoicePlan, error) {
	last := l.lastInstalled()
	pick := func(vals ...string) string {
		for _, s := range vals {
			if s = strings.TrimSpace(s); s != "" {
				return s
			}
		}
		return ""
	}
	requested := pick(c.Accelerator, v.Local.Accelerator, last.Accelerator, string(crispasr.AcceleratorAuto))
	accel := crispasr.Accelerator(requested)
	if accel == crispasr.AcceleratorAuto {
		accel = crispasr.DetectAccelerator(l.opts.Machine)
	}
	model := pick(c.Model, v.Local.Model)
	if model == "" && last.Accelerator == string(accel) {
		model = last.Model
	}
	if model == "" {
		model = crispasr.DefaultModel(accel)
	}
	quant := pick(c.Quant, v.Local.Quant, last.Quant, crispasr.DefaultQuant)
	file, err := l.opts.Catalog.Model(model, quant)
	if err != nil {
		return LocalVoicePlan{}, err
	}
	host := l.opts.Machine.Host()
	rt, err := l.opts.Catalog.Runtime(host, accel)
	if err != nil {
		return LocalVoicePlan{}, err
	}
	p := LocalVoicePlan{Model: model, Quant: file.Quant, Accelerator: string(accel), Requested: requested, Runtime: rt, File: file, Download: rt.Size + file.Size}
	if accel.GPU() {
		if cpu, err := l.opts.Catalog.Runtime(host, crispasr.AcceleratorCPU); err == nil {
			p.CPU = &cpu
			if cpu.Name != rt.Name {
				p.Download += cpu.Size
			}
		}
	}
	return p, nil
}

// files are what the plan downloads, none done yet.
func (p LocalVoicePlan) files() []crispasr.Progress {
	files := []crispasr.Progress{{Name: p.Runtime.Name, Total: p.Runtime.Size}}
	if p.CPU != nil && p.CPU.Name != p.Runtime.Name {
		files = append(files, crispasr.Progress{Name: p.CPU.Name, Total: p.CPU.Size})
	}
	return append(files, crispasr.Progress{Name: p.File.Name, Total: p.File.Size})
}

// LocalVoiceSetup is how a setup stands: the step, each file's progress,
// and its end.
type LocalVoiceSetup struct {
	Running bool                `json:"running"`
	Step    string              `json:"step,omitempty"`
	Files   []crispasr.Progress `json:"files,omitempty"`
	Plan    *LocalVoicePlan     `json:"plan,omitempty"`
	Error   string              `json:"error,omitempty"`
	Done    bool                `json:"done,omitempty"`
}

// Done of Total bytes across the setup's files.
func (s LocalVoiceSetup) Bytes() (done, total int64) {
	for _, f := range s.Files {
		done += f.Done
		total += f.Total
	}
	return done, total
}

// Setup downloads, checks and installs what c (with the settings now)
// resolves to, calling progress as it goes. Only one setup runs at a time
// on a data folder; another is refused with ErrLocalVoiceSettingUp.
func (l *LocalVoice) Setup(ctx context.Context, c LocalVoiceChoice, progress func(LocalVoiceSetup)) (LocalVoicePlan, error) {
	plan, err := l.Plan(l.settings(ctx), c)
	if err != nil {
		return plan, fmt.Errorf("%w: %w", ErrLocalVoiceChoice, err)
	}
	if err := os.MkdirAll(l.opts.Root, 0o700); err != nil {
		return plan, err
	}
	release, err := lockFile(filepath.Join(l.opts.Root, "setup.lock"))
	if err != nil {
		return plan, ErrLocalVoiceSettingUp
	}
	defer release()

	state := LocalVoiceSetup{Running: true, Plan: &plan, Files: plan.files()}
	var mu sync.Mutex
	tell := func(f func(*LocalVoiceSetup)) {
		mu.Lock()
		f(&state)
		snap := state
		snap.Files = append([]crispasr.Progress(nil), state.Files...)
		mu.Unlock()
		if progress != nil {
			progress(snap)
		}
	}
	onFile := func(p crispasr.Progress) {
		tell(func(s *LocalVoiceSetup) {
			for i := range s.Files {
				if s.Files[i].Name == p.Name {
					s.Files[i].Done = p.Done
				}
			}
		})
	}
	tell(func(s *LocalVoiceSetup) { s.Step = "Downloading the " + plan.Accelerator + " runtime" })
	if _, err := l.installer.InstallRuntime(ctx, plan.Runtime, onFile); err != nil {
		return plan, fmt.Errorf("installing the runtime: %w", err)
	}
	if plan.CPU != nil && plan.CPU.Name != plan.Runtime.Name {
		tell(func(s *LocalVoiceSetup) { s.Step = "Downloading the CPU runtime, to fall back to" })
		if _, err := l.installer.InstallRuntime(ctx, *plan.CPU, onFile); err != nil {
			return plan, fmt.Errorf("installing the CPU runtime: %w", err)
		}
	}
	tell(func(s *LocalVoiceSetup) { s.Step = "Downloading " + plan.File.Name })
	if _, err := l.installer.InstallModel(ctx, plan.File, onFile); err != nil {
		return plan, fmt.Errorf("installing the model: %w", err)
	}
	if err := writeJSONFile(filepath.Join(l.opts.Root, "installed.json"), installed{Model: plan.Model, Quant: plan.Quant, Accelerator: plan.Accelerator}); err != nil {
		return plan, err
	}
	tell(func(s *LocalVoiceSetup) { s.Step, s.Running, s.Done = "Set up", false, true })
	l.wake()
	return plan, nil
}

// StartSetup runs Setup in the background; SetupState follows it. A setup
// already running in this process is refused.
func (l *LocalVoice) StartSetup(c LocalVoiceChoice) error {
	l.mu.Lock()
	if l.setup.Running {
		l.mu.Unlock()
		return ErrLocalVoiceSettingUp
	}
	if _, err := l.Plan(l.settings(context.Background()), c); err != nil {
		l.mu.Unlock()
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	l.cancel = cancel
	l.setup = LocalVoiceSetup{Running: true, Step: "Starting"}
	l.mu.Unlock()
	go func() {
		defer cancel()
		_, err := l.Setup(ctx, c, func(s LocalVoiceSetup) {
			l.mu.Lock()
			l.setup = s
			l.mu.Unlock()
		})
		l.mu.Lock()
		defer l.mu.Unlock()
		l.cancel = nil
		l.setup.Running = false
		if err != nil {
			l.setup.Error = err.Error()
			l.setup.Done = false
			l.opts.Logf("[voice local] setup failed: %v", err)
		}
	}()
	return nil
}

// SetupState is the last setup this process ran or runs.
func (l *LocalVoice) SetupState() LocalVoiceSetup {
	l.mu.Lock()
	defer l.mu.Unlock()
	s := l.setup
	s.Files = append([]crispasr.Progress(nil), l.setup.Files...)
	return s
}

// Remove stops a setup in progress and the runtime this process runs, and
// deletes the runtime and the models. A runtime another process runs
// stops when it next finds its files gone.
func (l *LocalVoice) Remove(ctx context.Context) (freed int64, err error) {
	l.mu.Lock()
	if l.cancel != nil {
		l.cancel()
	}
	l.removing = true
	l.mu.Unlock()
	defer func() {
		l.mu.Lock()
		l.removing = false
		l.mu.Unlock()
		l.wake()
	}()
	l.wake()
	// The runtime stops before its files go.
	deadline := time.Now().Add(10 * time.Second)
	for l.isRunning() && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	freed = l.installer.DiskUsage()
	if err := l.installer.Remove(); err != nil {
		return 0, err
	}
	_ = os.Remove(filepath.Join(l.opts.Root, "installed.json"))
	l.mu.Lock()
	l.setup = LocalVoiceSetup{}
	l.mu.Unlock()
	l.opts.Logf("[voice local] removed local transcription, freeing %d MB", freed>>20)
	return freed, nil
}

func (l *LocalVoice) isRunning() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.running != nil
}

func (l *LocalVoice) wake() {
	select {
	case l.poke <- struct{}{}:
	default:
	}
}

// serverState is what the process running the server tells the others,
// in <root>/server.json.
type serverState struct {
	PID         int    `json:"pid"`
	State       string `json:"state"`
	URL         string `json:"url,omitempty"`
	Model       string `json:"model"`
	Quant       string `json:"quant"`
	Accelerator string `json:"accelerator"`
	Fallback    bool   `json:"fallback,omitempty"`
	Why         string `json:"fallback_reason,omitempty"`
	LastError   string `json:"last_error,omitempty"`
}

func (l *LocalVoice) serverFile() string { return filepath.Join(l.opts.Root, "server.json") }

// Run runs the server while ctx lasts, in the one process that holds the
// runtime lock; the others wait to take over. It is started at Legato's
// start when voice.backend is local, so the model is loaded before the
// first dictation rather than during it.
func (l *LocalVoice) Run(ctx context.Context) {
	if err := os.MkdirAll(l.opts.Root, 0o700); err != nil {
		l.opts.Logf("[voice local] %v", err)
		return
	}
	var release func()
	waiting := false
	for release == nil {
		r, err := lockFile(filepath.Join(l.opts.Root, "runtime.lock"))
		if err == nil {
			release = r
			break
		}
		if !waiting {
			l.opts.Logf("[voice local] another Legato process runs the runtime; taking over when it stops")
			waiting = true
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(l.opts.Poll):
		}
	}
	defer release()
	defer os.Remove(l.serverFile())
	for ctx.Err() == nil {
		l.runPlan(ctx)
	}
}

// runPlan runs what is set up until ctx ends, the install changes or it
// is not set up; then returns.
func (l *LocalVoice) runPlan(ctx context.Context) {
	plan, launches, err := l.launches()
	if err != nil {
		l.writeServer(serverState{PID: os.Getpid(), State: "not_set_up", LastError: err.Error(), Model: plan.Model, Quant: plan.Quant, Accelerator: plan.Accelerator})
		select {
		case <-ctx.Done():
		case <-l.poke:
		case <-time.After(l.opts.Poll):
		}
		return
	}
	sup := &crispasr.Supervisor{Launches: launches, Logf: l.opts.Logf, PIDFile: filepath.Join(l.opts.Root, "server.pid")}
	if l.opts.Supervise != nil {
		l.opts.Supervise(sup)
	}
	runCtx, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	l.mu.Lock()
	l.running = sup
	l.mu.Unlock()
	go func() { sup.Run(runCtx); close(done) }()
	defer func() {
		stop()
		<-done
		l.mu.Lock()
		l.running = nil
		l.mu.Unlock()
	}()
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	check := time.NewTicker(l.opts.Poll)
	defer check.Stop()
	var last serverState
	for {
		if now := serverStateOf(sup.State(), plan, launches); now != last {
			l.writeServer(now)
			last = now
		}
		select {
		case <-ctx.Done():
			return
		case <-l.poke:
			// A setup or removal here: run the files again from the top.
			if l.changed(plan) {
				return
			}
		case <-check.C:
			// Files removed by another process.
			if !l.setUp(plan) {
				return
			}
		case <-tick.C:
		}
	}
}

// changed reports whether what this process would run is no longer plan.
func (l *LocalVoice) changed(plan LocalVoicePlan) bool {
	again, _, err := l.launches()
	return err != nil || again.Runtime != plan.Runtime || again.File != plan.File
}

// serverStateOf is the supervisor's state as server.json tells it, with
// the CPU fallback's model and accelerator once it runs.
func serverStateOf(st crispasr.State, plan LocalVoicePlan, launches []crispasr.Launch) serverState {
	now := serverState{PID: os.Getpid(), State: st.State, URL: st.URL, Model: plan.Model, Quant: plan.Quant, Accelerator: plan.Accelerator, Fallback: st.Fallback, Why: st.FallbackReason, LastError: st.LastError}
	if st.Fallback && len(launches) > 1 {
		now.Accelerator = "cpu"
		now.Model = launchModel(launches[len(launches)-1], plan)
	}
	return now
}

func launchModel(lc crispasr.Launch, plan LocalVoicePlan) string {
	if strings.Contains(filepath.Base(lc.Model), "nano") {
		return crispasr.ModelTranscribe2Nano
	}
	return plan.Model
}

// launches are what this process runs for its start configuration and
// what is set up: the plan's build, and on a GPU the CPU build after it,
// with Nano when it is set up too (the 2B model runs at about real time on
// a CPU), else the same model.
func (l *LocalVoice) launches() (LocalVoicePlan, []crispasr.Launch, error) {
	plan, err := l.Plan(l.opts.Voice, LocalVoiceChoice{})
	if err != nil {
		return plan, nil, err
	}
	l.mu.Lock()
	removing := l.removing
	l.mu.Unlock()
	if removing {
		return plan, nil, ErrLocalVoiceNotSetUp
	}
	bin, err := l.installer.Binary(plan.Runtime)
	if err != nil {
		return plan, nil, ErrLocalVoiceNotSetUp
	}
	model, err := l.installer.ModelPath(plan.File)
	if err != nil {
		return plan, nil, ErrLocalVoiceNotSetUp
	}
	lang := l.opts.Voice.LanguageCode()
	accel := crispasr.Accelerator(plan.Accelerator)
	first := crispasr.Launch{Binary: bin, Model: model, Language: lang, Threads: voiceThreads(accel), NoGPU: !accel.GPU(), Label: plan.Accelerator}
	launches := []crispasr.Launch{first}
	if plan.CPU != nil {
		if cpuBin, err := l.installer.Binary(*plan.CPU); err == nil {
			cpuModel := model
			if nano, err := l.opts.Catalog.Model(crispasr.ModelTranscribe2Nano, plan.Quant); err == nil {
				if p, err := l.installer.ModelPath(nano); err == nil {
					cpuModel = p
				}
			}
			launches = append(launches, crispasr.Launch{Binary: cpuBin, Model: cpuModel, Language: lang, Threads: voiceThreads(crispasr.AcceleratorCPU), NoGPU: true, Label: "cpu"})
		}
	}
	return plan, launches, nil
}

// setUp is a cheap look at whether plan's files are on disk.
func (l *LocalVoice) setUp(plan LocalVoicePlan) bool {
	return l.installer.HasRuntime(plan.Runtime) && l.installer.HasModel(plan.File)
}

// startPlanSetUp is whether what this process would run is on disk.
func (l *LocalVoice) startPlanSetUp() bool {
	plan, err := l.Plan(l.opts.Voice, LocalVoiceChoice{})
	return err == nil && l.setUp(plan)
}

// voiceThreads is the CPU threads a server gets: half the machine's, from
// 2 to 8; 4 when a GPU does the work.
func voiceThreads(accel crispasr.Accelerator) int {
	if accel.GPU() {
		return 4
	}
	return min(max(runtime.NumCPU()/2, 2), 8)
}

func (l *LocalVoice) writeServer(s serverState) {
	if err := writeJSONFile(l.serverFile(), s); err != nil {
		l.opts.Logf("[voice local] %v", err)
	}
}

// server reads the running server's state, from whichever process runs
// it; ErrLocalVoiceNotRunning when none does.
func (l *LocalVoice) server() (serverState, error) {
	var s serverState
	raw, err := os.ReadFile(l.serverFile())
	if err != nil {
		return s, ErrLocalVoiceNotRunning
	}
	if err := json.Unmarshal(raw, &s); err != nil || s.PID <= 0 || syscall.Kill(s.PID, 0) != nil {
		return serverState{}, ErrLocalVoiceNotRunning
	}
	return s, nil
}

// ready is the server's address, or why it cannot transcribe now.
func (l *LocalVoice) ready() (string, error) {
	s, err := l.server()
	if err != nil {
		if !l.startPlanSetUp() {
			return "", ErrLocalVoiceNotSetUp
		}
		return "", err
	}
	switch s.State {
	case crispasr.StateReady:
		return s.URL, nil
	case crispasr.StateStarting:
		return "", ErrLocalVoiceLoading
	case "not_set_up":
		return "", ErrLocalVoiceNotSetUp
	}
	if s.LastError != "" {
		return "", errors.New(s.LastError)
	}
	return "", fmt.Errorf("the local transcription runtime is %s", s.State)
}

// Transcribe sends the audio to the running server.
func (l *LocalVoice) Transcribe(ctx context.Context, pcm []byte, sampleRate int) (string, error) {
	url, err := l.ready()
	if err != nil {
		return "", err
	}
	return (&crispasr.Client{BaseURL: url}).Transcribe(ctx, pcm, sampleRate, l.opts.Voice.LanguageCode())
}

// Probe asks the running server's health.
func (l *LocalVoice) Probe(ctx context.Context) error {
	url, err := l.ready()
	if err != nil {
		return err
	}
	return (&crispasr.Client{BaseURL: url}).Health(ctx)
}

// Info says what runs, or would, and how it stands.
func (l *LocalVoice) Info(ctx context.Context) TranscriptionInfo {
	info := TranscriptionInfo{Backend: config.VoiceBackendLocal}
	plan, err := l.Plan(l.opts.Voice, LocalVoiceChoice{})
	if err == nil {
		info.Model, info.Quant, info.Accelerator = plan.Model, plan.Quant, plan.Accelerator
	}
	s, serr := l.server()
	switch {
	case serr == nil && s.State != "not_set_up":
		info.State, info.Model, info.Quant, info.Accelerator, info.Fallback = s.State, s.Model, s.Quant, s.Accelerator, s.Fallback
		if s.State != crispasr.StateReady {
			info.Detail = s.LastError
		}
		if s.Fallback {
			info.Detail = "the GPU runtime failed to start, so the CPU runs it: " + s.Why
		}
	default:
		if !l.startPlanSetUp() {
			info.State, info.Detail = "not_set_up", ErrLocalVoiceNotSetUp.Error()
			if err != nil {
				info.Detail = err.Error()
			}
		} else {
			info.State, info.Detail = crispasr.StateStopped, ErrLocalVoiceNotRunning.Error()
		}
	}
	return info
}

// LocalVoiceStatus is GET /api/voice/local: what the settings now would
// set up, what is on disk, the setup in progress and the runtime.
type LocalVoiceStatus struct {
	// Active is whether this process transcribes with the local backend
	// (voice.backend was local at its start).
	Active bool              `json:"active"`
	Plan   *LocalVoicePlan   `json:"plan,omitempty"`
	Error  string            `json:"plan_error,omitempty"`
	Ready  bool              `json:"installed"`
	Disk   int64             `json:"disk_bytes"`
	Setup  LocalVoiceSetup   `json:"setup"`
	Info   TranscriptionInfo `json:"runtime"`
}

// Status is the local backend for Settings and the CLI. active says
// whether this process started with voice.backend local.
func (l *LocalVoice) Status(ctx context.Context, active bool) LocalVoiceStatus {
	out := LocalVoiceStatus{Active: active, Disk: l.installer.DiskUsage(), Setup: l.SetupState(), Info: l.Info(ctx)}
	if plan, err := l.Plan(l.settings(ctx), LocalVoiceChoice{}); err == nil {
		out.Plan = &plan
		out.Ready = l.setUp(plan)
	} else {
		out.Error = err.Error()
	}
	return out
}

// lockFile takes an exclusive lock on path without waiting.
func lockFile(path string) (func(), error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, err
	}
	var once sync.Once
	return func() {
		once.Do(func() { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN); f.Close() })
	}, nil
}

func writeJSONFile(path string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
