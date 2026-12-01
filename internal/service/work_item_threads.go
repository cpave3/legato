package service

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

// What one work item's page (LEG-744) shows besides its facts: where its
// pull requests stand, its agents by role with those that ended, what
// Attention has of it, and whose the pull requests of its loops are.

// WorkItemThreads are an item's threads as its page has them.
type WorkItemThreads struct {
	PRs       []WorkItemPR        `json:"prs"`
	Agents    []WorkItemAgent     `json:"agents"`
	Attention []WorkItemAttention `json:"attention"`
	// Cards are the cards its loops' pull requests are of, by ID, its own
	// among them.
	Cards map[string]WorkItemCard `json:"cards"`
}

// WorkItemPR is a pull request of the item, and where it stands (LEG-725).
// WaitsFor is what holds it, "" for nothing.
type WorkItemPR struct {
	Repo     string       `json:"repo"`
	Number   int          `json:"number"`
	Title    string       `json:"title,omitempty"`
	URL      string       `json:"url"`
	Status   PRStatusView `json:"status"`
	WaitsFor string       `json:"waits_for,omitempty"`
}

// WorkItemCard is a card in short.
type WorkItemCard struct {
	Key   string `json:"key"`
	Title string `json:"title,omitempty"`
}

// The roles of an item's agents; a swarm's and a named slot's are their own
// names.
const (
	WorkAgentAuthor   = "author"
	WorkAgentReviewer = "reviewer"
	WorkAgentBriefer  = "briefer"
	WorkAgentAlone    = "agent"
)

// WorkItemAgent is the newest agent of a role on a task. AgentID opens it
// while it runs or can be resumed. Since is when it began what it does;
// Earlier counts those before it.
type WorkItemAgent struct {
	ExecutionID string    `json:"execution_id"`
	TaskID      string    `json:"task_id"`
	AgentID     string    `json:"agent_id,omitempty"`
	Role        string    `json:"role"`
	Kind        string    `json:"kind,omitempty"`
	Status      string    `json:"status"`
	Activity    string    `json:"activity,omitempty"`
	Since       time.Time `json:"since,omitzero"`
	EndedAt     time.Time `json:"ended_at,omitzero"`
	Earlier     int       `json:"earlier,omitempty"`
}

// WorkItemAttention is an open Attention item of the work item.
type WorkItemAttention struct {
	ID         string              `json:"id"`
	Title      string              `json:"title"`
	Reason     string              `json:"reason,omitempty"`
	Tier       string              `json:"tier"`
	Since      time.Time           `json:"since,omitzero"`
	Navigation AttentionNavigation `json:"navigation"`
}

// workAgentsRead is how many of a card's executions its page looks at.
const workAgentsRead = 200

type workThreadsReader struct {
	db  *store.Store
	f   *WorkFacts
	out WorkItemThreads
	// reviewers and briefers are the executions of its loops' passes and
	// briefs.
	reviewers, briefers []string
}

// readWorkItemThreads reads an item's threads, and adds to its facts what
// its loops' passes said, whose their pull requests are, and what of its
// reviews is current.
func readWorkItemThreads(ctx context.Context, db *store.Store, f *WorkFacts) (WorkItemThreads, error) {
	r := &workThreadsReader{db: db, f: f, out: WorkItemThreads{PRs: f.itemPRs(), Agents: []WorkItemAgent{}, Attention: []WorkItemAttention{}, Cards: map[string]WorkItemCard{}}}
	for _, read := range []func(context.Context) error{r.readPasses, r.readCurrent, r.readCards, r.readAgents, r.readAttention} {
		if err := read(ctx); err != nil {
			return WorkItemThreads{}, err
		}
	}
	return r.out, nil
}

// itemPRs are the pull requests, those that ended last.
func (f *WorkFacts) itemPRs() []WorkItemPR {
	out := []WorkItemPR{}
	for i := range f.PRs {
		pr := &f.PRs[i]
		row := WorkItemPR{Repo: pr.Repo, Number: pr.Number, Title: pr.Title, URL: pr.address(), Status: pr.view()}
		if pr.open() {
			row.WaitsFor = f.holds(pr)
		}
		out = append(out, row)
	}
	slices.SortStableFunc(out, func(a, b WorkItemPR) int { return endedLast(a) - endedLast(b) })
	return out
}

func endedLast(pr WorkItemPR) int {
	if pr.Status.State == PRMerged || pr.Status.State == PRClosed {
		return 1
	}
	return 0
}

// view is a pull request's status as every API reports it, from its fact.
func (pr *WorkPRFact) view() PRStatusView {
	view := PRStatusView{PRVerdict: pr.Verdict, Tone: verdictTone(pr.Verdict.State), Head: pr.Head, MergeState: pr.MergeState, Failing: pr.Failing, OnBase: pr.FailingOnBase, ApprovedAtHead: pr.ApprovedAtHead}
	if !pr.ReadAt.IsZero() {
		view.ReadAt = pr.ReadAt.UTC().Format(time.RFC3339)
	}
	return view
}

// holds is what a pull request waits for, in words: another of the item it
// is stacked on is in the pull requests' own order.
func (f *WorkFacts) holds(pr *WorkPRFact) string {
	for _, c := range f.waits() {
		if c.On == pr.id() || c.On == "" {
			return c.Label
		}
	}
	return ""
}

func (r *workThreadsReader) loopIDs() []string {
	var ids []string
	for _, loop := range r.f.Loops {
		ids = append(ids, loop.ID)
	}
	return ids
}

func (r *workThreadsReader) readPasses(ctx context.Context) error {
	rows, err := r.db.ListWorkPassSummaries(ctx, r.loopIDs())
	if err != nil {
		return err
	}
	said := map[string]map[int]string{}
	for _, row := range rows {
		if said[row.LoopID] == nil {
			said[row.LoopID] = map[int]string{}
		}
		said[row.LoopID][row.Pass] = firstWords(row.Summary)
		if row.ExecutionID != "" {
			r.reviewers = append(r.reviewers, row.ExecutionID)
		}
	}
	for i := range r.f.Loops {
		loop := &r.f.Loops[i]
		for j := range loop.Passes {
			loop.Passes[j].Line = loop.Passes[j].said(said[loop.ID][loop.Passes[j].Pass])
		}
	}
	r.briefers, err = r.db.BrieferExecutions(ctx, r.loopIDs())
	return err
}

// said is what a pass said in a line: its summary, else why it ended, else
// its verdict.
func (pass *WorkPassFact) said(summary string) string {
	verdict := ""
	switch {
	case pass.State == ReviewPassReviewing:
		verdict = "Under way"
	case pass.State == ReviewPassDiscarded:
		verdict = "Discarded"
	case pass.Verdict == VerdictClean:
		verdict = "Nothing to change"
	case pass.Verdict == VerdictChanges:
		verdict = "Changes asked for"
	}
	return firstNonEmpty(summary, firstWords(pass.Reason), verdict, words(pass.State))
}

// workLineMax is how long a line of a page is, in characters.
const workLineMax = 240

// firstWords is the first line of a text that says something, without Markdown's
// marks at its start.
func firstWords(text string) string {
	for line := range strings.Lines(text) {
		line = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "#*->` "))
		if line != "" {
			return clipRunes(line, workLineMax)
		}
	}
	return ""
}

// readCards says whose card each pull request of the item's loops is.
func (r *workThreadsReader) readCards(ctx context.Context) error {
	var prs []string
	for _, loop := range r.f.Loops {
		for _, layer := range loop.Layers {
			prs = append(prs, WorkPRID(loop.Repo, layer.Number))
		}
	}
	links, err := r.db.ListWorkLinksOf(ctx, store.WorkLinkPR, prs)
	if err != nil {
		return err
	}
	of := map[string]string{}
	for _, link := range links {
		of[link.ThreadID] = link.TaskID
	}
	ids := []string{r.f.TaskID}
	for i := range r.f.Loops {
		loop := &r.f.Loops[i]
		ids = append(ids, loop.Owner)
		for j := range loop.Layers {
			layer := &loop.Layers[j]
			layer.Task = firstNonEmpty(of[WorkPRID(loop.Repo, layer.Number)], layer.AuthorTask)
			ids = append(ids, layer.Task)
		}
	}
	cards, err := r.db.ListWorkCards(ctx, ids)
	for _, c := range cards {
		r.out.Cards[c.ID] = WorkItemCard{Key: firstNonEmpty(strings.TrimSpace(c.RemoteID), c.ID), Title: c.Title}
	}
	return err
}

// readAgents reads the card's agents, its loops' reviewers and briefers, and
// those tied to it, the newest of each role on each task.
func (r *workThreadsReader) readAgents(ctx context.Context) error {
	own, err := r.db.ListWorkExecutions(ctx, r.f.TaskID, workAgentsRead)
	if err != nil {
		return err
	}
	others := slices.Concat(r.reviewers, r.briefers)
	for _, agent := range r.f.Agents {
		others = append(others, agent.ExecutionID)
	}
	beside, err := r.db.ListWorkExecutionsByID(ctx, others)
	all := append(own, beside...)
	slices.SortStableFunc(all, func(a, b store.WorkExecution) int { return storeTime(b.StartedAt).Compare(storeTime(a.StartedAt)) })
	seen, newest := map[string]bool{}, map[string]int{}
	for _, e := range all {
		if !seen[e.ID] {
			seen[e.ID] = true
			r.addAgent(r.agent(e), newest)
		}
	}
	slices.SortStableFunc(r.out.Agents, func(a, b WorkItemAgent) int { return agentOrder(a) - agentOrder(b) })
	return err
}

// addAgent adds an agent, or counts it before the newest of its role; newest
// is where each is. One that can be opened is never only counted.
func (r *workThreadsReader) addAgent(agent WorkItemAgent, newest map[string]int) {
	i, had := newest[agent.group()]
	switch {
	case had && agent.AgentID == "":
		r.out.Agents[i].Earlier++
		return
	case !had:
		newest[agent.group()] = len(r.out.Agents)
	}
	r.out.Agents = append(r.out.Agents, agent)
}

// group is what one row of ended agents is of: a role on a task, or the
// reviewers and briefers of any.
func (a WorkItemAgent) group() string {
	if a.Role == WorkAgentReviewer || a.Role == WorkAgentBriefer {
		return a.Role
	}
	return a.Role + " " + a.TaskID
}

// agentOrder puts those that run first.
func agentOrder(a WorkItemAgent) int {
	if a.AgentID != "" {
		return 0
	}
	return 1
}

func (r *workThreadsReader) agent(e store.WorkExecution) WorkItemAgent {
	out := WorkItemAgent{ExecutionID: e.ID, TaskID: e.TaskID, Role: r.role(e), Kind: e.Kind, Status: e.Status, EndedAt: storeTime(e.EndedAt), Since: storeTime(e.StartedAt)}
	for _, fact := range r.f.Agents {
		if fact.ExecutionID == e.ID {
			out.Activity, out.Status = fact.Activity, fact.Status
			if !fact.ActivityAt.IsZero() {
				out.Since = fact.ActivityAt
			}
		}
	}
	if e.Session == store.ExecutionRunning || e.Session == WorkAgentInterrupted {
		out.AgentID = AgentSlotKey(e.TaskID, e.Slot)
		out.Activity, out.Status = firstNonEmpty(out.Activity, e.Activity), e.Session
	}
	return out
}

// role is what an agent is to the item.
func (r *workThreadsReader) role(e store.WorkExecution) string {
	if role := r.reviewRole(e); role != "" {
		return role
	}
	if IsNamedSlot(e.Slot) {
		return words(e.Slot)
	}
	if e.Role != "" {
		return e.Role
	}
	if e.TaskID != "" && slices.ContainsFunc(r.f.Loops, func(loop WorkLoopFact) bool { return loop.AuthorTask == e.TaskID }) {
		return WorkAgentAuthor
	}
	return WorkAgentAlone
}

// reviewRole is the role of a reviewer or briefer, "" for another agent.
func (r *workThreadsReader) reviewRole(e store.WorkExecution) string {
	if e.Slot == SlotReviewer || e.StartKind == string(StartReview) || slices.Contains(r.reviewers, e.ID) {
		return WorkAgentReviewer
	}
	if e.Slot == SlotBriefer || e.StartKind == string(StartBrief) || slices.Contains(r.briefers, e.ID) {
		return WorkAgentBriefer
	}
	return ""
}

// readAttention reads what Attention has open of the item.
func (r *workThreadsReader) readAttention(ctx context.Context) error {
	links, err := r.db.ListWorkLinksForTasks(ctx, r.f.TaskID)
	if err != nil {
		return err
	}
	tied := map[string]bool{}
	for _, link := range links {
		tied[link.ThreadID] = tied[link.ThreadID] || link.Kind == store.WorkLinkAttention
	}
	items, err := NewAttentionService(r.db, nil).List(ctx, AttentionFilter{})
	for _, item := range items {
		// The item's own decision is its page's head.
		if tied[item.ID] && item.Producer != WorkAttentionProducer {
			r.out.Attention = append(r.out.Attention, WorkItemAttention{ID: item.ID, Title: item.Title, Reason: item.Reason, Tier: item.Tier, Since: storeTime(item.CreatedAt), Navigation: item.Navigation})
		}
	}
	return err
}
