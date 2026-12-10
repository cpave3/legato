package service

import (
	"encoding/binary"
	"fmt"
	"math"
	"sync"
	"testing"
	"time"
)

// listening is a VoiceListener with what it said.
type listening struct {
	l      *VoiceListener
	mu     sync.Mutex
	events []VoiceListenerEvent
}

func openMic(t *testing.T, whisper *fakeTranscriber, partials bool) *listening {
	t.Helper()
	got := &listening{}
	got.l = NewVoiceListener(VoiceListenerOptions{Transcription: whisper, Pause: 600 * time.Millisecond, Partials: partials}, func(ev VoiceListenerEvent) {
		got.mu.Lock()
		defer got.mu.Unlock()
		got.events = append(got.events, ev)
	})
	t.Cleanup(got.l.Close)
	return got
}

func (g *listening) speak(ms int) { g.frames(ms, 4000) }
func (g *listening) quiet(ms int) { g.frames(ms, 0) }

func (g *listening) frames(ms int, amplitude float64) {
	for i := 0; i < ms/20; i++ {
		frame := make([]byte, 640)
		for n := 0; n < 320; n++ {
			v := int16(amplitude * math.Sin(2*math.Pi*220*float64(i*320+n)/16000))
			binary.LittleEndian.PutUint16(frame[2*n:], uint16(v))
		}
		g.l.Audio(frame)
	}
}

// heard waits for count heard events and gives their texts.
func (g *listening) heard(t *testing.T, count int) []string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		g.mu.Lock()
		var texts []string
		for _, ev := range g.events {
			if ev.Kind == VoiceHeard {
				texts = append(texts, ev.Text)
			}
		}
		g.mu.Unlock()
		if len(texts) >= count || time.Now().After(deadline) {
			return texts
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (g *listening) kinds() map[string]int {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := map[string]int{}
	for _, ev := range g.events {
		out[ev.Kind]++
	}
	return out
}

func TestAnOpenMicHearsATurnOnceThePauseEnds(t *testing.T) {
	t.Parallel()
	whisper := &fakeTranscriber{}
	g := openMic(t, whisper, false)
	g.speak(1000)
	g.quiet(800)
	if got := g.heard(t, 1); len(got) != 1 || got[0] != "turn the lights off" {
		t.Fatalf("heard %q", got)
	}
	if n := whisper.count(); n != 1 {
		t.Fatalf("transcribed %d times, want once: at the boundary, its text reused", n)
	}
}

func TestAnOpenMicKeepsListeningAfterATurn(t *testing.T) {
	t.Parallel()
	whisper := &fakeTranscriber{text: func(bytes int) string { return fmt.Sprintf("%d bytes", bytes) }}
	g := openMic(t, whisper, false)
	g.speak(1000)
	g.quiet(800)
	g.speak(1600) // a turn of another length, so its text differs
	g.quiet(800)
	got := g.heard(t, 2)
	if len(got) != 2 || got[0] == got[1] {
		t.Fatalf("two turns heard as %q", got)
	}
}

func TestSpeechThatResumesAfterTheBoundaryIsOneTurn(t *testing.T) {
	t.Parallel()
	whisper := &fakeTranscriber{text: func(bytes int) string { return fmt.Sprintf("%d bytes", bytes) }}
	g := openMic(t, whisper, false)
	g.speak(1000)
	g.quiet(450) // past the 400 ms boundary, short of the pause
	g.speak(1000)
	g.quiet(800)
	got := g.heard(t, 1)
	// The whole turn: 2.45 s of audio and some of the last pause, never the
	// first second alone.
	if len(got) != 1 || got[0] == fmt.Sprintf("%d bytes", 32000+400*32) {
		t.Fatalf("heard %q", got)
	}
	time.Sleep(50 * time.Millisecond)
	if n := g.kinds()[VoiceHeard]; n != 1 {
		t.Fatalf("one turn was heard %d times", n)
	}
}

func TestPartialWordsComeAfterALongQuietToo(t *testing.T) {
	t.Parallel()
	whisper := &fakeTranscriber{}
	g := openMic(t, whisper, true)
	g.quiet(21000) // longer than partial words are given for, before speech
	g.speak(1500)
	deadline := time.Now().Add(5 * time.Second)
	for g.kinds()[VoicePartial] == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if g.kinds()[VoicePartial] == 0 {
		t.Fatalf("no partial words after a long quiet: %v", g.kinds())
	}
}

func TestAFrameOverASecondIsDropped(t *testing.T) {
	t.Parallel()
	whisper := &fakeTranscriber{}
	g := openMic(t, whisper, false)
	g.l.Audio(make([]byte, voiceMaxFrame+2))
	g.speak(1000)
	g.quiet(800)
	if got := g.heard(t, 1); len(got) != 1 {
		t.Fatalf("heard %q", got)
	}
}

func TestPartialWordsComeWhileSpeaking(t *testing.T) {
	t.Parallel()
	whisper := &fakeTranscriber{}
	g := openMic(t, whisper, true)
	// Speech arrives in real time; the test waits for the words while the
	// turn goes on, as a device would still be sending.
	g.speak(1500)
	deadline := time.Now().Add(5 * time.Second)
	for g.kinds()[VoicePartial] == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if g.kinds()[VoicePartial] == 0 {
		t.Fatalf("no partial words: %v", g.kinds())
	}
	g.quiet(800)
	g.heard(t, 1)
}

func TestAClosedListenerSaysNothingMore(t *testing.T) {
	t.Parallel()
	whisper := &fakeTranscriber{gate: make(chan struct{})}
	g := openMic(t, whisper, false)
	g.speak(1000)
	g.quiet(800)
	g.l.Close()
	close(whisper.gate)
	time.Sleep(50 * time.Millisecond)
	if n := g.kinds()[VoiceHeard]; n != 0 {
		t.Fatalf("heard %d turns after closing", n)
	}
}
