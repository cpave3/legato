package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/leaf/launchmodel"
)

// AdapterModelCacheRow is one persisted stale-while-revalidate model cache
// entry for an adapter (and optional workspace scope).
type AdapterModelCacheRow struct {
	Adapter      string
	Scope        string
	DefaultModel string
	Models       []launchmodel.Option
	UpdatedAt    time.Time
}

// GetAdapterModelCache returns the cached models for adapter and scope, or
// ErrNotFound when no cache entry exists yet.
func (s *Store) GetAdapterModelCache(ctx context.Context, adapter, scope string) (*AdapterModelCacheRow, error) {
	var raw struct {
		Adapter      string `db:"adapter"`
		Scope        string `db:"scope"`
		DefaultModel string `db:"default_model"`
		ModelsJSON   string `db:"models_json"`
		UpdatedAt    string `db:"updated_at"`
	}
	err := s.db.GetContext(ctx, &raw, `
		SELECT adapter, scope, default_model, models_json, updated_at
		FROM adapter_model_cache
		WHERE adapter = ? AND scope = ?`, adapter, scope)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	var models []launchmodel.Option
	if raw.ModelsJSON != "" {
		_ = json.Unmarshal([]byte(raw.ModelsJSON), &models)
	}
	if models == nil {
		models = []launchmodel.Option{}
	}
	updatedAt, _ := time.Parse(time.RFC3339Nano, raw.UpdatedAt)
	if updatedAt.IsZero() {
		updatedAt, _ = time.Parse(time.RFC3339, raw.UpdatedAt)
	}
	return &AdapterModelCacheRow{
		Adapter:      raw.Adapter,
		Scope:        raw.Scope,
		DefaultModel: raw.DefaultModel,
		Models:       models,
		UpdatedAt:    updatedAt,
	}, nil
}

// PutAdapterModelCache upserts the cached launch models for adapter and scope.
func (s *Store) PutAdapterModelCache(ctx context.Context, row AdapterModelCacheRow) error {
	models := row.Models
	if models == nil {
		models = []launchmodel.Option{}
	}
	encoded, err := json.Marshal(models)
	if err != nil {
		return err
	}
	at := row.UpdatedAt
	if at.IsZero() {
		at = time.Now().UTC()
	}
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO adapter_model_cache (adapter, scope, default_model, models_json, updated_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(adapter, scope) DO UPDATE SET
			default_model = excluded.default_model,
			models_json   = excluded.models_json,
			updated_at    = excluded.updated_at`,
		row.Adapter, row.Scope, strings.TrimSpace(row.DefaultModel), string(encoded), at.UTC().Format(time.RFC3339Nano))
	return err
}

// ListObservedModelsByTool returns distinct non-empty models observed in
// usage_events for tool, ordered most recently used first, so a cold launch
// picker can offer models already proven to work with that adapter.
func (s *Store) ListObservedModelsByTool(ctx context.Context, tool string, limit int) ([]string, error) {
	if limit <= 0 {
		limit = 30
	}
	var models []string
	err := s.db.SelectContext(ctx, &models, `
		SELECT model
		FROM usage_events
		WHERE tool = ? AND model <> '' AND model NOT LIKE '<%>'
		GROUP BY model
		ORDER BY MAX(at_ms) DESC
		LIMIT ?`, tool, limit)
	return models, err
}
