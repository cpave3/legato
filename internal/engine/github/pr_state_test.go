package github

import (
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// FetchPRState reads whether a pull request is open, closed or merged with
// one request: a step that waits for a merge asks it every few minutes.
func TestFetchPRStateReadsTheMergeWithOneRequest(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.URL.Path != "/repos/acme/widget/pulls/42" {
			t.Fatalf("unexpected path %q", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"number":42,"state":"closed","merged":true,"merged_at":"2026-11-23T10:00:00Z","html_url":"https://github.com/acme/widget/pull/42","head":{"ref":"legato/leg-7","sha":"abc123"}}`))
	}))
	defer server.Close()
	client, _ := New(Options{Token: "token", BaseURL: server.URL, HTTPClient: server.Client()})
	status, err := client.FetchPRState("acme", "widget", 42)
	if err != nil {
		t.Fatal(err)
	}
	if status.State != "MERGED" || status.MergedAt != "2026-11-23T10:00:00Z" || status.URL != "https://github.com/acme/widget/pull/42" || requests != 1 {
		t.Fatalf("status = %+v after %d requests", status, requests)
	}
}

// A response whose body stalls past the client's timeout is a timeout to
// the caller, not an invalid response: a caller may try a timeout again
// (LEG-650).
func TestABodyThatStallsIsATimeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"number":42,`))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer server.Close()
	httpClient := server.Client()
	httpClient.Timeout = 100 * time.Millisecond
	client, _ := New(Options{Token: "token", BaseURL: server.URL, HTTPClient: httpClient})
	_, err := client.FetchPRState("acme", "widget", 42)
	var netErr net.Error
	if !errors.As(err, &netErr) || !netErr.Timeout() {
		t.Fatalf("err = %#v; want a timeout", err)
	}
}

// A pull request says who opened it: a review launcher reads an App's
// pull request as an agent's and a person's as theirs (LEG-597, D8).
func TestAPullRequestSaysWhoOpenedIt(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"number":42,"state":"open","user":{"login":"legato-author[bot]"},"html_url":"https://github.com/acme/widget/pull/42","head":{"ref":"legato/leg-7","sha":"abc123"}}`))
	}))
	defer server.Close()
	client, _ := New(Options{Token: "token", BaseURL: server.URL, HTTPClient: server.Client()})
	status, err := client.FetchPRState("acme", "widget", 42)
	if err != nil {
		t.Fatal(err)
	}
	if status.Author != "legato-author[bot]" {
		t.Fatalf("author %q", status.Author)
	}
}
