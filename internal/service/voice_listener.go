package service

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/cpave3/legato/internal/engine/endofturn"
)

// A VoiceListener is an open microphone (LEG-1048): it hears turn after
// turn with no key to press, each ended by a pause, and gives each turn's
// text as soon as it is transcribed, while it goes on listening. A turn is
// transcribed speculatively at the 400 ms boundary, so the text is usually
// ready when the pause completes; speech that resumes drops that text. It
// is what a knowledge room listens with; the Reeve's VoiceSession keeps its
// own turn-taking (a key, a reply window, no listening while it speaks).

// What a listener says.
const (
	// VoiceSpeech: speech began.
	VoiceSpeech = "speech"
	// VoicePartial: the words so far of the turn being spoken.
	VoicePartial = "partial"
	// VoiceHeard: a turn's text.
	VoiceHeard = "heard"
	// VoiceFailed: a turn could not be transcribed.
	VoiceFailed = "failed"
)

// PCMTranscriber transcribes 16 kHz mono s16le PCM (VoiceService).
type PCMTranscriber interface {
	TranscribePCM(ctx context.Context, pcm []byte, sampleRate int) (string, error)
}

// VoiceListenerOptions are a listener's transcription and pause.
type VoiceListenerOptions struct {
	Transcription PCMTranscriber
	// Pause is the quiet that ends a turn (600 ms when 0).
	Pause time.Duration
	// Partials sends the words so far about once a second.
	Partials bool
}

// VoiceListenerEvent is something a listener says: its Kind, the text,
// and for a turn heard, when its speech ended and when its text was ready.
type VoiceListenerEvent struct {
	Kind      string
	Text      string
	SpeechEnd time.Time
	Ready     time.Time
}

// listenerJob is a transcription a listener asked for.
type listenerJob struct {
	kind      int
	turn, gen int
	text      string
	err       error
}

// listenerTurn is a turn that ended and waits for its text.
type listenerTurn struct {
	gen       int
	pcm       []byte
	speechEnd time.Time
	asked     bool // its own transcription was asked for
}

// VoiceListener is one open microphone. Audio, the transcriptions it
// starts and Close all go through its loop.
type VoiceListener struct {
	opts VoiceListenerOptions
	emit func(VoiceListenerEvent)
	in   chan any
	done chan struct{}
	// loopDone is closed when the loop has returned.
	loopDone chan struct{}
	once     sync.Once
	ctx      context.Context
	stop     context.CancelFunc

	det      *endofturn.Detector
	buf      []byte
	turn     int
	gen      int
	samples  int64
	started  bool
	busy     bool
	wantSpec bool
	spec     *listenerJob
	lastPart int64
	waiting  map[int]*listenerTurn
	order    []int
}

// NewVoiceListener starts listening; emit is told what it hears, from its
// loop, in order, and must not block for long.
func NewVoiceListener(opts VoiceListenerOptions, emit func(VoiceListenerEvent)) *VoiceListener {
	if opts.Pause <= 0 {
		opts.Pause = 600 * time.Millisecond
	}
	ctx, stop := context.WithCancel(context.Background())
	l := &VoiceListener{
		opts: opts, emit: emit, in: make(chan any, 1024), done: make(chan struct{}), loopDone: make(chan struct{}), ctx: ctx, stop: stop,
		det:     endofturn.New(endofturn.Config{SampleRate: voiceSampleRate, Pause: opts.Pause, NoSpeech: time.Hour}),
		waiting: map[int]*listenerTurn{},
	}
	go l.loop()
	return l
}

// listenerMaxWaiting is how many ended turns may wait for their text;
// past it the oldest is dropped. A frame is at most voiceMaxFrame, a
// second, as a voice session's.
const listenerMaxWaiting = 4

// Audio gives the listener a frame of 16 kHz mono s16le PCM. A frame over
// a second, or one that does not fit its queue, is dropped.
func (l *VoiceListener) Audio(pcm []byte) {
	if len(pcm) > voiceMaxFrame {
		return
	}
	select {
	case <-l.done:
	case l.in <- append([]byte(nil), pcm...):
	default:
	}
}

// Close stops listening and waits for the loop to stop, so nothing is
// said after it returns. It must not be called from emit.
func (l *VoiceListener) Close() {
	l.once.Do(func() {
		l.stop()
		close(l.done)
	})
	<-l.loopDone
}

func (l *VoiceListener) loop() {
	defer close(l.loopDone)
	for {
		select {
		case <-l.done:
			return
		case in := <-l.in:
			switch in := in.(type) {
			case []byte:
				l.onAudio(in)
			case listenerJob:
				l.onJob(in)
			}
		}
	}
}

func (l *VoiceListener) say(ev VoiceListenerEvent) {
	select {
	case <-l.done:
	default:
		l.emit(ev)
	}
}

func (l *VoiceListener) onAudio(pcm []byte) {
	l.buf = append(l.buf, pcm...)
	if l.started {
		// The turn's length, for its partial words, counts from speech.
		l.samples += int64(len(pcm) / 2)
	}
	for _, ev := range l.det.Write(pcm) {
		switch ev.Kind {
		case endofturn.SpeechStarted:
			l.started = true
			l.samples, l.lastPart = 0, 0
			l.say(VoiceListenerEvent{Kind: VoiceSpeech})
		case endofturn.NoSpeech:
			// An open microphone waits for speech as long as it is open.
			l.det.Reset()
		case endofturn.Boundary:
			l.wantSpec = true
		case endofturn.Resumed:
			l.gen++
			l.spec, l.wantSpec = nil, false
		case endofturn.TurnEnded:
			l.endTurn(time.Now().Add(-ev.Silence))
		}
	}
	if !l.started {
		// Quiet before any speech is not kept: a turn starts with speech.
		keep := 32 * 300 // the last 300 ms, the speech's onset
		if len(l.buf) > keep*2 {
			l.buf = append(l.buf[:0], l.buf[len(l.buf)-keep:]...)
		}
	}
	l.next()
}

// endTurn ends the turn being spoken: its text is the speculative one
// when that still covers it, else it is transcribed; listening goes on.
func (l *VoiceListener) endTurn(speechEnd time.Time) {
	if l.started {
		if l.spec != nil && l.spec.gen == l.gen && l.spec.err == nil {
			l.heard(l.spec.text, speechEnd)
		} else {
			if len(l.order) >= listenerMaxWaiting {
				l.say(VoiceListenerEvent{Kind: VoiceFailed, Text: "a turn was dropped: transcription is behind"})
				l.forget(l.order[0])
			}
			l.waiting[l.turn] = &listenerTurn{gen: l.gen, pcm: l.buf, speechEnd: speechEnd}
			l.order = append(l.order, l.turn)
		}
	}
	l.turn++
	l.gen, l.buf, l.samples, l.started = 0, nil, 0, false
	l.spec, l.wantSpec, l.lastPart = nil, false, 0
	l.det.Reset()
}

func (l *VoiceListener) heard(text string, speechEnd time.Time) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	l.say(VoiceListenerEvent{Kind: VoiceHeard, Text: text, SpeechEnd: speechEnd, Ready: time.Now()})
}

func (l *VoiceListener) onJob(job listenerJob) {
	l.busy = false
	switch job.kind {
	case transcribePartial:
		if job.turn == l.turn && job.err == nil && job.text != "" {
			l.say(VoiceListenerEvent{Kind: VoicePartial, Text: job.text})
		}
	case transcribeSpeculative:
		if job.turn == l.turn && job.gen == l.gen {
			l.spec = &job
		} else if w := l.waiting[job.turn]; w != nil && w.gen == job.gen && job.err == nil {
			l.heard(job.text, w.speechEnd)
			l.forget(job.turn)
		}
	case transcribeFinal:
		if w := l.waiting[job.turn]; w != nil {
			if job.err != nil {
				l.say(VoiceListenerEvent{Kind: VoiceFailed, Text: job.err.Error()})
			} else {
				l.heard(job.text, w.speechEnd)
			}
			l.forget(job.turn)
		}
	}
	l.next()
}

func (l *VoiceListener) forget(turn int) {
	delete(l.waiting, turn)
	for i, t := range l.order {
		if t == turn {
			l.order = append(l.order[:i], l.order[i+1:]...)
			break
		}
	}
}

// next starts the transcription most wanted, when none runs: an ended
// turn's first, then the speculative one, then partial words.
func (l *VoiceListener) next() {
	if l.busy || l.opts.Transcription == nil {
		return
	}
	for _, turn := range l.order {
		if w := l.waiting[turn]; w != nil && !w.asked {
			w.asked = true
			l.start(listenerJob{kind: transcribeFinal, turn: turn, gen: w.gen}, w.pcm)
			return
		}
	}
	if l.wantSpec && l.started {
		l.wantSpec = false
		l.start(listenerJob{kind: transcribeSpeculative, turn: l.turn, gen: l.gen}, l.buf)
		return
	}
	if l.opts.Partials && l.started && len(l.order) == 0 &&
		samplesToDuration(l.samples) <= voicePartialsFor && samplesToDuration(l.samples-l.lastPart) >= voicePartialEvery {
		l.lastPart = l.samples
		l.start(listenerJob{kind: transcribePartial, turn: l.turn, gen: l.gen}, l.buf)
	}
}

func (l *VoiceListener) start(job listenerJob, pcm []byte) {
	l.busy = true
	pcm = append([]byte(nil), pcm...)
	go func() {
		job.text, job.err = l.opts.Transcription.TranscribePCM(l.ctx, pcm, voiceSampleRate)
		select {
		case <-l.done:
		case l.in <- job:
		}
	}()
}
