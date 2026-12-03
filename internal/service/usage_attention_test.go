package service

import (
	"context"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/storetest"
)

// A switch stays in Attention for a week by the adapter's clock, not the
// wall clock, so a test's fixed date never decays (LEG-786).
func TestAUsageSwitchLeavesAttentionAWeekAfterItByTheAdaptersClock(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := storetest.New(t)
	since := time.Date(2026, 11, 26, 8, 0, 0, 0, time.UTC)
	if err := db.SaveUsageProfile(ctx, `{}`, &store.UsageProfileSwitch{From: "Work", To: "Codex", Since: since.Format(time.RFC3339Nano), Reason: "weekly at 91%"}); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		name string
		now  time.Time
		want int
	}{
		{"an hour later", since.Add(time.Hour), 1},
		{"just inside the week", since.Add(7*24*time.Hour - time.Minute), 1},
		{"past the week", since.Add(7*24*time.Hour + time.Minute), 0},
	} {
		now := c.now
		items, err := NewUsageAttentionAdapter(db, func() time.Time { return now }).Snapshot(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(items) != c.want {
			t.Errorf("%s: %d items, want %d: %+v", c.name, len(items), c.want, items)
		}
	}
}
