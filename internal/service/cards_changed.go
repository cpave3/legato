package service

import (
	"time"

	"github.com/cpave3/legato/internal/engine/events"
)

// cardsChanged is an event about some cards, or any when there are none.
func cardsChanged(t events.EventType, taskIDs []string) events.Event {
	ev := events.Event{Type: t, At: time.Now()}
	if len(taskIDs) > 0 {
		ev.Payload = events.CardsPayload{TaskIDs: taskIDs}
	}
	return ev
}
