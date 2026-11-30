package service

import (
	"context"
	"time"

	"github.com/cpave3/legato/internal/engine/hostload"
	"github.com/cpave3/legato/internal/engine/store"
)

// StartingFor is how long an agent that has reported nothing counts as
// working from its start.
const StartingFor = 60 * time.Second

// HostReader reads how loaded the machine is (hostload.Host).
type HostReader interface {
	Read() hostload.Reading
}

// AgentLoad is how much the agents and the machine have on now. It is shown,
// never enforced: nothing refuses or delays a start.
type AgentLoad struct {
	// Working and Background are the running agents with that activity, in
	// every slot, the Reeve left out. Idle, waiting and failed agents are
	// in neither. Working includes Starting.
	AgentLoadCount
	// Starting are the agents started within StartingFor that have
	// reported nothing yet.
	Starting int `json:"starting"`
	// Reviewers are those of the counts above in a reviewer slot.
	Reviewers AgentLoadCount `json:"reviewers"`
	// Memory, LoadAverage and CPUs are the machine's; absent where they
	// cannot be read.
	Memory      *hostload.Memory      `json:"memory,omitempty"`
	LoadAverage *hostload.LoadAverage `json:"load_average,omitempty"`
	CPUs        int                   `json:"cpus,omitempty"`
	Starts      AgentStarts           `json:"starts"`
}

// AgentLoadCount counts the agents that work, and those whose turn ended
// with background work still running.
type AgentLoadCount struct {
	Working    int `json:"working"`
	Background int `json:"background"`
}

// AgentStarts are the agents started lately.
type AgentStarts struct {
	LastHour AgentStartCount `json:"last_hour"`
	LastDay  AgentStartCount `json:"last_day"` // 24 hours
}

// AgentStartCount counts starts by what started the agents. A kind with
// none is absent.
type AgentStartCount struct {
	Total  int               `json:"total"`
	ByKind map[StartKind]int `json:"by_kind"`
}

func (c *AgentStartCount) add(kind string, n int) {
	if n == 0 {
		return
	}
	c.Total += n
	c.ByKind[StartKind(kind)] += n
}

// AgentLoadOptions are what the load is read from; Host and Now default to
// this machine and its clock.
type AgentLoadOptions struct {
	Store *store.Store
	Host  HostReader
	Now   func() time.Time
}

// AgentLoadService reads the load (GET /api/agents/load).
type AgentLoadService struct{ opts AgentLoadOptions }

func NewAgentLoadService(opts AgentLoadOptions) *AgentLoadService {
	if opts.Host == nil {
		opts.Host = hostload.Host{}
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &AgentLoadService{opts: opts}
}

// Load reads the load now.
func (s *AgentLoadService) Load(ctx context.Context) (AgentLoad, error) {
	now := s.opts.Now()
	load := AgentLoad{Starts: AgentStarts{
		LastHour: AgentStartCount{ByKind: map[StartKind]int{}},
		LastDay:  AgentStartCount{ByKind: map[StartKind]int{}},
	}}
	agents, err := s.opts.Store.RunningAgents(ctx, now.Add(-StartingFor))
	if err != nil {
		return AgentLoad{}, err
	}
	for _, agent := range agents {
		var one AgentLoadCount
		switch {
		case agent.Starting:
			load.Starting++
			one.Working = 1
		case agent.Activity == store.ActivityWorking:
			one.Working = 1
		case agent.Activity == store.ActivityBackground:
			one.Background = 1
		}
		load.add(one)
		if agent.Slot == SlotReviewer {
			load.Reviewers.add(one)
		}
	}
	counts, err := s.opts.Store.CountStarts(ctx, now.Add(-24*time.Hour), now.Add(-time.Hour))
	if err != nil {
		return AgentLoad{}, err
	}
	for _, count := range counts {
		load.Starts.LastHour.add(count.Kind, count.Recent)
		load.Starts.LastDay.add(count.Kind, count.Count)
	}
	host := s.opts.Host.Read()
	load.Memory, load.LoadAverage, load.CPUs = host.Memory, host.Load, host.CPUs
	return load, nil
}

func (c *AgentLoadCount) add(other AgentLoadCount) {
	c.Working += other.Working
	c.Background += other.Background
}
