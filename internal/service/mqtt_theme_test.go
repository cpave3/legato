package service

import (
	"context"
	"encoding/json"
	"regexp"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/mqtt"
	"github.com/cpave3/legato/internal/storetest"
)

type mqttThemeTestConnection struct {
	*mqttTestTransport
	commands chan mqtt.Command
}

func (c *mqttThemeTestConnection) Commands() <-chan mqtt.Command { return c.commands }
func (c *mqttThemeTestConnection) PublishTransient(ctx context.Context, topic string, payload []byte) error {
	return c.Publish(ctx, topic, payload)
}

// Time is the bubble's: it moves only while the test sleeps, so a slow machine
// neither refills the budget nor lets a backlog spend it.
func TestMQTTThemeRateLimitsMutationsAndRecovers(t *testing.T) {
	t.Parallel()
	path := storetest.Path(t)
	synctest.Test(t, func(t *testing.T) {
		db, err := storetest.Open(t, path)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		bus := events.New()
		preference := NewThemePreferenceService(db, bus)
		conn := &mqttThemeTestConnection{mqttNewTestTransport(), make(chan mqtt.Command)}
		opts := mqttTestOptions()
		controller := NewMQTTThemeController(opts, preference, bus, func(context.Context) (MQTTThemeConnection, error) { return conn, nil })
		ctx, cancel := context.WithCancel(context.Background())
		stopped := make(chan struct{})
		go func() { defer close(stopped); controller.Run(ctx) }()
		defer func() { cancel(); <-stopped }()
		synctest.Wait()
		discovery := conn.get(opts.DiscoveryPrefix + "/select/" + opts.InstanceID + "/theme/config")
		match := regexp.MustCompile(`\\"session\\": \\"([a-f0-9]{64})\\"`).FindStringSubmatch(discovery)
		if match == nil {
			t.Fatalf("session missing: %q", discovery)
		}

		// send delivers a fresh command and says whether it changed the theme.
		// A command over the budget gets no result and publishes nothing.
		send := func() bool {
			t.Helper()
			before, err := preference.Current(ctx)
			if err != nil {
				t.Fatal(err)
			}
			id := "dracula"
			if before.ID == id {
				id = "ocular-light"
			}
			payload, err := json.Marshal(map[string]any{"id": id, "session": match[1], "expected_revision": before.Revision, "issued_at": time.Now().Unix()})
			if err != nil {
				t.Fatal(err)
			}
			published := len(mqttMessages(conn.mqttTestTransport))
			conn.commands <- mqtt.Command{Payload: payload}
			synctest.Wait()
			after, err := preference.Current(ctx)
			if err != nil {
				t.Fatal(err)
			}
			messages := mqttMessages(conn.mqttTestTransport)[published:]
			if after.Revision == before.Revision {
				if after != before || len(messages) != 0 {
					t.Fatalf("dropped command: %+v -> %+v, published %v", before, after, messages)
				}
				return false
			}
			if after.ID != id || after.Revision != before.Revision+1 {
				t.Fatalf("accepted command: %+v -> %+v", before, after)
			}
			if len(messages) == 0 || messages[0] != (mqttTestMessage{opts.BaseTopic + "/theme/result", `{"code":"ok"}`}) {
				t.Fatalf("result: %v", messages)
			}
			var state ThemePreference
			if err := json.Unmarshal([]byte(conn.get(opts.BaseTopic+"/theme/state")), &state); err != nil {
				t.Fatal(err)
			}
			if state != after {
				t.Fatalf("state: %+v, want %+v", state, after)
			}
			return true
		}
		burst := func(want int) {
			t.Helper()
			for i := range 30 {
				if accepted := send(); accepted != (i < want) {
					t.Fatalf("command %d of a burst with a budget of %d: accepted=%v", i+1, want, accepted)
				}
			}
		}

		burst(5)
		// Five a second: a token is back after 200ms, not before, and a dropped
		// command costs nothing.
		time.Sleep(100 * time.Millisecond)
		burst(0)
		time.Sleep(100 * time.Millisecond)
		burst(1)
		// Quiet never saves up more than the burst.
		time.Sleep(time.Minute)
		burst(5)
	})
}
