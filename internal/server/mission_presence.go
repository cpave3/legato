package server

// Whether the operator is on Mission Control (LEG-748): a web page says it
// is in front there, and that it no longer is, over its WebSocket, so a page
// that goes away counts no longer.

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
	if on {
		h.mission[c] = struct{}{}
	} else {
		delete(h.mission, c)
	}
	if now := len(h.mission) > 0; now != was && h.viewed != nil {
		h.viewed(now)
	}
}
