package server

import "github.com/cpave3/legato/internal/engine/events"

// StartKnowledgeEvents tells web clients of each knowledge page a task
// wrote (LEG-836), so its activity can refresh. A missed message is made
// up for when the task's activity is next fetched.
func (s *Server) StartKnowledgeEvents() {
	relayEvent(s, events.EventKnowledgeChanged, func(p events.KnowledgeChangedPayload) WSMessage {
		return WSMessage{Type: MsgKnowledgeChanged, TaskID: p.TaskID}
	})
}

// relayEvent broadcasts a web message for each event of one type whose
// payload is a P; events with another payload are dropped. Without a bus it
// does nothing.
func relayEvent[P any](s *Server, eventType events.EventType, message func(P) WSMessage) {
	if s.bus == nil {
		return
	}
	ch := s.bus.Subscribe(eventType)
	go func() {
		for ev := range ch {
			if p, ok := ev.Payload.(P); ok {
				s.hub.Broadcast(message(p))
			}
		}
	}()
}
