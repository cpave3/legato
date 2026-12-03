package server

import (
	"context"
	"log"
	"net/http"

	"github.com/cpave3/legato/internal/service"
)

type queueCounter interface {
	QueueCount(context.Context) (int, error)
}

type attentionCounter interface {
	Count(context.Context) (int, error)
}

type learningCandidateCounter interface {
	CandidateCount(context.Context) (int, error)
}

// learningCandidates is how many learnings wait for a decision; none without
// a learning service.
func (s *Server) learningCandidates(ctx context.Context) (int, error) {
	counter, ok := s.learning.(learningCandidateCounter)
	if !ok {
		return 0, nil
	}
	return counter.CandidateCount(ctx)
}

// pendingApprovals is how many approvals wait for the person; none without
// an approval service.
func (s *Server) pendingApprovals(ctx context.Context) (int, error) {
	if s.approvals == nil {
		return 0, nil
	}
	return s.approvals.CountPending(ctx)
}

type navigationSummary struct {
	Attention int `json:"attention"`
	Review    int `json:"review"`
	Plans     int `json:"plans"`
	// Designs counts the designs waiting for the operator (LEG-792).
	Designs int `json:"designs"`
	// WorkflowAttention counts the runs a decision of a work item is of.
	WorkflowAttention int `json:"workflow_attention"`
	// Agents counts the agents whose glance is Working or Needs you.
	Agents    int `json:"agents"`
	Learning  int `json:"learning"`
	Approvals int `json:"approvals"`
	// PeerApprovals counts paired instances' Reeve change sets waiting for
	// their person, as last heard.
	PeerApprovals int `json:"peer_approvals"`
	// Rail counts the items the Attention rail shows (GET
	// /api/attention?view=rail).
	Rail int `json:"rail"`
	// Mission counts the rows of Needs you, those sure to and all with those
	// last known, and Lanes the work items of each lane; absent without the
	// state engine.
	Mission *service.WorkNeedsYouCount `json:"mission,omitempty"`
	Lanes   map[string]int             `json:"lanes,omitempty"`
}

// addWork adds the counts of the work; none without the state engine, or
// while it cannot be read: the rest of the counts stand.
func (n *navigationSummary) addWork(ctx context.Context, items WorkItems) {
	if items == nil {
		return
	}
	counts, err := items.WorkCounts(ctx)
	if err != nil {
		log.Printf("navigation summary: work items: %v", err)
		return
	}
	n.Mission, n.Lanes, n.WorkflowAttention = &counts.NeedsYou, counts.Lanes, counts.Runs
}

// countedAgents are the agents as they are recorded, which a count needs no
// tmux for; as they are listed, from a service that keeps no record.
func (s *Server) countedAgents(ctx context.Context) ([]service.AgentSession, error) {
	if stored, ok := s.agents.(interface {
		StoredAgents(context.Context) ([]service.AgentSession, error)
	}); ok {
		return stored.StoredAgents(ctx)
	}
	return s.agents.ListAgents(ctx)
}

// busyAgents is how many running agents work or need the operator.
func busyAgents(agents []service.AgentSession) int {
	n := 0
	for _, agent := range agents {
		if glance := agent.Glance(); glance == service.GlanceWorking || glance == service.GlanceNeedsYou {
			n++
		}
	}
	return n
}

func (s *Server) navigationSummaryHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if s.reviews == nil || s.plans == nil || s.workflows == nil || s.attention == nil || s.agents == nil {
			s.writeError(w, http.StatusServiceUnavailable, "navigation summary services not available")
			return
		}

		reviews, ok := s.reviews.(queueCounter)
		if !ok {
			s.writeError(w, http.StatusServiceUnavailable, "review count not available")
			return
		}
		plans, ok := s.plans.(queueCounter)
		if !ok {
			s.writeError(w, http.StatusServiceUnavailable, "plan count not available")
			return
		}
		attention, ok := any(s.attention).(attentionCounter)
		if !ok {
			s.writeError(w, http.StatusServiceUnavailable, "attention count not available")
			return
		}

		summary := navigationSummary{}
		var err error
		if summary.Review, err = reviews.QueueCount(r.Context()); err != nil {
			s.writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if summary.Plans, err = plans.QueueCount(r.Context()); err != nil {
			s.writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if summary.Designs, err = s.waitingDesigns(r.Context()); err != nil {
			s.writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if summary.Attention, err = attention.Count(r.Context()); err != nil {
			s.writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		agents, err := s.countedAgents(r.Context())
		if err != nil {
			s.writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		summary.Agents = busyAgents(agents)
		if summary.Learning, err = s.learningCandidates(r.Context()); err != nil {
			s.writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if summary.Approvals, err = s.pendingApprovals(r.Context()); err != nil {
			s.writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		summary.PeerApprovals = s.peerApprovalCount()
		if summary.Rail, err = s.railCount(r.Context()); err != nil {
			s.writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		summary.addWork(r.Context(), s.workItems)
		s.writeJSON(w, http.StatusOK, summary)
	}
}
