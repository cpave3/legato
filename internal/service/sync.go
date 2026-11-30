package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/cpave3/legato/internal/engine/attachments"
	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
)

const (
	conflictWindow         = 5 * time.Minute
	trackedTicketBatchSize = 50
)

type syncService struct {
	store       *store.Store
	bus         *events.Bus
	sources     []TicketSource
	attachments *attachments.Cache

	mu       sync.Mutex
	last     time.Time
	lastPull map[string]time.Time
	subs     []chan SyncEvent
	pushes   sync.WaitGroup
}

// remoteMeta is the JSON shape stored in task.remote_meta for synced tasks.
type remoteMeta struct {
	RemoteStatus     string `json:"remote_status"`
	RemoteUpdatedAt  string `json:"remote_updated_at"`
	IssueType        string `json:"issue_type"`
	Assignee         string `json:"assignee"`
	Labels           string `json:"labels"`
	EpicKey          string `json:"epic_key"`
	EpicName         string `json:"epic_name"`
	URL              string `json:"url"`
	StaleAt          string `json:"stale_at,omitempty"`
	LocalMoveAt      string `json:"local_move_at,omitempty"`
	RemoteTransition string `json:"remote_transition,omitempty"`
	Size             string `json:"size,omitempty"`
	Uncertainty      string `json:"uncertainty,omitempty"`
	BlockedBy        string `json:"blocked_by,omitempty"`
	// StatusCategory is Jira's: new, indeterminate or done.
	StatusCategory string `json:"status_category,omitempty"`
	Resolution     string `json:"resolution,omitempty"`
}

// setTicketFields copies what a ticket says about itself into the meta.
func (m *remoteMeta) setTicketFields(rt RemoteTicket) {
	m.RemoteStatus = rt.Status
	m.RemoteUpdatedAt = rt.UpdatedAt.UTC().Format(time.RFC3339Nano)
	m.IssueType = rt.IssueType
	m.Assignee = rt.Assignee
	m.Labels = strings.Join(rt.Labels, ",")
	m.EpicKey = rt.EpicKey
	m.EpicName = rt.EpicName
	m.URL = rt.URL
	m.Size = rt.Size
	m.Uncertainty = rt.Uncertainty
	m.setBlockers(rt)
	m.Resolution = rt.Resolution
}

// setBlockers copies what a ticket waits for and where its status is filed,
// and says whether either differs: a provider dates neither on the ticket
// itself (a blocker closing is the blocker's change). The order blockers are
// listed in is nothing.
func (m *remoteMeta) setBlockers(rt RemoteTicket) bool {
	held := splitList(m.BlockedBy)
	slices.Sort(held)
	differs := !slices.Equal(held, slices.Sorted(slices.Values(rt.BlockedBy))) || m.StatusCategory != rt.StatusCategory
	if differs {
		m.BlockedBy, m.StatusCategory = strings.Join(rt.BlockedBy, ","), rt.StatusCategory
	}
	return differs
}

func parseRemoteMeta(raw *string) remoteMeta {
	var m remoteMeta
	if raw != nil {
		json.Unmarshal([]byte(*raw), &m)
	}
	return m
}

func encodeRemoteMeta(m remoteMeta) *string {
	b, _ := json.Marshal(m)
	s := string(b)
	return &s
}

// NewSyncService creates a SyncService backed by Jira alone.
func NewSyncService(s *store.Store, bus *events.Bus, provider TicketProvider, jql string, projectKeys []string, interval time.Duration, statusSync bool, attachmentCache ...*attachments.Cache) SyncService {
	var cache *attachments.Cache
	if len(attachmentCache) > 0 {
		cache = attachmentCache[0]
	}
	return NewTicketSync(s, bus, cache, NewJiraSource(provider, jql, projectKeys, interval, statusSync))
}

// NewTicketSync creates a SyncService over every ticket source. Each task is
// synced by the source whose name is its provider. cache may be nil.
func NewTicketSync(s *store.Store, bus *events.Bus, cache *attachments.Cache, sources ...TicketSource) SyncService {
	for _, source := range sources {
		if b, ok := source.(storeBinder); ok {
			b.bindStore(s)
		}
	}
	return &syncService{store: s, bus: bus, sources: sources, attachments: cache, lastPull: map[string]time.Time{}}
}

// jira is the Jira source, nil when there is none.
func (s *syncService) jira() *jiraSource {
	for _, source := range s.sources {
		if j, ok := source.(*jiraSource); ok && j.provider != nil {
			return j
		}
	}
	return nil
}

func (s *syncService) source(name string) TicketSource {
	for _, source := range s.sources {
		if source.Name() == name {
			return source
		}
	}
	return nil
}

func (s *syncService) Sync(ctx context.Context) (*SyncResult, error) {
	return s.sync(ctx, false)
}

// recordTicketRead keeps when a provider's tickets were last pulled, which
// says how old a work item's ticket facts are in any process; a zero time
// forgets it, for a provider that is off.
func (s *syncService) recordTicketRead(ctx context.Context, provider string, at time.Time) {
	var err error
	if at.IsZero() {
		err = s.store.DeleteInstanceValue(ctx, ticketReadKey(provider))
	} else {
		err = s.store.SetInstanceValue(ctx, ticketReadKey(provider), at.UTC().Format(time.RFC3339))
	}
	if err != nil {
		log.Printf("sync: recording when %s was read: %v", provider, err)
	}
}

// sync pulls every enabled source, or with due only those whose interval
// has passed since they were last pulled. One that fails leaves the others.
func (s *syncService) sync(ctx context.Context, due bool) (*SyncResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.broadcast(SyncEvent{Type: EventSyncStarted, Message: "sync started"})
	s.bus.Publish(events.Event{Type: events.EventSyncStarted, At: time.Now()})

	result := &SyncResult{Sources: map[string]SourceSyncResult{}}
	var errs []error
	changed := []string{}
	for _, source := range s.sources {
		name := source.Name()
		if !source.Enabled(ctx) {
			result.Sources[name] = SourceSyncResult{Disabled: true}
			s.recordTicketRead(ctx, name, time.Time{})
			continue
		}
		if due && time.Since(s.lastPull[name]) < source.Interval() {
			continue
		}
		pulled, err := s.pullSource(ctx, source)
		if err != nil {
			result.Sources[name] = SourceSyncResult{Err: err}
			errs = append(errs, err)
			s.publishSyncError(err)
			continue
		}
		s.lastPull[name] = time.Now()
		s.recordTicketRead(ctx, name, s.lastPull[name])
		result.Sources[name] = SourceSyncResult{TasksSynced: pulled.synced}
		result.TasksSynced += pulled.synced
		changed = append(changed, pulled.changed...)
	}
	if len(errs) > 0 && result.TasksSynced == 0 && len(errs) == s.enabledCount(ctx) {
		return result, errors.Join(errs...)
	}

	// Retry any failed push transitions
	s.retryFailedPushes(ctx)

	s.last = time.Now()

	s.broadcast(SyncEvent{Type: EventCardsRefreshed, Message: "cards refreshed"})
	s.bus.Publish(syncedCards(changed, len(errs) > 0))

	s.broadcast(SyncEvent{Type: EventSyncCompleted, Message: "sync completed"})
	s.bus.Publish(events.Event{Type: events.EventSyncCompleted, At: time.Now()})

	return result, errors.Join(errs...)
}

// syncedCards is a sync's EventCardsRefreshed: of the cards it changed, none
// when it changed none, and any when a source failed part of the way.
func syncedCards(changed []string, failed bool) events.Event {
	ev := events.Event{Type: events.EventCardsRefreshed, At: time.Now()}
	if !failed {
		ev.Payload = events.CardsPayload{TaskIDs: changed}
	}
	return ev
}

func (s *syncService) enabledCount(ctx context.Context) int {
	n := 0
	for _, source := range s.sources {
		if source.Enabled(ctx) {
			n++
		}
	}
	return n
}

func (s *syncService) publishSyncError(err error) {
	s.broadcast(SyncEvent{Type: EventSyncFailed, Message: err.Error()})
	s.bus.Publish(events.Event{Type: events.EventSyncFailed, Payload: err.Error(), At: time.Now()})
	errType := classifyError(err)
	s.bus.Publish(events.Event{
		Type: errType,
		Payload: events.ErrorPayload{
			ErrorType: errorTypeName(errType),
			Message:   err.Error(),
		},
		At: time.Now(),
	})
}

// pulledTickets is what a pull of a source did: how many tasks got a newer
// ticket, and which changed, a ticket that went or came back among them.
type pulledTickets struct {
	synced  int
	changed []string
}

// pullSource refreshes the tasks that are the source's.
func (s *syncService) pullSource(ctx context.Context, source TicketSource) (pulledTickets, error) {
	var pulled pulledTickets
	allTasks, err := s.store.ListAllTasks(ctx)
	if err != nil {
		return pulled, err
	}
	name := source.Name()
	trackedTasks := make([]store.Task, 0, len(allTasks))
	for _, task := range allTasks {
		if task.ArchivedAt == nil && task.Provider != nil && *task.Provider == name {
			trackedTasks = append(trackedTasks, task)
		}
	}
	if len(trackedTasks) == 0 {
		return pulled, nil
	}

	batch, err := source.Pull(ctx, trackedTasks)
	if err != nil {
		return pulled, err
	}

	// Load column mappings for local-only columns
	mappings, err := s.store.ListColumnMappings(ctx)
	if err != nil {
		return pulled, err
	}

	for _, rt := range batch.Tickets {
		existing, err := s.store.GetTask(ctx, rt.ID)
		if errors.Is(err, store.ErrNotFound) {
			// Not tracked locally — skip. New tasks are only added via manual import.
			continue
		} else if err != nil {
			return pulled, err
		}

		// Skip archived tasks, and a task with this key from another source.
		if existing.ArchivedAt != nil || existing.Provider == nil || *existing.Provider != name {
			continue
		}

		if err := s.reconcileAttachments(ctx, source, rt); err != nil {
			return pulled, err
		}

		// Existing task — check if remote updated
		existingMeta := parseRemoteMeta(existing.RemoteMeta)
		existingUpdated, _ := time.Parse(time.RFC3339, existingMeta.RemoteUpdatedAt)
		if !rt.UpdatedAt.After(existingUpdated) {
			if s.keepUnchanged(ctx, existing, existingMeta, rt) {
				pulled.changed = append(pulled.changed, existing.ID)
			}
			continue
		}

		// Update fields from remote
		existing.Title = rt.Summary
		existing.RemoteDescriptionMD = rt.DescriptionMD
		existing.Priority = rt.Priority
		existing.UpdatedAt = time.Now().UTC().Format(time.RFC3339)

		existingMeta.setTicketFields(rt)
		existingMeta.StaleAt = "" // clear stale marker

		// Check if status/column changed
		newColumn, err := source.Column(ctx, rt)
		if err != nil {
			return pulled, err
		}
		if source.MovesCards() && newColumn != "" && newColumn != existing.Status {
			// Columns with no remote statuses are local-only. Jira updates may
			// refresh the task fields, but must not move the card out of them.
			if isLocalOnlyColumn(existing.Status, mappings) {
				// Preserve the local column indefinitely.
			} else if s.isWithinConflictWindow(existingMeta) {
				// Check conflict window: if local move is recent, preserve local.
				// Local wins — log the conflict
				s.store.InsertSyncLog(ctx, store.SyncLogEntry{
					TaskID: rt.ID,
					Action: "conflict_local_wins",
					Detail: "local=" + existing.Status + " remote=" + newColumn,
				})
			} else {
				existing.Status = newColumn
			}
		}

		existing.RemoteMeta = encodeRemoteMeta(existingMeta)
		if err := s.store.UpdateTaskFromProvider(ctx, *existing); err != nil {
			return pulled, err
		}
		pulled.synced++
		pulled.changed = append(pulled.changed, existing.ID)
	}

	// Mark tasks the provider no longer has as stale.
	missing := make(map[string]bool, len(batch.Missing))
	for _, key := range batch.Missing {
		missing[key] = true
	}
	for _, task := range trackedTasks {
		if !missing[task.ID] {
			continue
		}
		meta := parseRemoteMeta(task.RemoteMeta)
		if meta.StaleAt == "" {
			meta.StaleAt = time.Now().UTC().Format(time.RFC3339)
			task.RemoteMeta = encodeRemoteMeta(meta)
			s.store.UpdateTaskRemoteMeta(ctx, task.ID, task.RemoteMeta)
			pulled.changed = append(pulled.changed, task.ID)
		}
	}

	return pulled, nil
}

// keepUnchanged keeps what a ticket that is no newer still says: that the
// provider has it, and its blockers. It says whether the card changed.
func (s *syncService) keepUnchanged(ctx context.Context, existing *store.Task, meta remoteMeta, rt RemoteTicket) bool {
	if differs := meta.setBlockers(rt); !differs && meta.StaleAt == "" {
		return false
	}
	meta.StaleAt = ""
	_ = s.store.UpdateTaskRemoteMeta(ctx, existing.ID, encodeRemoteMeta(meta))
	return true
}

func (s *syncService) reconcileAttachments(ctx context.Context, source TicketSource, ticket RemoteTicket) error {
	if s.attachments == nil {
		return nil
	}
	downloader, ok := downloader(source)
	if !ok {
		return nil
	}
	items := make([]attachments.Metadata, len(ticket.Attachments))
	for i, item := range ticket.Attachments {
		items[i] = attachments.Metadata{ID: item.ID, Filename: item.Filename, MimeType: item.MimeType, Size: item.Size}
	}
	return s.attachments.Reconcile(ctx, ticket.ID, items, downloader)
}

func (s *syncService) isWithinConflictWindow(meta remoteMeta) bool {
	if meta.LocalMoveAt == "" {
		return false
	}
	moveAt, err := time.Parse(time.RFC3339, meta.LocalMoveAt)
	if err != nil {
		return false
	}
	return time.Since(moveAt) < conflictWindow
}

// waitForPushes joins remote moves before their store is closed.
// Callers must stop moving cards before waiting.
func (s *syncService) waitForPushes() {
	s.pushes.Wait()
}

// PushMove updates the local task immediately and queues an async remote transition.
func (s *syncService) PushMove(ctx context.Context, taskID, targetColumn string) error {
	if err := moveCard(ctx, s.store, s.bus, taskID, targetColumn, true); err != nil {
		return err
	}

	task, err := s.store.GetTask(ctx, taskID)
	if err != nil {
		return err
	}

	// Only Jira takes card moves; other providers' cards move locally.
	jira := s.jira()
	if task.Provider == nil || jira == nil || *task.Provider != jira.Name() {
		return nil
	}
	if !jira.statusSync {
		return nil
	}

	// Find the transition ID for the target column
	mappings, err := s.store.ListColumnMappings(ctx)
	if err != nil {
		return err
	}
	var transitionID string
	for _, m := range mappings {
		if m.ColumnName == targetColumn && m.RemoteTransition != "" {
			transitionID = m.RemoteTransition
			break
		}
	}

	if transitionID == "" {
		// No transition configured — local-only move
		return nil
	}

	// Queue async remote transition
	s.pushes.Add(1)
	go func() {
		defer s.pushes.Done()
		s.executePush(taskID, transitionID, targetColumn)
	}()
	return nil
}

func (s *syncService) executePush(taskID, transitionID, targetColumn string) {
	ctx := context.Background()

	jira := s.jira()
	if jira == nil {
		return
	}
	err := jira.provider.DoTransition(ctx, taskID, transitionID)
	if err != nil {
		// Push failed — log and set warning
		s.store.InsertSyncLog(ctx, store.SyncLogEntry{
			TaskID: taskID,
			Action: "push_failed",
			Detail: err.Error(),
		})

		s.broadcast(SyncEvent{Type: EventSyncFailed, Message: "push failed: " + err.Error()})
		s.bus.Publish(events.Event{Type: events.EventSyncFailed, Payload: err.Error(), At: time.Now()})
		// Publish specific transition failure event
		s.bus.Publish(events.Event{
			Type: events.EventTransitionFailed,
			Payload: events.ErrorPayload{
				ErrorType: "transition_failed",
				Message:   err.Error(),
				TicketKey: taskID,
			},
			At: time.Now(),
		})
		return
	}

	// Push succeeded — update remote status in remote_meta
	task, getErr := s.store.GetTask(ctx, taskID)
	if getErr != nil {
		return
	}

	meta := parseRemoteMeta(task.RemoteMeta)

	// Look up what statuses map to the target column and use the first one
	mappings, _ := s.store.ListColumnMappings(ctx)
	for _, m := range mappings {
		if m.ColumnName == targetColumn {
			var statuses []string
			json.Unmarshal([]byte(m.RemoteStatuses), &statuses)
			if len(statuses) > 0 {
				meta.RemoteStatus = statuses[0]
			}
			break
		}
	}

	task.RemoteMeta = encodeRemoteMeta(meta)
	task.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	s.store.UpdateTask(ctx, *task)

	s.store.InsertSyncLog(ctx, store.SyncLogEntry{
		TaskID: taskID,
		Action: "push_success",
		Detail: "transitioned to " + targetColumn,
	})
}

// retryFailedPushes retries any pending failed push transitions.
func (s *syncService) retryFailedPushes(ctx context.Context) {
	jira := s.jira()
	if jira == nil || !jira.statusSync {
		return
	}
	allTasks, err := s.store.ListAllTasks(ctx)
	if err != nil {
		return
	}

	mappings, _ := s.store.ListColumnMappings(ctx)

	for _, task := range allTasks {
		// Only Jira's tasks are pushed
		if task.Provider == nil || *task.Provider != jira.Name() {
			continue
		}

		meta := parseRemoteMeta(task.RemoteMeta)

		// Check if the task's local column has a different remote status than expected
		expectedColumn := resolveColumn(meta.RemoteStatus, mappings)
		if expectedColumn == task.Status {
			continue // In sync
		}

		// Find the transition ID for the task's current local column
		for _, m := range mappings {
			if m.ColumnName == task.Status && m.RemoteTransition != "" {
				s.executePush(task.ID, m.RemoteTransition, task.Status)
				break
			}
		}
	}
}

// StartScheduler begins periodic sync at the configured interval.
// Returns a stop function to cancel the scheduler.
func (s *syncService) StartScheduler(ctx context.Context) func() {
	ctx, cancel := context.WithCancel(ctx)
	go func() {
		ticker := time.NewTicker(s.tick())
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				s.sync(ctx, true)
			case <-ctx.Done():
				return
			}
		}
	}()
	return cancel
}

// TicketProviders lists the enabled sources that have a site.
func (s *syncService) TicketProviders(ctx context.Context) []TicketProviderInfo {
	var out []TicketProviderInfo
	for _, source := range s.sources {
		site, ok := source.(webSite)
		if !ok || !source.Enabled(ctx) {
			continue
		}
		if o := origin(site.WebSite(ctx)); o != "" {
			out = append(out, TicketProviderInfo{Name: source.Name(), Label: source.Label(), WebOrigin: o, KeyPattern: site.KeyPattern()})
		}
	}
	return out
}

// tick is how often the scheduler looks for a source that is due: the
// shortest interval.
func (s *syncService) tick() time.Duration {
	tick := time.Duration(0)
	for _, source := range s.sources {
		if i := source.Interval(); i > 0 && (tick == 0 || i < tick) {
			tick = i
		}
	}
	if tick == 0 {
		tick = time.Minute
	}
	return tick
}

func (s *syncService) Status() SyncStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	return SyncStatus{
		InProgress: false,
		LastSync:   s.last,
	}
}

func (s *syncService) Subscribe() <-chan SyncEvent {
	s.mu.Lock()
	defer s.mu.Unlock()
	ch := make(chan SyncEvent, 64)
	s.subs = append(s.subs, ch)
	return ch
}

func (s *syncService) broadcast(e SyncEvent) {
	for _, ch := range s.subs {
		select {
		case ch <- e:
		default:
		}
	}
}

// classifyError maps an error to the appropriate error event type.
func classifyError(err error) events.EventType {
	msg := err.Error()
	if strings.Contains(msg, "authentication failed") || strings.Contains(msg, "401") || strings.Contains(msg, "403") {
		return events.EventAuthFailed
	}
	if strings.Contains(msg, "rate limited") || strings.Contains(msg, "429") {
		return events.EventRateLimited
	}
	return events.EventSyncError
}

// errorTypeName returns a human-readable name for an error event type.
func errorTypeName(t events.EventType) string {
	switch t {
	case events.EventAuthFailed:
		return "auth_failed"
	case events.EventRateLimited:
		return "rate_limited"
	case events.EventTransitionFailed:
		return "transition_failed"
	default:
		return "offline"
	}
}

func (s *syncService) SearchRemote(ctx context.Context, query string) ([]RemoteSearchResult, error) {
	if len(strings.TrimSpace(query)) < 2 {
		return nil, nil
	}
	var results []RemoteSearchResult
	var firstErr error
	searched := 0
	for _, source := range s.sources {
		if !source.Enabled(ctx) {
			continue
		}
		searched++
		tickets, err := source.Search(ctx, query)
		if err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("%s: %w", source.Label(), err)
			}
			continue
		}
		for _, t := range tickets {
			results = append(results, RemoteSearchResult{
				ID:        t.ID,
				Summary:   t.Summary,
				Status:    t.Status,
				Priority:  t.Priority,
				IssueType: t.IssueType,
				Provider:  source.Name(),
			})
		}
	}
	if searched == 0 {
		return nil, ErrNoTicketProvider
	}
	// Results from the providers that answered, unless none did.
	if len(results) == 0 && firstErr != nil {
		if searched == 1 {
			return nil, errors.Unwrap(firstErr)
		}
		return nil, firstErr
	}
	return results, nil
}

// importSource is the source named, or the only enabled one when none is.
func (s *syncService) importSource(ctx context.Context, name string) (TicketSource, error) {
	if name != "" {
		source := s.source(name)
		if source == nil || !source.Enabled(ctx) {
			return nil, fmt.Errorf("%s is not connected: %w", name, ErrNoTicketProvider)
		}
		return source, nil
	}
	var enabled []TicketSource
	var names []string
	for _, source := range s.sources {
		if source.Enabled(ctx) {
			enabled = append(enabled, source)
			names = append(names, source.Name())
		}
	}
	switch len(enabled) {
	case 0:
		return nil, ErrNoTicketProvider
	case 1:
		return enabled[0], nil
	}
	return nil, fmt.Errorf("say which provider the ticket is from: %s", strings.Join(names, ", "))
}

func (s *syncService) ImportRemoteTask(ctx context.Context, providerName, ticketID string, opts ImportRemoteTaskOptions) (*Card, error) {
	imported, err := s.ImportTicket(ctx, providerName, ticketID, opts)
	if err != nil {
		return nil, err
	}
	return imported.Card, nil
}

// TicketImport is what an import did: the task, and whether it put the
// ticket on the board or brought an archived task back.
type TicketImport struct {
	Card     *Card
	Created  bool
	Restored bool
}

// TicketImporter imports a ticket and says what it did (ticket.import).
type TicketImporter interface {
	ImportTicket(ctx context.Context, provider, ticketID string, opts ImportRemoteTaskOptions) (TicketImport, error)
}

// ImportTicket tracks a ticket as a task. A task already tracked from the
// same source is returned where it is; one that was archived is restored to
// the column it had.
func (s *syncService) ImportTicket(ctx context.Context, providerName, ticketID string, opts ImportRemoteTaskOptions) (TicketImport, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	source, err := s.importSource(ctx, providerName)
	if err != nil {
		return TicketImport{}, err
	}

	if imported, found, err := s.existingImport(ctx, source, ticketID); found || err != nil {
		return imported, err
	}

	picked, err := s.pickedColumn(ctx, opts.Column)
	if err != nil {
		return TicketImport{}, err
	}

	// Fetch from remote
	rt, err := source.Get(ctx, ticketID)
	if err != nil {
		return TicketImport{}, err
	}
	if rt == nil {
		return TicketImport{}, fmt.Errorf("ticket %s not found on remote", ticketID)
	}
	// The key as the provider writes it, which may not be as it was typed.
	if rt.ID != ticketID {
		if imported, found, err := s.existingImport(ctx, source, rt.ID); found || err != nil {
			return imported, err
		}
	}

	column := picked
	if column == "" {
		column, err = source.Column(ctx, *rt)
		if err != nil {
			return TicketImport{}, err
		}
	}
	if column == "" {
		column = "Backlog"
	}

	// Create local task
	now := time.Now().UTC().Format(time.RFC3339)
	provider := source.Name()
	remoteID := rt.ID
	var meta remoteMeta
	meta.setTicketFields(*rt)
	task := store.Task{
		ID:                  rt.ID,
		Title:               rt.Summary,
		RemoteDescriptionMD: rt.DescriptionMD,
		Status:              column,
		Priority:            rt.Priority,
		Provider:            &provider,
		RemoteID:            &remoteID,
		RemoteMeta:          encodeRemoteMeta(meta),
		WorkspaceID:         opts.WorkspaceID,
		CreatedAt:           now,
		UpdatedAt:           now,
	}
	if err := s.reconcileAttachments(ctx, source, *rt); err != nil {
		return TicketImport{}, err
	}
	if err := s.store.CreateTask(ctx, task); err != nil {
		if s.attachments != nil {
			_ = s.attachments.Remove(rt.ID)
		}
		return TicketImport{}, err
	}

	s.bus.Publish(cardsChanged(events.EventCardsRefreshed, []string{rt.ID}))

	return TicketImport{Card: s.importedCard(ctx, provider, rt.ID, rt.Summary, rt.Priority, column, opts.WorkspaceID), Created: true}, nil
}

// existingImport is the task a ticket already is, restored when archived;
// found is false when there is none. A task of that ID from elsewhere is
// ErrTicketKeyTaken.
func (s *syncService) existingImport(ctx context.Context, source TicketSource, ticketID string) (TicketImport, bool, error) {
	existing, err := s.store.GetTask(ctx, ticketID)
	if errors.Is(err, store.ErrNotFound) {
		return TicketImport{}, false, nil
	}
	if err != nil {
		return TicketImport{}, true, err
	}
	if existing.Provider == nil || *existing.Provider != source.Name() {
		return TicketImport{}, true, fmt.Errorf("%s: %w", ticketID, ErrTicketKeyTaken)
	}
	restored := false
	if existing.ArchivedAt != nil {
		if err := s.store.RestoreTask(ctx, existing.ID, existing.Status); err != nil {
			return TicketImport{}, true, err
		}
		restored = true
		s.bus.Publish(cardsChanged(events.EventCardsRefreshed, []string{existing.ID}))
	}
	card := s.importedCard(ctx, source.Name(), existing.ID, existing.Title, existing.Priority, existing.Status, existing.WorkspaceID)
	return TicketImport{Card: card, Restored: restored}, true, nil
}

// pickedColumn is the board's name for the column an import asked for, or
// "" when it asked for none.
func (s *syncService) pickedColumn(ctx context.Context, name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", nil
	}
	mappings, err := s.store.ListColumnMappings(ctx)
	if err != nil {
		return "", err
	}
	names := make([]string, 0, len(mappings))
	for _, m := range mappings {
		if strings.EqualFold(m.ColumnName, name) {
			return m.ColumnName, nil
		}
		names = append(names, m.ColumnName)
	}
	return "", fmt.Errorf("%w: %q; pick one of %s", ErrUnknownColumn, name, strings.Join(names, ", "))
}

// importedCard is what an import returns: where the task is.
func (s *syncService) importedCard(ctx context.Context, provider, id, title, priority, column string, workspaceID *int) *Card {
	card := &Card{ID: id, Title: title, Priority: priority, Status: column, Provider: provider, WorkspaceID: workspaceID}
	if workspaceID != nil {
		if ws, err := s.store.GetWorkspace(ctx, *workspaceID); err == nil && ws != nil {
			card.WorkspaceName = ws.Name
			if ws.Color != nil {
				card.WorkspaceColor = *ws.Color
			}
		}
	}
	return card
}

func buildSearchJQL(projectKeys []string, text string) string {
	var parts []string
	if len(projectKeys) > 0 {
		parts = append(parts, "project in ("+strings.Join(projectKeys, ", ")+")")
	}
	if text != "" {
		// Use summary search + key match. summary ~ is more reliable than
		// text ~ (which searches comments too and is slow/finicky).
		// Also support direct key lookup (e.g. "REX-123").
		escaped := strings.ReplaceAll(text, `"`, `\"`)
		parts = append(parts, fmt.Sprintf(`(summary ~ "%s" OR key = "%s")`, escaped, escaped))
	}
	return strings.Join(parts, " AND ") + " ORDER BY updated DESC"
}

func resolveColumn(remoteStatus string, mappings []store.ColumnMapping) string {
	for _, m := range mappings {
		var statuses []string
		json.Unmarshal([]byte(m.RemoteStatuses), &statuses)
		for _, s := range statuses {
			if strings.EqualFold(s, remoteStatus) {
				return m.ColumnName
			}
		}
	}
	return ""
}

func isLocalOnlyColumn(column string, mappings []store.ColumnMapping) bool {
	for _, mapping := range mappings {
		if mapping.ColumnName != column {
			continue
		}
		var statuses []string
		return json.Unmarshal([]byte(mapping.RemoteStatuses), &statuses) == nil && len(statuses) == 0
	}
	return false
}
