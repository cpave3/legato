package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/service"
	"github.com/cpave3/legato/internal/storetest"
)

// railSettings is a settings registry whose effective configuration has
// the rail switched as given.
type railSettings struct {
	SettingsRegistry
	rail config.RailConfig
}

func (r railSettings) Effective(context.Context) (*config.Config, error) {
	cfg := config.Defaults()
	cfg.Web.Rail = r.rail
	return cfg, nil
}

func railServer(t *testing.T, rail config.RailConfig) *Server {
	t.Helper()
	db, err := storetest.Open(t, filepath.Join(t.TempDir(), "rail.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	attention := service.NewAttentionService(db, nil)
	for index, signal := range []string{service.AttentionSignalOperatorAction, service.AttentionSignalWorkBringHome, service.AttentionSignalWorkMerge, service.AttentionSignalUpdateAvailable} {
		if _, err := attention.Upsert(context.Background(), service.AttentionInput{
			Producer: "rail", SignalKind: signal, SourceKey: fmt.Sprintf("s-%d", index), SourceRevision: "1",
			Title: signal, Reason: "Rail test", Category: "test", Urgency: "normal",
			Navigation: service.AttentionNavigation{Kind: "task", Target: "task-1"},
			Actions:    []service.AttentionAction{{ID: "open", Label: "Open", Kind: "navigate", Intent: "primary"}},
		}); err != nil {
			t.Fatal(err)
		}
	}
	srv := New(nil, nil, nil, "")
	srv.SetAttentionService(attention)
	srv.SetSettingsService(railSettings{rail: rail})
	return srv
}

func listAttention(t *testing.T, srv *Server, query string) []service.AttentionItem {
	t.Helper()
	response := httptest.NewRecorder()
	srv.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/attention"+query, nil))
	var body struct {
		Items []service.AttentionItem `json:"items"`
		Total int                     `json:"total"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil || body.Total != len(body.Items) {
		t.Fatalf("response %d %s: %v", response.Code, response.Body.String(), err)
	}
	return body.Items
}

func TestTheRailViewOfAttentionFollowsTheRailSettings(t *testing.T) {
	t.Parallel()
	off := false
	srv := railServer(t, config.RailConfig{Merge: &off})

	all := listAttention(t, srv, "")
	if len(all) != 4 || all[0].RailGroup != "" {
		t.Fatalf("the plain list = %+v", all)
	}
	rail := listAttention(t, srv, "?view=rail")
	groups := map[string]string{}
	for _, item := range rail {
		groups[item.SignalKind] = item.RailGroup
	}
	want := map[string]string{service.AttentionSignalOperatorAction: "actions", service.AttentionSignalWorkBringHome: "review"}
	if fmt.Sprint(groups) != fmt.Sprint(want) {
		t.Fatalf("rail = %v, want %v", groups, want)
	}
	response := httptest.NewRecorder()
	srv.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/attention?view=rail", nil))
	var body struct {
		Hidden      int      `json:"hidden_groups"`
		FYI         int      `json:"fyi"`
		HiddenNames []string `json:"hidden_names"`
	}
	// Merge is off: one group hidden. The update is FYI.
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil || body.Hidden != 1 || len(body.HiddenNames) != 1 || body.HiddenNames[0] != "merge" || body.FYI != 1 {
		t.Fatalf("hidden_groups = %d, %v", body.Hidden, err)
	}
	if count, err := srv.railCount(context.Background()); err != nil || count != len(rail) {
		t.Fatalf("rail count = %d, %v; want %d", count, err, len(rail))
	}
}

func TestTheRailViewSaysHowLongAClosedSheetStaysAway(t *testing.T) {
	t.Parallel()
	snooze := func(srv *Server) int {
		t.Helper()
		response := httptest.NewRecorder()
		srv.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/attention?view=rail", nil))
		var body struct {
			Snooze *int `json:"snooze_seconds"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil || body.Snooze == nil {
			t.Fatalf("rail view %s: %v", response.Body.String(), err)
		}
		return *body.Snooze
	}
	if got := snooze(railServer(t, config.RailConfig{})); got != 1800 {
		t.Fatalf("snooze_seconds unset = %d, want 1800", got)
	}
	if got := snooze(railServer(t, config.RailConfig{Snooze: "1h"})); got != 3600 {
		t.Fatalf("snooze_seconds with 1h = %d, want 3600", got)
	}
}

// The rail serves a decision with its work item, in its place of the order, and
// Dismiss refuses it in words; the plain list has the same.
func TestTheRailServesDecisionsThatAreNotDismissed(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	acting, db, _ := actServer(t, service.WorkEngineOptions{})
	srv := New(nil, nil, nil, "")
	srv.SetWorkItems(acting.workItems)
	work := srv.workItems.(service.AttentionWork)
	attention := service.NewAttentionService(db, nil)
	attention.SetWork(work)
	if err := attention.RegisterProducer(service.NewWorkAttentionAdapter(work, db)); err != nil {
		t.Fatal(err)
	}
	if err := attention.ReconcileAll(ctx); err != nil {
		t.Fatal(err)
	}
	srv.SetAttentionService(attention)
	srv.SetSettingsService(railSettings{})

	rail := listAttention(t, srv, "?view=rail")
	if len(rail) != 1 {
		t.Fatalf("rail %+v", rail)
	}
	item := rail[0]
	if item.SourceKey != "merge:acme/widget#7" || item.Rank != 1 || !item.NoDismiss || item.WorkHref != "/mission/t1" || item.TaskKey == "" || item.RailGroup != "merge" ||
		item.Work == nil || item.Work.State != service.WorkReadyToMerge || item.Decision == nil || item.Decision.Verb != "Merge #7" || item.Decision.Unblocks == nil || item.Decision.Waiting != nil {
		t.Fatalf("item %+v", item)
	}
	if all := listAttention(t, srv, ""); len(all) != 1 || all[0].Decision == nil || all[0].Rank != 1 {
		t.Errorf("the plain list %+v", all)
	}
	if n, err := srv.railCount(ctx); err != nil || n != 1 {
		t.Errorf("counted %d, %v", n, err)
	}

	response := httptest.NewRecorder()
	srv.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/attention/"+item.ID+"/dismiss", strings.NewReader(`{"expected_revision":"`+item.SourceRevision+`"}`)))
	if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "cannot be dismissed") {
		t.Errorf("dismissed: %d %s", response.Code, response.Body.String())
	}
	// What was pressed of it is served here too.
	if _, err := srv.workItems.Act(ctx, service.OperatorCaller(), "t1", service.WorkAct{Decision: item.Decision.ID, Verb: item.Decision.Verb}); err != nil {
		t.Fatal(err)
	}
	if rail := listAttention(t, srv, "?view=rail"); len(rail) != 1 || rail[0].Decision.Waiting == nil {
		t.Errorf("pressed: %+v", rail)
	}
}
