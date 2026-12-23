package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
)

// TicketRefresher reads a card's ticket from its source now, rather than
// waiting for the sync's next pull (LEG-1119: a review pass judges against
// the current requirements).
type TicketRefresher interface {
	// RefreshTicket reads the ticket of task taskID from its source and
	// returns the card as the source has it now: its title and ticket
	// text. With save, a title or text that differs from the card's copy
	// is written to the card; the column, status and the rest stay for the
	// sync's next pull, which still sees the ticket as newer. A plain task
	// is ErrNotATicket; a provider with no source connected here is
	// ErrNoTicketSource; any other error is the source's, and the card is
	// left as it was.
	RefreshTicket(ctx context.Context, taskID string, save bool) (*store.Task, error)
}

var (
	// ErrNotATicket is a task with no provider: it is its own source.
	ErrNotATicket = errors.New("the task is not a ticket")
	// ErrNoTicketSource is a ticket whose provider Legato has no
	// connection to here.
	ErrNoTicketSource = errors.New("no connection to the ticket's provider")
)

func (s *syncService) RefreshTicket(ctx context.Context, taskID string, save bool) (*store.Task, error) {
	task, err := s.store.GetTask(ctx, taskID)
	if err != nil {
		return nil, err
	}
	if task.Provider == nil || *task.Provider == "" {
		return nil, ErrNotATicket
	}
	source := s.source(*task.Provider)
	if source == nil || !source.Enabled(ctx) {
		return nil, fmt.Errorf("%s: %w", *task.Provider, ErrNoTicketSource)
	}
	key := task.ID
	if task.RemoteID != nil && *task.RemoteID != "" {
		key = *task.RemoteID
	}
	ticket, err := source.Get(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("reading %s from %s: %w", key, source.Label(), err)
	}
	if ticket == nil {
		return nil, fmt.Errorf("%s no longer has %s", source.Label(), key)
	}
	if task.Title == ticket.Summary && task.RemoteDescriptionMD == ticket.DescriptionMD {
		return task, nil
	}
	task.Title, task.RemoteDescriptionMD = ticket.Summary, ticket.DescriptionMD
	if !save {
		return task, nil
	}
	task.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	if err := s.store.UpdateTaskFromProvider(ctx, *task); err != nil {
		return nil, err
	}
	s.bus.Publish(cardsChanged(events.EventCardsRefreshed, []string{task.ID}))
	return task, nil
}
