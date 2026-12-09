package whisper

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"testing"
	"time"
)

// firstEvent is the transcribe event a client sends, read by a server
// that answers nothing more.
func firstEvent(t *testing.T, c *Client) wyomingEvent {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	got := make(chan wyomingEvent, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		line, _ := bufio.NewReader(conn).ReadBytes('\n')
		var e wyomingEvent
		_ = json.Unmarshal(line, &e)
		got <- e
	}()
	host, port, _ := net.SplitHostPort(ln.Addr().String())
	c.host, c.port = host, port
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	_, _ = c.Transcribe(ctx, fakePCM, 16000)
	return <-got
}

func TestTranscribeAsksForEnglishUnlessToldOtherwise(t *testing.T) {
	t.Parallel()
	if e := firstEvent(t, NewClient("x:1")); e.Type != "transcribe" || e.Data["language"] != "en" {
		t.Errorf("default: %+v", e)
	}
	de := NewClient("x:1")
	de.Language = "de"
	if e := firstEvent(t, de); e.Data["language"] != "de" {
		t.Errorf("de: %+v", e)
	}
	auto := NewClient("x:1")
	auto.Language = "auto"
	if e := firstEvent(t, auto); e.Type != "transcribe" {
		t.Errorf("auto: %+v", e)
	} else if _, ok := e.Data["language"]; ok {
		t.Errorf("auto asks for no language: %+v", e)
	}
}
