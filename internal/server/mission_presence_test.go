package server

import (
	"context"
	"fmt"
	"testing"
	"testing/synctest"
	"time"
)

// A page on Mission Control counts until it says it is not, or goes away.
func TestWhoIsOnMissionControl(t *testing.T) {
	t.Parallel()
	srv := New(nil, nil, nil, ":0")
	var told []bool
	srv.SetMissionViewers(func(on bool) { told = append(told, on) })
	page := func() *wsClient {
		c := &wsClient{ctx: context.Background(), sendFn: func(m WSMessage) {
			if m.Type == MsgError {
				t.Errorf("refused: %s", m.Error)
			}
		}}
		srv.hub.add(c)
		return c
	}
	desk, phone := page(), page()
	srv.handleWSMessage(desk, WSMessage{Type: MsgViewing, Kind: "mission"})
	srv.handleWSMessage(phone, WSMessage{Type: MsgViewing, Kind: "mission"})
	srv.handleWSMessage(desk, WSMessage{Type: MsgViewing})
	srv.hub.remove(phone)
	srv.handleWSMessage(phone, WSMessage{Type: MsgViewing, Kind: "mission"}) // late, from a page that went
	srv.handleWSMessage(desk, WSMessage{Type: MsgViewing, Kind: "mission"})
	if got := fmt.Sprint(told); got != "[true false true]" {
		t.Errorf("told %s", got)
	}
}

// A page whose connection died without a word counts until it has not said
// it again for a while.
func TestAPageThatWentSilentIsNotOnMissionControl(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := newHub()
		var told []bool
		h.viewed = func(on bool) { told = append(told, on) }
		c, other := &wsClient{}, &wsClient{}
		h.add(c)
		h.add(other)
		is := func(after time.Duration, want string) {
			t.Helper()
			time.Sleep(after)
			synctest.Wait()
			h.mu.Lock()
			defer h.mu.Unlock()
			if got := fmt.Sprint(told); got != want {
				t.Errorf("told %s, want %s", got, want)
			}
		}
		h.viewing(c, "mission")
		is(30*time.Second, "[true]")
		h.viewing(c, "mission") // again
		h.viewing(other, "mission")
		h.viewing(other, "")
		is(44*time.Second, "[true]")
		is(2*time.Second, "[true false]")
		h.viewing(c, "mission")
		h.remove(c)
		is(time.Minute, "[true false true false]")
	})
}
