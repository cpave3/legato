package service

import (
	"context"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

// AttentionSignalKnowledgeSync is Obsidian Sync, run by Legato, waiting for
// the operator (LEG-848): not logged in, not set up, another sync on the
// vault, ob not installed, or stopped after failing to sign in.
const AttentionSignalKnowledgeSync = "knowledge_sync"

// knowledgeSyncAlertTitles title the states that raise the alert.
var knowledgeSyncAlertTitles = map[string]string{
	KnowledgeSyncNotLoggedIn:  "Obsidian Sync: not logged in",
	KnowledgeSyncNotSetUp:     "Obsidian Sync: not set up for this vault",
	KnowledgeSyncAnotherSync:  "Obsidian Sync: another sync owns this vault",
	KnowledgeSyncAuthFailing:  "Obsidian Sync: sign-in failing",
	KnowledgeSyncNotInstalled: "Obsidian Sync: ob is not installed",
}

// KnowledgeSyncAttentionAdapter raises one alert while knowledge_sync waits
// for the operator, read from the row, so every process shows the same; the
// sweep reconciles it away when the state leaves.
type KnowledgeSyncAttentionAdapter struct{ db *store.Store }

func NewKnowledgeSyncAttentionAdapter(db *store.Store) *KnowledgeSyncAttentionAdapter {
	return &KnowledgeSyncAttentionAdapter{db: db}
}

func (a *KnowledgeSyncAttentionAdapter) Producer() string { return "knowledge" }

func (a *KnowledgeSyncAttentionAdapter) Snapshot(ctx context.Context) ([]AttentionInput, error) {
	rec, err := a.db.KnowledgeSync(ctx)
	if err != nil || !KnowledgeSyncWaitsForRetry(rec) {
		return nil, err
	}
	revision := ""
	if rec.Since != nil {
		revision = rec.Since.UTC().Format(time.RFC3339Nano)
	}
	return []AttentionInput{{
		SignalKind: AttentionSignalKnowledgeSync, SourceKey: "knowledge-sync", SourceRevision: revision,
		Category: "integrations", Urgency: "high",
		Navigation: AttentionNavigation{Kind: "settings", Target: "knowledge"},
		Title:      knowledgeSyncAlertTitles[rec.State],
		Reason:     "Obsidian Sync, run by Legato on this machine, needs you: " + rec.Detail,
		Detail:     rec.Detail,
		Actions:    []AttentionAction{{ID: "open", Label: "Open Settings › Knowledge", Kind: "navigate", Intent: "primary"}},
	}}, nil
}
