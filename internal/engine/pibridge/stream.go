package pibridge

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/cpave3/legato/internal/leaf/replaystream"
)

const (
	replayLimit      = 2000
	subscriberBuffer = replayLimit + 64
	heartbeatEvery   = 15 * time.Second
)

type nativeEvent map[string]any

// publish stamps native events with eventId, sessionId and ts, appends them
// to the replay ring, and notifies subscribers and OnEvent. Caller holds b.mu.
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
