package service

import (
	"time"

	"github.com/cpave3/legato/internal/engine/events"
)

// cardsChanged is an event about some cards: none when the list is empty, any
// when it is nil.
func cardsChanged(t events.EventType, taskIDs []string) events.Event {
	ev := events.Event{Type: t, At: time.Now()}
	if taskIDs != nil {
		ev.Payload = events.CardsPayload{TaskIDs: taskIDs}
	}
	return ev
}
