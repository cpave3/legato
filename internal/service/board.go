package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/engine/attachments"
	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
)

// ErrRemoteTaskReadOnly marks fields whose source of truth is a remote provider.
var ErrRemoteTaskReadOnly = errors.New("remote task field is read-only")

type boardService struct {
	store       *store.Store
	bus         *events.Bus
	attachments *attachments.Cache
	agents      TaskAgentsStopper   // stops a task's agents when it is deleted or archived; nil stops none
	knowledge   TaskKnowledgeReader // the pages a task wrote, for its activity; nil lists none
}

// TaskKnowledgeHolder is a board service that lists, in a task's activity,
// the knowledge pages the task wrote.
type TaskKnowledgeHolder interface {
	SetKnowledge(TaskKnowledgeReader)
}

func (b *boardService) SetKnowledge(knowledge TaskKnowledgeReader) { b.knowledge = knowledge }

// TaskAgentsHolder is a board service that stops a task's agents, in every
// slot, when the task is deleted or archived.
type TaskAgentsHolder interface {
	SetTaskAgents(TaskAgentsStopper)
}

func (b *boardService) SetTaskAgents(agents TaskAgentsStopper) { b.agents = agents }

// stopAgents ends every slot's agent of a task that is going away.
func (b *boardService) stopAgents(ctx context.Context, taskID string) {
	if b.agents == nil {
		return
	}
	if err := b.agents.StopTaskAgents(ctx, taskID); err != nil {
		log.Printf("stopping the agents of %s: %v", taskID, err)
	}
}

// NewBoardService creates a BoardService backed by the given store and event bus.
func NewBoardService(s *store.Store, bus *events.Bus, attachmentCache ...*attachments.Cache) BoardService {
	cache := attachments.NewCache(attachments.DefaultRoot(), 0)
	if len(attachmentCache) > 0 && attachmentCache[0] != nil {
		cache = attachmentCache[0]
	}
	return &boardService{store: s, bus: bus, attachments: cache}
}

func (b *boardService) ListColumns(ctx context.Context) ([]Column, error) {
	mappings, err := b.store.ListColumnMappings(ctx)
	if err != nil {
		return nil, err
	}
	cols := make([]Column, len(mappings))
	for i, m := range mappings {
		cols[i] = Column{Name: m.ColumnName, SortOrder: m.SortOrder}
	}
	return cols, nil
}

func (b *boardService) ListCards(ctx context.Context, column string) ([]Card, error) {
	return b.ListCardsByWorkspace(ctx, column, store.WorkspaceView{Kind: store.ViewAll})
}

func (b *boardService) ListCardsByWorkspace(ctx context.Context, column string, view store.WorkspaceView) ([]Card, error) {
	// Validate column exists
	mappings, err := b.store.ListColumnMappings(ctx)
	if err != nil {
		return nil, err
	}
	found := false
	for _, m := range mappings {
		if m.ColumnName == column {
			found = true
			break
		}
	}
	if !found {
		return nil, fmt.Errorf("column %q not found", column)
	}

	tasks, err := b.store.ListTasksByStatusAndWorkspace(ctx, column, view)
	if err != nil {
		return nil, err
	}

	// Build workspace lookup for populating card workspace names
	var wsLookup map[int]store.Workspace
	if view.Kind == store.ViewAll {
		workspaces, wsErr := b.store.ListWorkspaces(ctx)
		if wsErr == nil {
			wsLookup = make(map[int]store.Workspace, len(workspaces))
			for _, w := range workspaces {
				wsLookup[w.ID] = w
			}
		}
	}

	origins, away, err := b.handoffMarks(ctx)
	if err != nil {
		return nil, err
	}

	cards := make([]Card, len(tasks))
	for i, t := range tasks {
		issueType, url := "", ""
		var meta map[string]string
		if t.RemoteMeta != nil {
			if json.Unmarshal([]byte(*t.RemoteMeta), &meta) == nil {
				issueType = meta["issue_type"]
				url = meta["url"]
			}
		}
		remoteID := ""
		if t.RemoteID != nil {
			remoteID = *t.RemoteID
		}
		provider := ""
		if t.Provider != nil {
			provider = *t.Provider
		}
		cards[i] = Card{
			ID:            t.ID,
			Title:         t.Title,
			Priority:      t.Priority,
			IssueType:     issueType,
			Status:        t.Status,
			Provider:      provider,
			RemoteID:      remoteID,
			URL:           url,
			SortOrder:     t.SortOrder,
			HasWarning:    hasPushFailure(ctx, b.store, t.ID),
			HasWorktree:   t.WorktreePath != nil && *t.WorktreePath != "",
			WorkspaceID:   t.WorkspaceID,
			HandedOffFrom: origins[t.ID],
			Away:          away[t.ID],
		}
		if provider == "burnlite" {
			cards[i].BlockedBy = splitList(meta["blocked_by"])
			cards[i].Milestone = meta["epic_key"]
			cards[i].Labels = splitList(meta["labels"])
		}
		if wsLookup != nil && t.WorkspaceID != nil {
			if ws, ok := wsLookup[*t.WorkspaceID]; ok {
				cards[i].WorkspaceName = ws.Name
				if ws.Color != nil {
					cards[i].WorkspaceColor = *ws.Color
				}
			}
		}
	}
	return cards, nil
}

// RefuseAway is ErrTaskAway (naming the worker) when the task is away on a
// worker, else nil; a caller that starts work in the background asks it
// first.
func (b *boardService) RefuseAway(ctx context.Context, taskID string) error {
	return RefuseAway(ctx, b.store, taskID)
}

// handoffMarks are the handoffs a card shows: on a worker, the main each
// handed-off card came from; on a main, the worker each away task is on.
func (b *boardService) handoffMarks(ctx context.Context) (map[string]*HandoffOrigin, map[string]*AwayTask, error) {
	handoffs, err := b.store.ListOpenHandoffs(ctx)
	if err != nil {
		return nil, nil, err
	}
	origins := make(map[string]*HandoffOrigin, len(handoffs))
	for _, h := range handoffs {
		origins[h.TaskID] = &HandoffOrigin{MainName: h.MainName, MainTaskID: h.MainTaskID}
	}
	awayTasks, err := b.store.ListAwayTasks(ctx)
	if err != nil {
		return nil, nil, err
	}
	away := make(map[string]*AwayTask, len(awayTasks))
	for _, a := range awayTasks {
		task := awayTaskFromRow(a)
		away[a.TaskID] = &task
	}
	return origins, away, nil
}

func (b *boardService) TaskActivity(ctx context.Context, id string) (*TaskActivity, error) {
	if _, err := b.store.GetTask(ctx, id); err != nil {
		return nil, err
	}
	reviews, err := b.store.ListReviewToursByTask(ctx, id)
	if err != nil {
		return nil, err
	}
	plans, err := b.store.ListPlansByTask(ctx, id)
	if err != nil {
		return nil, err
	}
	runs, err := taskRuns(ctx, b.store, id)
	if err != nil {
		return nil, err
	}
	if err := b.store.AttachWorkflowStepSummaries(ctx, runs); err != nil {
		return nil, err
	}
	activity := &TaskActivity{Reviews: reviews, Plans: plans, WorkflowRuns: make([]TaskWorkflowActivity, 0, len(runs))}
	for _, run := range runs {
		view, viewErr := b.store.GetWorkflowRun(ctx, run.ID)
		if viewErr != nil {
			return nil, viewErr
		}
		activity.WorkflowRuns = append(activity.WorkflowRuns, TaskWorkflowActivity{Run: run, Workflow: workflowTitle(run), Artifacts: view.Artifacts})
	}
	if activity.Designs, err = taskDesigns(ctx, b.store, id); err != nil {
		return nil, err
	}
	if activity.Delegations, err = taskDelegations(ctx, b.store, id); err != nil {
		return nil, err
	}
	activity.Knowledge = b.taskKnowledge(ctx, id)
	return activity, nil
}

// taskKnowledge is the pages a task wrote. Its failure (a vault that is
// missing, say) is logged and leaves the section empty: the rest of the
// task's activity does not depend on it.
func (b *boardService) taskKnowledge(ctx context.Context, id string) []KnowledgePageActivity {
	if b.knowledge == nil {
		return nil
	}
	pages, err := b.knowledge.TaskPages(ctx, id)
	if err != nil {
		log.Printf("task %s activity: knowledge pages: %v", id, err)
		return nil
	}
	return pages
}

// workflowTitle is the title of a run's workflow, as its definition has it,
// else the workflow's name.
func workflowTitle(run store.WorkflowRun) string {
	var definition struct {
		Title string `json:"title"`
	}
	if json.Unmarshal([]byte(run.DefinitionJSON), &definition) == nil && strings.TrimSpace(definition.Title) != "" {
		return definition.Title
	}
	return run.WorkflowName
}

// taskDesigns is a task's designs as its activity lists them, newest first.
func taskDesigns(ctx context.Context, s *store.Store, taskID string) ([]TaskDesignActivity, error) {
	designs, err := s.ListDesignsByTask(ctx, taskID)
	if err != nil {
		return nil, err
	}
	out := make([]TaskDesignActivity, 0, len(designs))
	for _, d := range designs {
		out = append(out, TaskDesignActivity{ID: d.ID, Name: d.Name, Title: d.Title, Status: d.Status, Revision: d.LatestRevision, UpdatedAt: d.UpdatedAt})
	}
	return out, nil
}

func (b *boardService) GetCard(ctx context.Context, id string) (*CardDetail, error) {
	t, err := b.store.GetTask(ctx, id)
	if err != nil {
		return nil, err
	}
	detail := taskToCardDetail(t)
	sessions, err := b.store.ListTaskNativeSessions(ctx, id)
	if err != nil {
		return nil, err
	}
	for _, saved := range sessions {
		detail.ResumableAgentKinds = append(detail.ResumableAgentKinds, saved.AgentKind)
		if saved.AgentKind == "chimera" {
			detail.HasChimeraSession = true
		}
	}
	notes, err := b.store.ListTaskNotes(ctx, id)
	if err != nil {
		return nil, err
	}
	detail.Notes = notes
	branches, err := b.store.ListTaskBranches(ctx, id)
	if err != nil {
		return nil, err
	}
	detail.PullRequests = TaskPullRequests(t, branches)
	shareStatus(detail)
	detail.Branches = TrackedBranchViews(branches)
	if err := b.addAttachments(detail); err != nil {
		return nil, err
	}
	return detail, nil
}

func (b *boardService) MoveCard(ctx context.Context, id string, targetColumn string) error {
	return moveCard(ctx, b.store, b.bus, id, targetColumn, false)
}

func moveCard(ctx context.Context, taskStore *store.Store, bus *events.Bus, id string, targetColumn string, recordLocalMove bool) error {
	t, err := taskStore.GetTask(ctx, id)
	if err != nil {
		return err
	}
	if err := RefuseAway(ctx, taskStore, id); err != nil {
		return err
	}
	// A reviewed handoff's author is done only once its feedback is.
	if strings.EqualFold(targetColumn, "Done") {
		if err := RefuseUnansweredReview(ctx, taskStore, id); err != nil {
			return err
		}
	}

	// Validate target column exists
	mappings, err := taskStore.ListColumnMappings(ctx)
	if err != nil {
		return err
	}
	found := false
	for _, m := range mappings {
		if m.ColumnName == targetColumn {
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("column %q not found", targetColumn)
	}

	// No-op locally if already in target column. Provider-aware moves still
	// refresh conflict metadata so a failed remote transition can be retried.
	if t.Status == targetColumn {
		if recordLocalMove && t.Provider != nil {
			t.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
			meta := parseRemoteMeta(t.RemoteMeta)
			meta.LocalMoveAt = t.UpdatedAt
			t.RemoteMeta = encodeRemoteMeta(meta)
			return taskStore.UpdateTask(ctx, *t)
		}
		return nil
	}

	// Find max sort_order in target column to place at end
	targetCards, err := taskStore.ListTasksByStatus(ctx, targetColumn)
	if err != nil {
		return err
	}
	newOrder := 0
	for _, c := range targetCards {
		if c.SortOrder >= newOrder {
			newOrder = c.SortOrder + 1
		}
	}

	fromColumn := t.Status
	t.Status = targetColumn
	t.SortOrder = newOrder
	t.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	if recordLocalMove && t.Provider != nil {
		meta := parseRemoteMeta(t.RemoteMeta)
		meta.LocalMoveAt = t.UpdatedAt
		t.RemoteMeta = encodeRemoteMeta(meta)
	}
	taskSnapshot, _ := json.Marshal(workflowTaskContext(t))
	transition := store.TaskTransition{ID: workflowID("tt-"), TaskID: id, Source: "local", FromColumn: fromColumn, ToColumn: targetColumn, TaskJSON: string(taskSnapshot)}
	if err := taskStore.RecordTaskTransition(ctx, transition, *t); err != nil {
		return err
	}

	if bus != nil {
		bus.Publish(events.Event{
			Type:    events.EventCardMoved,
			Payload: map[string]string{"id": id, "from": fromColumn, "to": targetColumn, "transition_id": transition.ID},
			At:      time.Now(),
		})
	}
	return nil
}

// PlaceCard moves a card within its column to just before the card
// beforeID, or to the end when beforeID is empty. A beforeID that is not a
// card in the same column is store.ErrConflict: the board changed since it
// was drawn.
func (b *boardService) PlaceCard(ctx context.Context, id, beforeID string) error {
	if err := RefuseAway(ctx, b.store, id); err != nil {
		return err
	}
	if err := b.store.PlaceTask(ctx, id, beforeID); err != nil {
		return err
	}
	b.bus.Publish(events.Event{
		Type:    events.EventCardUpdated,
		Payload: map[string]string{"id": id},
		At:      time.Now(),
	})
	return nil
}

func (b *boardService) SearchCards(ctx context.Context, query string) ([]Card, error) {
	mappings, err := b.store.ListColumnMappings(ctx)
	if err != nil {
		return nil, err
	}

	var results []Card
	for _, m := range mappings {
		tasks, err := b.store.ListTasksByStatus(ctx, m.ColumnName)
		if err != nil {
			return nil, err
		}
		for _, t := range tasks {
			if query == "" || containsInsensitive(t.ID, query) || containsInsensitive(t.Title, query) {
				issueType := ""
				if t.RemoteMeta != nil {
					var meta map[string]string
					if json.Unmarshal([]byte(*t.RemoteMeta), &meta) == nil {
						issueType = meta["issue_type"]
					}
				}
				results = append(results, Card{
					ID:        t.ID,
					Title:     t.Title,
					Priority:  t.Priority,
					IssueType: issueType,
					Status:    t.Status,
					SortOrder: t.SortOrder,
				})
			}
		}
	}
	archived, err := b.store.ListArchivedTasks(ctx)
	if err != nil {
		return nil, err
	}
	for _, t := range archived {
		if query == "" || containsInsensitive(t.ID, query) || containsInsensitive(t.Title, query) {
			results = append(results, taskToCard(t))
		}
	}
	return results, nil
}

// splitList is a comma-separated remote_meta field as a list; nil for none.
func splitList(raw string) []string {
	var out []string
	for _, part := range strings.Split(raw, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

func taskToCard(t store.Task) Card {
	issueType := ""
	if t.RemoteMeta != nil {
		var meta map[string]string
		if json.Unmarshal([]byte(*t.RemoteMeta), &meta) == nil {
			issueType = meta["issue_type"]
		}
	}
	return Card{ID: t.ID, Title: t.Title, Priority: t.Priority, IssueType: issueType, Status: t.Status, SortOrder: t.SortOrder}
}

func (b *boardService) ExportCardContext(ctx context.Context, id string, format ExportFormat) (string, error) {
	t, err := b.store.GetTask(ctx, id)
	if err != nil {
		return "", err
	}
	detail := taskToCardDetail(t)
	notes, err := b.store.ListTaskNotes(ctx, id)
	if err != nil {
		return "", err
	}
	detail.Notes = notes
	branches, err := b.store.ListTaskBranches(ctx, id)
	if err != nil {
		return "", err
	}
	detail.PullRequests = TaskPullRequests(t, branches)
	shareStatus(detail)
	if err := b.addAttachments(detail); err != nil {
		return "", err
	}

	switch format {
	case ExportFormatDescription:
		return formatDescription(detail), nil
	case ExportFormatFull:
		return formatFull(detail), nil
	default:
		return "", fmt.Errorf("unsupported export format: %d", format)
	}
}

func (b *boardService) CreateTask(ctx context.Context, title, description, column, priority string, workspaceID *int) (*Card, error) {
	id := store.GenerateTaskID()
	now := time.Now().UTC().Format(time.RFC3339)

	task := store.Task{
		ID:            id,
		Title:         title,
		Description:   description,
		DescriptionMD: description,
		Status:        column,
		Priority:      priority,
		WorkspaceID:   workspaceID,
		CreatedAt:     now,
		UpdatedAt:     now,
	}

	// Place at end of column
	existing, err := b.store.ListTasksByStatus(ctx, column)
	if err == nil {
		maxOrder := 0
		for _, t := range existing {
			if t.SortOrder >= maxOrder {
				maxOrder = t.SortOrder + 1
			}
		}
		task.SortOrder = maxOrder
	}

	if err := b.store.CreateTask(ctx, task); err != nil {
		return nil, err
	}

	b.refreshed(task.ID)

	return &Card{
		ID:        id,
		Title:     title,
		Priority:  priority,
		Status:    column,
		SortOrder: task.SortOrder,
	}, nil
}

// refreshed says cards changed beyond a move or their place.
func (b *boardService) refreshed(ids ...string) {
	b.bus.Publish(cardsChanged(events.EventCardsRefreshed, ids))
}

func (b *boardService) DeleteTask(ctx context.Context, id string) error {
	// Verify the task exists
	if _, err := b.store.GetTask(ctx, id); err != nil {
		return err
	}
	if err := RefuseAway(ctx, b.store, id); err != nil {
		return err
	}
	if err := RefuseHandedOff(ctx, b.store, id); err != nil {
		return err
	}
	b.stopAgents(ctx, id)

	if err := b.store.DeleteTask(ctx, id); err != nil {
		return err
	}

	b.refreshed(id)
	return nil
}

func (b *boardService) UpdateTaskDescription(ctx context.Context, id, description string) error {
	t, err := b.store.GetTask(ctx, id)
	if err != nil {
		return err
	}
	if err := RefuseAway(ctx, b.store, id); err != nil {
		return err
	}
	t.Description = description
	t.DescriptionMD = description
	t.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	if err := b.store.UpdateTask(ctx, *t); err != nil {
		return err
	}
	b.refreshed(id)
	return nil
}

func (b *boardService) UpdateTaskTitle(ctx context.Context, id, title string) error {
	if title == "" {
		return fmt.Errorf("title cannot be empty")
	}
	t, err := b.store.GetTask(ctx, id)
	if err != nil {
		return err
	}
	if err := RefuseAway(ctx, b.store, id); err != nil {
		return err
	}
	if t.Provider != nil {
		return fmt.Errorf("%w: cannot edit title of remote task %s", ErrRemoteTaskReadOnly, id)
	}
	t.Title = title
	t.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	if err := b.store.UpdateTask(ctx, *t); err != nil {
		return err
	}
	b.refreshed(id)
	return nil
}

func (b *boardService) SetTaskMetadata(ctx context.Context, taskID, path string, value any) error {
	parts, err := store.ValidateTaskMetadataPath(path)
	if err != nil {
		return err
	}
	if err := RefuseAway(ctx, b.store, taskID); err != nil {
		return err
	}
	if err := b.store.SetTaskMetadata(ctx, taskID, parts, value); err != nil {
		return err
	}
	b.refreshed(taskID)
	return nil
}

func (b *boardService) UpdateTaskWorkspace(ctx context.Context, id string, workspaceID *int) error {
	if _, err := b.store.GetTask(ctx, id); err != nil {
		return err
	}
	if err := RefuseAway(ctx, b.store, id); err != nil {
		return err
	}
	if err := b.store.UpdateTaskWorkspace(ctx, id, workspaceID); err != nil {
		return err
	}
	b.refreshed(id)
	return nil
}

// CreateWorkspace creates a workspace by name and optional colour, or
// reports the one that already has the name. Names match ignoring case
// (and surrounding whitespace), so a name seeded from config is a
// duplicate too, and a duplicate is returned as stored: its colour, path
// and tasks are never overwritten. The second result is whether the
// workspace already existed. A new workspace goes after the last one.
func (b *boardService) CreateWorkspace(ctx context.Context, input CreateWorkspaceInput) (Workspace, bool, error) {
	name, err := ValidateWorkspaceName(input.Name)
	if err != nil {
		return Workspace{}, false, err
	}
	color, err := NormalizeWorkspaceColor(input.Color)
	if err != nil {
		return Workspace{}, false, err
	}
	existing, err := b.store.ListWorkspaces(ctx)
	if err != nil {
		return Workspace{}, false, err
	}
	if found, ok := FindWorkspaceByName(storeWorkspacesToService(existing), name); ok {
		return found, true, nil
	}
	sortOrder := 0
	for _, workspace := range existing {
		if workspace.SortOrder+1 > sortOrder {
			sortOrder = workspace.SortOrder + 1
		}
	}
	id, err := b.store.CreateWorkspace(ctx, store.Workspace{Name: name, Color: &color, SortOrder: sortOrder})
	if err != nil {
		// A name taken between the check and the insert: report the
		// existing one instead of failing the creation.
		if stored, listErr := b.store.ListWorkspaces(ctx); listErr == nil {
			if found, ok := FindWorkspaceByName(storeWorkspacesToService(stored), name); ok {
				return found, true, nil
			}
		}
		return Workspace{}, false, err
	}
	return Workspace{ID: id, Name: name, Color: color}, false, nil
}

// storeWorkspacesToService converts stored workspaces to the service's
// shape, for a duplicate lookup.
func storeWorkspacesToService(stored []store.Workspace) []Workspace {
	result := make([]Workspace, len(stored))
	for i, w := range stored {
		result[i] = Workspace{ID: w.ID, Name: w.Name}
		if w.Color != nil {
			result[i].Color = *w.Color
		}
	}
	return result
}

func (b *boardService) ListWorkspaces(ctx context.Context) ([]Workspace, error) {
	ws, err := b.store.ListWorkspaces(ctx)
	if err != nil {
		return nil, err
	}
	result := make([]Workspace, len(ws))
	for i, w := range ws {
		result[i] = Workspace{ID: w.ID, Name: w.Name}
		if w.Color != nil {
			result[i].Color = *w.Color
		}
	}
	return result, nil
}

// doneColumnName finds the column named "Done" (case-insensitive).
func (b *boardService) doneColumnName(ctx context.Context) (string, error) {
	mappings, err := b.store.ListColumnMappings(ctx)
	if err != nil {
		return "", err
	}
	for _, m := range mappings {
		if toLower(m.ColumnName) == "done" {
			return m.ColumnName, nil
		}
	}
	return "", fmt.Errorf("no Done column found")
}

func (b *boardService) ArchiveDoneCards(ctx context.Context) (int, error) {
	doneCol, err := b.doneColumnName(ctx)
	if err != nil {
		return 0, err
	}
	tasks, err := b.store.ListTasksByStatus(ctx, doneCol)
	if err != nil {
		return 0, err
	}
	// An away task stays: it can change only on its worker. So does a card
	// a main handed to this worker: it goes back to its main.
	kept := tasks[:0]
	for _, task := range tasks {
		if RefuseAway(ctx, b.store, task.ID) == nil && RefuseHandedOff(ctx, b.store, task.ID) == nil {
			kept = append(kept, task)
		}
	}
	tasks = kept
	archived := make([]string, 0, len(tasks))
	for _, task := range tasks {
		b.stopAgents(ctx, task.ID)
		archived = append(archived, task.ID)
	}
	count, err := b.store.ArchiveTasksByStatus(ctx, doneCol)
	if err != nil {
		return 0, err
	}
	for _, task := range tasks {
		if err := b.attachments.Remove(task.ID); err != nil {
			return int(count), err
		}
	}
	b.refreshed(archived...)
	return int(count), nil
}

func (b *boardService) ArchiveTask(ctx context.Context, id string) error {
	t, err := b.store.GetTask(ctx, id)
	if err != nil {
		return err
	}
	if err := RefuseAway(ctx, b.store, id); err != nil {
		return err
	}
	if err := RefuseHandedOff(ctx, b.store, id); err != nil {
		return err
	}
	doneCol, err := b.doneColumnName(ctx)
	if err != nil {
		return err
	}
	if t.Status != doneCol {
		return fmt.Errorf("can only archive tasks in %q column", doneCol)
	}
	b.stopAgents(ctx, id)
	if err := b.store.ArchiveTask(ctx, id); err != nil {
		return err
	}
	if err := b.attachments.Remove(id); err != nil {
		return err
	}
	b.refreshed(id)
	return nil
}

func (b *boardService) ListArchivedTasks(ctx context.Context) ([]Card, error) {
	tasks, err := b.store.ListArchivedTasks(ctx)
	if err != nil {
		return nil, err
	}
	workspaces, err := b.store.ListWorkspaces(ctx)
	if err != nil {
		return nil, err
	}
	workspaceByID := make(map[int]store.Workspace, len(workspaces))
	for _, workspace := range workspaces {
		workspaceByID[workspace.ID] = workspace
	}
	cards := make([]Card, len(tasks))
	for i, task := range tasks {
		cards[i] = taskToCard(task)
		if task.WorkspaceID != nil {
			if workspace, ok := workspaceByID[*task.WorkspaceID]; ok {
				cards[i].WorkspaceName = workspace.Name
				if workspace.Color != nil {
					cards[i].WorkspaceColor = *workspace.Color
				}
			}
		}
	}
	return cards, nil
}

func (b *boardService) RestoreTask(ctx context.Context, id string) error {
	columns, err := b.store.ListColumnMappings(ctx)
	if err != nil {
		return err
	}
	if len(columns) == 0 {
		return fmt.Errorf("no configured columns")
	}
	if err := b.store.RestoreTask(ctx, id, columns[0].ColumnName); err != nil {
		return err
	}
	b.refreshed(id)
	return nil
}

func (b *boardService) CountDoneCards(ctx context.Context) (int, error) {
	doneCol, err := b.doneColumnName(ctx)
	if err != nil {
		return 0, err
	}
	tasks, err := b.store.ListTasksByStatus(ctx, doneCol)
	if err != nil {
		return 0, err
	}
	return len(tasks), nil
}

func (b *boardService) addAttachments(detail *CardDetail) error {
	items, err := b.attachments.List(detail.ID)
	if err != nil {
		return err
	}
	for _, item := range items {
		detail.Attachments = append(detail.Attachments, LocalAttachment{Filename: item.Filename, MimeType: item.MimeType, Path: item.Path})
	}
	return nil
}

func valueOrEmpty(context *store.CodeContext, value func(*store.CodeContext) string) string {
	if context == nil {
		return ""
	}
	return value(context)
}

func taskToCardDetail(t *store.Task) *CardDetail {
	createdAt, _ := time.Parse(time.RFC3339, t.CreatedAt)
	updatedAt, _ := time.Parse(time.RFC3339, t.UpdatedAt)

	provider := ""
	if t.Provider != nil {
		provider = *t.Provider
	}
	detail := &CardDetail{
		ID:                  t.ID,
		Title:               t.Title,
		DescriptionMD:       effectiveDescriptionMD(provider, t.RemoteDescriptionMD, t.DescriptionMD),
		LocalDescriptionMD:  t.DescriptionMD,
		RemoteDescriptionMD: t.RemoteDescriptionMD,
		Status:              t.Status,
		Priority:            t.Priority,
		WorkspaceID:         t.WorkspaceID,
		ResumableAgentKinds: []string{},
		CreatedAt:           createdAt,
		UpdatedAt:           updatedAt,
	}
	detail.Provider = provider
	if t.RemoteID != nil {
		detail.RemoteID = *t.RemoteID
	}
	if t.RemoteMeta != nil {
		var meta map[string]string
		if json.Unmarshal([]byte(*t.RemoteMeta), &meta) == nil {
			detail.RemoteMeta = meta
		}
	}
	detail.Metadata, _ = store.ParseTaskMetadata(t.Metadata)

	if t.WorktreePrimaryDir != nil && t.WorktreePath != nil && t.WorktreeBranch != nil && t.WorktreeBaseBranch != nil {
		detail.Worktree = &store.TaskWorktree{
			PrimaryDir: *t.WorktreePrimaryDir,
			Path:       *t.WorktreePath,
			Branch:     *t.WorktreeBranch,
			BaseBranch: *t.WorktreeBaseBranch,
		}
	}

	codeContext, _ := store.ParseCodeContext(t.CodeContext)
	if codeContext != nil {
		detail.CodeContext = &CodeContextView{
			Repo: codeContext.Repo, Branch: codeContext.Branch, HeadSHA: codeContext.HeadSHA,
			WorkingDir: codeContext.WorkingDir, BaseBranch: codeContext.BaseBranch,
			RepoSource: codeContext.RepoSource, BranchSource: codeContext.BranchSource,
		}
	}
	if t.PRMeta != nil {
		prMeta, err := store.ParsePRMeta(t.PRMeta)
		if err == nil && prMeta != nil {
			detail.PRMeta = &PRMetaView{
				Repo:           firstNonEmpty(prMeta.Repo, valueOrEmpty(codeContext, func(context *store.CodeContext) string { return context.Repo })),
				Branch:         firstNonEmpty(prMeta.Branch, valueOrEmpty(codeContext, func(context *store.CodeContext) string { return context.Branch })),
				PRNumber:       prMeta.PRNumber,
				PRURL:          prMeta.PRURL,
				State:          prMeta.State,
				IsDraft:        prMeta.IsDraft,
				CommentCount:   prMeta.CommentCount,
				Pinned:         prMeta.Pinned,
				MatchMethod:    prMeta.MatchMethod,
				SyncOutcome:    prMeta.SyncOutcome,
				SyncError:      prMeta.SyncError,
				Status:         trackedStatus(prMeta, nil).View(),
			}
		}
	}

	detail.SwarmActiveStep = t.SwarmActiveStep

	return detail
}

// hasPushFailure checks if the most recent sync_log entry for a task is a push_failed.
func hasPushFailure(ctx context.Context, s *store.Store, taskID string) bool {
	logs, err := s.ListSyncLogs(ctx, taskID)
	if err != nil || len(logs) == 0 {
		return false
	}
	return logs[0].Action == "push_failed"
}

func containsInsensitive(s, substr string) bool {
	return len(s) >= len(substr) &&
		contains(toLower(s), toLower(substr))
}

func toLower(s string) string {
	b := make([]byte, len(s))
	for i := range s {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		b[i] = c
	}
	return string(b)
}

func contains(s, substr string) bool {
	if substr == "" {
		return true
	}
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}

// shareStatus makes a task's single PR field say what its list says of it.
func shareStatus(detail *CardDetail) {
	if detail.PRMeta == nil || detail.PRMeta.PRNumber == 0 {
		return
	}
	for _, pr := range detail.PullRequests {
		if pr.PRNumber == detail.PRMeta.PRNumber && (detail.PRMeta.Repo == "" || strings.EqualFold(pr.Repo, detail.PRMeta.Repo)) {
			detail.PRMeta.State, detail.PRMeta.IsDraft, detail.PRMeta.Status = pr.State, pr.IsDraft, pr.Status
			detail.PRMeta.ReviewDecision, detail.PRMeta.CheckStatus = pr.ReviewDecision, pr.CheckStatus
		}
	}
}
