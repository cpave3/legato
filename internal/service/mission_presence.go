package service

import (
	"sync"
	"time"
)

// MissionPresence is whether the operator is on Mission Control, in this
// process's web UI or another's of this Legato. Each process says it again
// while it holds (MissionPresenceEvery), so one that went without a word
// counts for MissionPresenceKept.
type MissionPresence struct {
	mu   sync.Mutex
	seen map[int]time.Time
	now  func() time.Time
}

const (
	// MissionPresenceEvery is how often a process says it again, and
	// MissionPresenceKept how long it counts.
	MissionPresenceEvery = 15 * time.Second
	MissionPresenceKept  = 3 * MissionPresenceEvery
)

// NewMissionPresence is one that knows of nobody; now is time.Now when nil.
func NewMissionPresence(now func() time.Time) *MissionPresence {
	if now == nil {
		now = time.Now
	}
	return &MissionPresence{seen: map[int]time.Time{}, now: now}
}

// Set is what a process says of its own web UI.
func (p *MissionPresence) Set(process int, on bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !on {
		delete(p.seen, process)
		return
	}
	p.seen[process] = p.now()
}

// On says the operator is on Mission Control now.
func (p *MissionPresence) On() bool {
	if p == nil {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, at := range p.seen {
		if p.now().Sub(at) < MissionPresenceKept {
			return true
		}
	}
	return false
}
