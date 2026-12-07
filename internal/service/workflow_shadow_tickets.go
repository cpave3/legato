package service

import (
	"context"
	"strings"
)

// The ticket steps' captures (LEG-917): each names the provider Legato
// would have written to, and ticket.update reads the ticket for real. None
// of them writes.

func (e *TicketCreateExecutor) captureShadow(ctx context.Context, step ResolvedWorkflowStep) (shadowCapture, error) {
	return ticketCapture(ctx, e.writers, step)
}

func (e *TicketCommentExecutor) captureShadow(ctx context.Context, step ResolvedWorkflowStep) (shadowCapture, error) {
	return ticketCapture(ctx, e.writers, step)
}

// ticketCapture is the step's default capture with the provider resolved
// as the step would resolve it: a step Legato could not run fails here too.
func ticketCapture(ctx context.Context, writers []TicketWriter, step ResolvedWorkflowStep) (shadowCapture, error) {
	provider, err := trimmedString(step.With, "provider")
	if err != nil {
		return shadowCapture{}, err
	}
	writer, err := resolveTicketWriter(ctx, writers, provider)
	if err != nil {
		return shadowCapture{}, err
	}
	captured := defaultCapture(step)
	captured.Provider = writer.Provider()
	if _, ok := captured.Outputs["provider"]; ok {
		captured.Outputs["provider"] = writer.Provider()
	}
	return captured, nil
}

// captureShadow reads the ticket for real, unless a captured step stands
// for it, and records the change it would have made beside what it found.
func (e *TicketUpdateExecutor) captureShadow(ctx context.Context, step ResolvedWorkflowStep) (shadowCapture, error) {
	provider, err := trimmedString(step.With, "provider")
	if err != nil {
		return shadowCapture{}, err
	}
	key, err := trimmedString(step.With, "key")
	if err != nil {
		return shadowCapture{}, err
	}
	assignee, err := trimmedString(step.With, "assignee")
	if err != nil {
		return shadowCapture{}, err
	}
	status, err := trimmedString(step.With, "status")
	if err != nil {
		return shadowCapture{}, err
	}
	updater, err := updaterFor(ctx, e.writers, provider)
	if err != nil {
		return shadowCapture{}, err
	}
	captured := defaultCapture(step)
	captured.Provider = updater.Provider()
	payload := map[string]any{"provider": updater.Provider(), "key": key, "assignee": assignee, "status": status}
	if _, _, standIn := ParseStandIn(key); !standIn {
		key = strings.ToUpper(key)
		payload["key"], captured.Outputs["key"] = key, key
		ticket, err := updater.Ticket(ctx, key)
		if err != nil {
			return shadowCapture{}, ticketWriteError("reading "+key, err)
		}
		payload["status_before"], payload["assignee_before"] = ticket.Status, ticket.Assignee.Name
		captured.Outputs["url"] = ticket.URL
		if status == "" {
			captured.Outputs["status"] = ticket.Status
		}
		if assignee == "" {
			captured.Outputs["assignee"] = ticket.Assignee.Name
		}
	}
	captured.Payload = payload
	return captured, nil
}
