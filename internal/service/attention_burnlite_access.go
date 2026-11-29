package service

import (
	"context"
	"strings"
)

// AttentionSignalIntegrationReadOnly is an integration connected with less
// access than Legato needs: Burnlite's connection granted no write:tasks, so
// workflows cannot write tickets (c8zdjste).
const AttentionSignalIntegrationReadOnly = "integration_read_only"

// BurnliteAccessAttentionAdapter raises integration_read_only while the
// Burnlite connection is connected and Burnlite granted it no write:tasks.
// It raises nothing when Burnlite never said what it granted.
type BurnliteAccessAttentionAdapter struct {
	status func(context.Context) (BurnliteLink, error)
}

// NewBurnliteAccessAttentionAdapter reads the connection through status,
// BurnliteConnections.Status in production.
func NewBurnliteAccessAttentionAdapter(status func(context.Context) (BurnliteLink, error)) *BurnliteAccessAttentionAdapter {
	return &BurnliteAccessAttentionAdapter{status: status}
}

func (a *BurnliteAccessAttentionAdapter) Producer() string { return "burnlite_access" }

func (a *BurnliteAccessAttentionAdapter) Snapshot(ctx context.Context) ([]AttentionInput, error) {
	link, err := a.status(ctx)
	if err != nil {
		return nil, err
	}
	if !link.ReadOnly {
		return nil, nil
	}
	return []AttentionInput{{
		SignalKind: AttentionSignalIntegrationReadOnly, SourceKey: BurnliteIntegration,
		// A new grant is a new item: connected again, still read only.
		SourceRevision: link.ConnectedAt + " " + strings.Join(link.Scopes, " "),
		Title:          "Burnlite connection reads only: connect again to let workflows write tickets",
		Reason:         "Burnlite granted Legato " + strings.Join(link.Scopes, " ") + ", without write:tasks, so workflow steps that create, comment on or close tickets fail.",
		Detail:         "Connect again in Settings › Board and tickets › Burnlite, or run legato integration connect burnlite at the host. If Burnlite still grants no write:tasks, its consent is narrowing the grant.",
		Category:       "integration", Urgency: "normal",
		Navigation: AttentionNavigation{Kind: "settings", Target: "burnlite"},
		Actions:    []AttentionAction{{ID: "open", Label: "Open settings", Kind: "navigate"}},
	}}, nil
}
