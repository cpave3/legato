package service

import (
	"context"
	"errors"
	"testing"

	"github.com/cpave3/legato/internal/engine/agyusage"
)

func TestAntigravityUsageReaderGivesEachWindowsMostUsedBucket(t *testing.T) {
	t.Parallel()
	answer := `{"command":{"data":{"groups":[{"buckets":[
		{"name":"a","remaining_fraction":0.6,"reset_time":"2026-12-07T18:00:00Z","window":"5h"},
		{"name":"b","remaining_fraction":0.1,"reset_time":"2026-12-07T19:00:00Z","window":"5h"},
		{"name":"c","remaining_fraction":0.8,"reset_time":"2026-12-12T00:00:00Z","window":"weekly"}]}]}}}`
	reader := &AntigravityUsageReader{Runner: agyusage.Runner{Run: func(context.Context, string, []string, []string) ([]byte, []byte, error) {
		return []byte(answer), nil, nil
	}}}
	usage, err := reader.Read(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if reader.Provider() != "antigravity" || len(usage.Windows) != 2 {
		t.Fatalf("usage = %+v", usage)
	}
	if w := usage.Windows[0]; w.Meter != UsageMeterFiveHour || w.UsedPercent != 90 {
		t.Errorf("5h = %+v", w)
	}
	if w := usage.Windows[1]; w.Meter != UsageMeterWeekly || w.UsedPercent != 20 {
		t.Errorf("weekly = %+v", w)
	}

	reader.Runner.Run = func(context.Context, string, []string, []string) ([]byte, []byte, error) {
		return nil, []byte("Please sign in to view account usage"), errors.New("exit status 1")
	}
	var unavailable *UsageUnavailableError
	if _, err := reader.Read(context.Background()); !errors.As(err, &unavailable) || unavailable.Reason != UsageReasonNotSignedIn {
		t.Errorf("not signed in: %v", err)
	}
}
