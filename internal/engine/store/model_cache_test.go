package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/leaf/launchmodel"
)

func TestAdapterModelCacheRoundTripAndObservedModels(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := New(filepath.Join(t.TempDir(), "model_cache.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	if _, err := st.GetAdapterModelCache(ctx, "codex", ""); err != ErrNotFound {
		t.Fatalf("cold GetAdapterModelCache err = %v, want ErrNotFound", err)
	}

	at := time.Date(2026, 12, 31, 4, 0, 0, 0, time.UTC)
	want := AdapterModelCacheRow{
		Adapter:      "chimera",
		Scope:        "",
		DefaultModel: "local/My Model",
		Models: []launchmodel.Option{
			{ID: "local/My Model", Label: "Local", Provider: "local", IsDefault: true, Source: "cache"},
		},
		UpdatedAt: at,
	}
	if err := st.PutAdapterModelCache(ctx, want); err != nil {
		t.Fatal(err)
	}
	got, err := st.GetAdapterModelCache(ctx, "chimera", "")
	if err != nil {
		t.Fatal(err)
	}
	if got.DefaultModel != want.DefaultModel || len(got.Models) != 1 || got.Models[0].ID != "local/My Model" || !got.UpdatedAt.Equal(at) {
		t.Fatalf("got = %+v, want %+v", got, want)
	}

	// Upsert replaces cleanly.
	want.Models = append(want.Models, launchmodel.Option{ID: "manticore/sol", Provider: "manticore"})
	want.UpdatedAt = at.Add(time.Minute)
	if err := st.PutAdapterModelCache(ctx, want); err != nil {
		t.Fatal(err)
	}
	got, err = st.GetAdapterModelCache(ctx, "chimera", "")
	if err != nil || len(got.Models) != 2 {
		t.Fatalf("after upsert got = %+v, err = %v", got, err)
	}

	// Observed models from usage_events come back most-recent first and skip <synthetic>.
	_, err = st.db.ExecContext(ctx, `
		INSERT INTO usage_events (execution_id, span_id, at_ms, tool, model, subscription, request_id, input_tokens, output_tokens)
		VALUES
			('ex-1', 'sp-1', 1000, 'claude-code', 'claude-sonnet-4-6', '', 'r1', 10, 5),
			('ex-1', 'sp-1', 2000, 'claude-code', 'claude-opus-4-7', '', 'r2', 10, 5),
			('ex-1', 'sp-1', 3000, 'claude-code', '<synthetic>', '', 'r3', 0, 0),
			('ex-2', 'sp-2', 4000, 'chimera', 'local/My Model', '', 'r4', 10, 5)`)
	if err != nil {
		t.Fatal(err)
	}
	observed, err := st.ListObservedModelsByTool(ctx, "claude-code", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(observed) != 2 || observed[0] != "claude-opus-4-7" || observed[1] != "claude-sonnet-4-6" {
		t.Fatalf("observed = %v, want [claude-opus-4-7 claude-sonnet-4-6]", observed)
	}
}
