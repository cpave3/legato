package service

import (
	"context"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/whisper"
)

// TranscriptionBackend turns speech into text for dictation and hands-free
// voice. Two exist: WyomingBackend (a wyoming-faster-whisper server the
// operator runs) and LocalVoice (Cohere Transcribe 2, which Legato
// downloads and runs itself). voice.backend chooses, at start.
type TranscriptionBackend interface {
	// Transcribe turns 16-bit little-endian mono PCM at sampleRate into
	// text.
	Transcribe(ctx context.Context, pcm []byte, sampleRate int) (string, error)
	// Probe reports whether the backend would answer now; its error says
	// why not, in words the operator can act on.
	Probe(ctx context.Context) error
	// Info is what the backend is and how it stands, for the voice status
	// and Settings.
	Info(ctx context.Context) TranscriptionInfo
}

// TranscriptionInfo describes a backend. Model, Quant and Accelerator are
// the local backend's; State is ready, starting, not_set_up, failed or
// stopped for it, and empty for Wyoming, whose readiness is a probe.
type TranscriptionInfo struct {
	Backend     string `json:"backend"`
	Model       string `json:"model,omitempty"`
	Quant       string `json:"quant,omitempty"`
	Accelerator string `json:"accelerator,omitempty"`
	// Fallback is set when the GPU build failed to start and the CPU
	// build runs instead.
	Fallback bool   `json:"fallback,omitempty"`
	State    string `json:"state,omitempty"`
	Detail   string `json:"detail,omitempty"`
}

// WyomingBackend transcribes with a wyoming-faster-whisper server.
type WyomingBackend struct {
	client *whisper.Client
}

// NewWyomingBackend speaks Wyoming to the server at url (tcp://host:port,
// or host:port), asking for language: "en" when empty, none for "auto".
func NewWyomingBackend(url, language string) *WyomingBackend {
	c := whisper.NewClient(url)
	c.Language = language
	return &WyomingBackend{client: c}
}

// Transcribe sends the audio to the server.
func (w *WyomingBackend) Transcribe(ctx context.Context, pcm []byte, sampleRate int) (string, error) {
	return w.client.Transcribe(ctx, pcm, sampleRate)
}

// Probe asks the server to describe itself.
func (w *WyomingBackend) Probe(ctx context.Context) error { return w.client.Describe(ctx) }

// Info names the backend; the server's address stays out of it.
func (w *WyomingBackend) Info(context.Context) TranscriptionInfo {
	return TranscriptionInfo{Backend: config.VoiceBackendWyoming}
}
