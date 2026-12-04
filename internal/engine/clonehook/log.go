package clonehook

import (
	"fmt"
	"io"
)

// cappedLog writes the first half of its limit straight through and keeps
// the last half in memory, written after a line saying how much was cut
// when it is closed.
type cappedLog struct {
	w          io.Writer
	head       int // bytes still to write straight through
	tail       []byte
	tailMax    int
	cut        int64
	writeError error
}

func newCappedLog(w io.Writer, limit int) *cappedLog {
	return &cappedLog{w: w, head: limit / 2, tailMax: limit - limit/2}
}

func (l *cappedLog) Write(p []byte) (int, error) {
	n := len(p)
	if l.head > 0 {
		k := min(l.head, len(p))
		if _, err := l.w.Write(p[:k]); err != nil && l.writeError == nil {
			l.writeError = err
		}
		l.head -= k
		p = p[k:]
	}
	if len(p) == 0 {
		return n, nil
	}
	l.tail = append(l.tail, p...)
	if over := len(l.tail) - l.tailMax; over > 0 {
		l.cut += int64(over)
		l.tail = append(l.tail[:0], l.tail[over:]...)
	}
	// The hook never sees a failed write: its log is not its business.
	return n, nil
}

// Close writes the kept end.
func (l *cappedLog) Close() error {
	if l.cut > 0 {
		if _, err := fmt.Fprintf(l.w, "\n… %d bytes cut …\n", l.cut); err != nil && l.writeError == nil {
			l.writeError = err
		}
	}
	if len(l.tail) > 0 {
		if _, err := l.w.Write(l.tail); err != nil && l.writeError == nil {
			l.writeError = err
		}
	}
	return l.writeError
}
