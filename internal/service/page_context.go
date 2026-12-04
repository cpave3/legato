package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/engine/workflow"
)

// PageService answers the browser extension's sidebar (LEG-795): what a page
// is, what Legato has for it, the workflows that fit it and the operator's
// favourites on that kind of page. Reading the address is ReadPage; fitting
// a workflow is FitWorkflow.
type PageService struct {
	db        *store.Store
	providers TicketProviderLister
	loops     PageReviewLoops
}

// PageReviewLoops finds the review loop that holds a pull request
// (ReviewLoopLookup), which a handoff may hold with no run on the page.
type PageReviewLoops interface {
	ActiveReviewLoop(ctx context.Context, repo string, pr int) (*FoundReviewLoop, error)
}

// ErrPageUnreadable is an address Legato reads no page of: not http(s).
var ErrPageUnreadable = errors.New("Legato reads http and https pages only")

// ErrPageFavoritesInvalid is a favourites list Legato refuses.
var ErrPageFavoritesInvalid = errors.New("invalid favourites")

// pageRunLimit is how many runs a page lists, newest first.
const pageRunLimit = 20

// NewPageService reads pages with the ticket providers' sites (nil for
// GitHub's pages only).
func NewPageService(db *store.Store, providers TicketProviderLister) *PageService {
	return &PageService{db: db, providers: providers}
}

// SetReviewLoops lets a pull request's page show the loop that holds it.
func (p *PageService) SetReviewLoops(loops PageReviewLoops) { p.loops = loops }

// PageQuery is a page to answer for, with the workflows and repository
// presets as they are now.
type PageQuery struct {
	URL string
	// Key is a ticket key the extension read from the page itself.
	Key         string
	Definitions []*workflow.Definition
	Presets     []workflow.RepositoryPreset
}

// PageTask is the card a page's work is on.
type PageTask struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Column string `json:"column"`
}

// PageView is the sidebar's answer for a page.
type PageView struct {
	Kind   PageKind    `json:"kind"`
	ID     string      `json:"id"`
	Values []PageValue `json:"values"`
	Task   *PageTask   `json:"task,omitempty"`
	// Ticket is the ticket a provider's page shows; with no Task, it is not
	// on the board yet.
	Ticket *PageTicket `json:"ticket,omitempty"`
	// Runs are the runs on the page's work, newest first.
	Runs []store.WorkflowRun `json:"runs"`
	// ReviewLoop is the loop that holds a pull request.
	ReviewLoop *FoundReviewLoop `json:"review_loop,omitempty"`
	Workflows  []PageWorkflow   `json:"workflows"`
	// Favorites are the operator's favourite workflows on this kind of
	// page, in order.
	Favorites []string `json:"favorites"`
}

func (p *PageService) ticketProviders(ctx context.Context) []TicketProviderInfo {
	if p.providers == nil {
		return nil
	}
	return p.providers.TicketProviders(ctx)
}

// Kinds are the kinds of page Legato reads now.
func (p *PageService) Kinds(ctx context.Context) []PageKind {
	return PageKinds(p.ticketProviders(ctx))
}

// Page answers for a page.
func (p *PageService) Page(ctx context.Context, q PageQuery) (PageView, error) {
	read := ReadPage(q.URL, q.Key, p.ticketProviders(ctx))
	if read.Kind.ID == "" {
		return PageView{}, ErrPageUnreadable
	}
	view := PageView{Kind: read.Kind, ID: read.ID, Values: append([]PageValue{}, read.Values...), Ticket: read.Ticket, Runs: []store.WorkflowRun{}, Workflows: []PageWorkflow{}}

	task, err := p.pageTask(ctx, read)
	if err != nil {
		return PageView{}, err
	}
	switch {
	case task != nil:
		view.Task = &PageTask{ID: task.ID, Title: task.Title, Column: task.Status}
		note := "the card that tracks this pull request"
		if read.Ticket != nil {
			note = "the card imported from " + read.Ticket.Key
		}
		view.Values = append(view.Values, PageValue{Name: "task", Type: "task", Value: task.ID, Note: note})
	case read.Ticket != nil:
		view.Values = append(view.Values, PageValue{Name: "task", Type: "task", Value: read.Ticket.Key, Pending: true, Note: "imported to the board when the run starts"})
	}
	if read.Repo != "" {
		if preset, ok := presetFor(q.Presets, read.Repo); ok {
			view.Values = append(view.Values, PageValue{Name: "repository", Type: "repository", Value: preset.Name, Note: "the preset for " + preset.Repo})
		}
	}

	if view.Runs, err = p.pageRuns(ctx, read, view.Task); err != nil {
		return PageView{}, err
	}
	if read.PR > 0 && p.loops != nil {
		if loop, err := p.loops.ActiveReviewLoop(ctx, read.Repo, read.PR); err == nil && loop != nil {
			view.ReviewLoop = loop
		}
	}

	favorites, err := p.db.ListWorkflowFavorites(ctx)
	if err != nil {
		return PageView{}, err
	}
	view.Favorites = favorites[read.Kind.ID]
	if view.Favorites == nil {
		view.Favorites = []string{}
	}
	for _, definition := range q.Definitions {
		offered, ok := FitWorkflow(definition, read.Kind.ID, view.Values)
		if !ok {
			continue
		}
		offered.Favorite = slices.Contains(view.Favorites, definition.Name)
		view.Workflows = append(view.Workflows, offered)
	}
	slices.SortStableFunc(view.Workflows, func(a, b PageWorkflow) int { return strings.Compare(a.Title, b.Title) })
	return view, nil
}

// pageTask is the card the page's work is on: the card tracking a pull
// request, or a ticket's imported card.
func (p *PageService) pageTask(ctx context.Context, read ReadPageResult) (*store.Task, error) {
	id := ""
	switch {
	case read.PR > 0:
		id = prCard(ctx, p.db, read.Repo, read.PR)
	case read.Ticket != nil:
		id = read.Ticket.Key
	}
	if id == "" {
		return nil, nil
	}
	task, err := p.db.GetTask(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	// A key another provider's ticket holds is not this ticket's card.
	if read.Ticket != nil && (task.Provider == nil || *task.Provider != read.Ticket.Provider) {
		return nil, nil
	}
	if task.ArchivedAt != nil {
		return nil, nil
	}
	return task, nil
}

// prCard is the card a pull request is on: one tracking it on a branch,
// else one whose own pull request it is (a link made before branches were
// tracked).
func prCard(ctx context.Context, db *store.Store, repo string, number int) string {
	if tracked := trackedPRTask(ctx, db, repo, number); tracked != "" {
		return tracked
	}
	places, err := db.ListWorkPRsByID(ctx, []string{WorkPRID(repo, number)})
	if err != nil {
		return ""
	}
	for _, place := range places {
		if place.TaskID != "" && !place.Archived {
			return place.TaskID
		}
	}
	return ""
}

// pageRuns are the runs on a page's work: those whose inputs name it (its
// pull request, issue, repository or ticket), and the card's.
func (p *PageService) pageRuns(ctx context.Context, read ReadPageResult, task *PageTask) ([]store.WorkflowRun, error) {
	var filters []map[string]string
	switch {
	case read.PR > 0:
		filters = append(filters, map[string]string{"repo": read.Repo, "pr_number": strconv.Itoa(read.PR)})
	case read.Issue > 0:
		filters = append(filters, map[string]string{"repo": read.Repo, "issue_number": strconv.Itoa(read.Issue)})
	case read.Repo != "":
		filters = append(filters, map[string]string{"repo": read.Repo})
	case read.Ticket != nil:
		// A run the page's ticket value started, as FitWorkflow fills it.
		filters = append(filters, map[string]string{"ticket": read.Ticket.Key})
	}
	byID := map[string]store.WorkflowRun{}
	for _, inputs := range filters {
		runs, err := p.db.ListWorkflowRuns(ctx, store.WorkflowRunFilter{Inputs: inputs, Limit: pageRunLimit})
		if err != nil {
			return nil, err
		}
		for _, run := range runs {
			byID[run.ID] = run
		}
	}
	if task != nil {
		runs, err := taskRuns(ctx, p.db, task.ID)
		if err != nil {
			return nil, err
		}
		for _, run := range runs {
			byID[run.ID] = run
		}
	}
	runs := make([]store.WorkflowRun, 0, len(byID))
	for _, run := range byID {
		// The sidebar needs neither, and a definition is large.
		run.DefinitionJSON, run.OutputsJSON = "", ""
		runs = append(runs, run)
	}
	slices.SortFunc(runs, func(a, b store.WorkflowRun) int {
		if c := strings.Compare(b.CreatedAt, a.CreatedAt); c != 0 {
			return c
		}
		return strings.Compare(b.ID, a.ID)
	})
	if len(runs) > pageRunLimit {
		runs = runs[:pageRunLimit]
	}
	if err := p.db.AttachWorkflowStepSummaries(ctx, runs); err != nil {
		return nil, err
	}
	return runs, nil
}

// presetFor is the one preset of a repository; none, or several, give none.
func presetFor(presets []workflow.RepositoryPreset, repo string) (workflow.RepositoryPreset, bool) {
	var found []workflow.RepositoryPreset
	for _, preset := range presets {
		if strings.EqualFold(preset.Repo, repo) {
			found = append(found, preset)
		}
	}
	if len(found) != 1 {
		return workflow.RepositoryPreset{}, false
	}
	return found[0], true
}

// PageFavorites are the operator's favourite workflows on each kind of
// page, each kind's in order.
func (p *PageService) PageFavorites(ctx context.Context) (map[string][]string, error) {
	return p.db.ListWorkflowFavorites(ctx)
}

// maxPageFavorites bounds a kind's list.
const maxPageFavorites = 50

// SetPageFavorites replaces a kind of page's favourite workflows, in order.
func (p *PageService) SetPageFavorites(ctx context.Context, kind string, workflows []string) error {
	if !workflow.ValidPageKind(kind) {
		return fmt.Errorf("%w: page kind %q must be <site>.<kind>, such as github.pr, or site:<host>", ErrPageFavoritesInvalid, kind)
	}
	if len(workflows) > maxPageFavorites {
		return fmt.Errorf("%w: at most %d workflows", ErrPageFavoritesInvalid, maxPageFavorites)
	}
	seen := map[string]bool{}
	for _, name := range workflows {
		if strings.TrimSpace(name) == "" || seen[name] {
			return fmt.Errorf("%w: workflow names must be given once each", ErrPageFavoritesInvalid)
		}
		seen[name] = true
	}
	return p.db.SetWorkflowFavorites(ctx, kind, workflows)
}
