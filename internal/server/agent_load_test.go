package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/cpave3/legato/internal/engine/hostload"
	"github.com/cpave3/legato/internal/service"
)

type fakeAgentLoad struct {
	load service.AgentLoad
	err  error
}

func (f fakeAgentLoad) Load(context.Context) (service.AgentLoad, error) { return f.load, f.err }

func TestTheAgentLoadGivesAgentsMachineAndStarts(t *testing.T) {
	t.Parallel()
	srv := New(nil, nil, nil, ":0")
	srv.SetAgentLoadService(fakeAgentLoad{load: service.AgentLoad{
		AgentLoadCount: service.AgentLoadCount{Working: 5, Background: 2},
		Starting:       1,
		Reviewers:      service.AgentLoadCount{Working: 2},
		Memory:         &hostload.Memory{TotalBytes: 64, AvailableBytes: 3},
		LoadAverage:    &hostload.LoadAverage{One: 17.5, Five: 12, Fifteen: 6},
		CPUs:           8,
		Starts: service.AgentStarts{
			LastHour: service.AgentStartCount{Total: 1, ByKind: map[service.StartKind]int{service.StartReview: 1}},
			LastDay:  service.AgentStartCount{Total: 3, ByKind: map[service.StartKind]int{service.StartReview: 1, service.StartBoard: 2}},
		},
	}})

	var body json.RawMessage
	if status := serveJSON(t, srv, http.MethodGet, "/api/agents/load", "", &body); status != http.StatusOK {
		t.Fatalf("status %d", status)
	}
	const want = `{"working":5,"background":2,"starting":1,"reviewers":{"working":2,"background":0},` +
		`"memory":{"total_bytes":64,"available_bytes":3},"load_average":{"one":17.5,"five":12,"fifteen":6},"cpus":8,` +
		`"starts":{"last_hour":{"total":1,"by_kind":{"review":1}},"last_day":{"total":3,"by_kind":{"board":2,"review":1}}}}`
	if string(body) != want {
		t.Errorf("load = %s\nwant   %s", body, want)
	}
}

func TestTheAgentLoadLeavesOutWhatTheMachineDoesNotSay(t *testing.T) {
	t.Parallel()
	srv := New(nil, nil, nil, ":0")
	srv.SetAgentLoadService(fakeAgentLoad{})
	var body map[string]any
	if status := serveJSON(t, srv, http.MethodGet, "/api/agents/load", "", &body); status != http.StatusOK {
		t.Fatalf("status %d", status)
	}
	for _, name := range []string{"memory", "load_average", "cpus"} {
		if value, ok := body[name]; ok {
			t.Errorf("%s = %v, want it absent", name, value)
		}
	}
}

func TestTheAgentLoadIsARead(t *testing.T) {
	t.Parallel()
	srv := New(nil, nil, nil, ":0")
	if status := serveJSON(t, srv, http.MethodGet, "/api/agents/load", "", nil); status != http.StatusServiceUnavailable {
		t.Errorf("without the service: status %d, want 503", status)
	}
	srv.SetAgentLoadService(fakeAgentLoad{err: errors.New("the database is locked")})
	if status := serveJSON(t, srv, http.MethodGet, "/api/agents/load", "", nil); status != http.StatusInternalServerError {
		t.Errorf("a failed read: status %d, want 500", status)
	}
	if status := serveJSON(t, srv, http.MethodPost, "/api/agents/load", "{}", nil); status != http.StatusMethodNotAllowed {
		t.Errorf("a POST: status %d, want 405", status)
	}
}

// The spawn routes say what starts the agent, and the agent list says it
// back.
func TestTheSpawnRoutesNameWhatStartsTheAgent(t *testing.T) {
	t.Parallel()
	agents := &spawnRecordingAgents{}
	srv, _ := directoryServer(t, agents, "work")
	if status := serveJSON(t, srv, http.MethodPost, "/api/agents/spawn", `{"title":"x"}`, nil); status != http.StatusCreated {
		t.Fatalf("status %d", status)
	}
	if len(agents.spawned) != 1 || agents.spawned[0].Start != service.StartEphemeral {
		t.Errorf("an agent with no card was started by %+v", agents.spawned)
	}
	task := &taskAgentFake{}
	if rec := postTaskAgent(t, task, `{}`); rec.Code != http.StatusCreated || task.opts.Start != service.StartBoard {
		t.Errorf("a card's agent: status %d, started by %q", rec.Code, task.opts.Start)
	}
	if got := agentResponse(service.AgentSession{StartKind: service.StartWorkflow}).StartKind; got != service.StartWorkflow {
		t.Errorf("start_kind = %q", got)
	}
}
