package cli

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRunCodexProviderServesItsReadyAddress(t *testing.T) {
	t.Parallel()
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"output":[]}`)
	}))
	t.Cleanup(fake.Close)

	ready := make(chan string, 1)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	served := make(chan error, 1)
	go func() {
		served <- RunCodexProvider(ctx, CodexProviderOptions{
			TaskID:    "task-77",
			Providers: map[string]string{"lmstudio": fake.URL},
			Ready:     func(baseURL string) { ready <- baseURL },
		})
	}()

	var baseURL string
	select {
	case baseURL = <-ready:
	case <-time.After(5 * time.Second):
		t.Fatal("the adapter never announced itself")
	}

	// The address it announced is the one that answers, with the provider's
	// upstream behind its id.
	response, err := http.Post(baseURL+"/lmstudio/responses", "application/json", strings.NewReader(`{"tools":[],"input":[]}`))
	if err != nil {
		t.Fatalf("the announced address did not answer: %v", err)
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(response.Body)
	if !strings.Contains(string(body), `"output":[]`) {
		t.Fatalf("the upstream's answer did not come through: %s", body)
	}

	cancel()
	select {
	case err := <-served:
		if err != nil {
			t.Fatalf("RunCodexProvider: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the adapter did not end with its context")
	}
}

func TestRunCodexProviderNeedsATaskAndProviders(t *testing.T) {
	t.Parallel()
	if err := RunCodexProvider(context.Background(), CodexProviderOptions{Providers: map[string]string{"x": "http://127.0.0.1:1"}}); err == nil {
		t.Fatal("a run without a task ID was accepted")
	}
	if err := RunCodexProvider(context.Background(), CodexProviderOptions{TaskID: "task-77"}); err == nil {
		t.Fatal("a run without providers was accepted")
	}
}
