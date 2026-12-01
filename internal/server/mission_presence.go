package server

import (
	"time"

	"github.com/cpave3/legato/internal/service"
)

// Whether the operator is on Mission Control (LEG-748): a web page says it
// is in front there, and that it no longer is, over its WebSocket, so a page
// that goes away counts no longer. It says so again while it holds, since a
// connection can die without a word: one silent for
// service.MissionPresenceKept counts no longer either.

// missionKind is what a page in front of Mission Control, or of one work
// item, says it views.
const missionKind = "mission"

// SetMissionViewers has viewed told whether any page of this server is on
// Mission Control, each time that changes.
func (s *Server) SetMissionViewers(viewed func(on bool)) {
	s.hub.mu.Lock()
	defer s.hub.mu.Unlock()
	s.hub.viewed = viewed
}

// viewing takes what a page says it views.
func (h *Hub) viewing(c *wsClient, kind string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, connected := h.clients[c]; connected {
		h.setMission(c, kind == missionKind)
	}
}

// setMission is called with h.mu held, so changes are told in their order.
func (h *Hub) setMission(c *wsClient, on bool) {
	was := len(h.mission) > 0
	if timer := h.mission[c]; timer != nil {
		timer.Stop()
	}
	if on {
		h.mission[c] = h.missionExpiry(c)
	} else {
		delete(h.mission, c)
	}
	if now := len(h.mission) > 0; now != was && h.viewed != nil {
		h.viewed(now)
	}
}

// missionExpiry forgets c unless it says it again. Called with h.mu held.
func (h *Hub) missionExpiry(c *wsClient) *time.Timer {
	var timer *time.Timer
	timer = time.AfterFunc(service.MissionPresenceKept, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.mission[c] == timer {
			h.setMission(c, false)
		}
	})
	return timer
}
