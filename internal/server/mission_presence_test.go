package server

import (
	"context"
	"fmt"
	"testing"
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
