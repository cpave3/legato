package acpbridge

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/cpave3/legato/internal/leaf/replaystream"
)

const (
	// replayLimit bounds the events kept for a reconnecting subscriber.
	replayLimit = 2000
	// subscriberBuffer bounds one subscriber's backlog before it is dropped;
	// it then reconnects and replays from its cursor.
	subscriberBuffer = replayLimit + 64
	heartbeatEvery   = 15 * time.Second
)

// nativeEvent is one event of the native agent protocol the panel reduces.
type nativeEvent map[string]any

// publish stamps native events with their envelope (eventId, sessionId, ts)
// and hands them to the stream, which keeps them for replay and fans them
// out. The caller holds b.mu.
func (b *Bridge) publish(events []nativeEvent) {
	for _, event := range events {
		id := b.stream.NextID()
		event["eventId"] = id
		event["sessionId"] = b.opts.TaskID
		event["ts"] = b.now().UnixMilli()
		data, err := json.Marshal(event)
		if err != nil {
			continue
		}
		b.stream.Publish(id, data)
		if b.opts.OnEvent != nil {
			// The event as a client reads it: JSON's own types.
			var decoded map[string]any
			if json.Unmarshal(data, &decoded) == nil {
				b.opts.OnEvent(decoded)
			}
		}
	}
}

func (b *Bridge) handleEvents(w http.ResponseWriter, r *http.Request) {
	replaystream.ServeRequest(w, r, b.stream, &b.mu, b.closed, heartbeatEvery)
}
