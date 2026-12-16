package server

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
	"github.com/cpave3/legato/internal/storetest"
)

// liveCredentialsServer serves settings and credentials over one database,
// wired as a host Legato wires them: a credentials change saved through
// the API is checked, applied to the broker at once and audited.
func liveCredentialsServer(t *testing.T) (*Server, *service.CredentialBroker, *store.Store) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "config.yaml"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LEGATO_CONFIG", filepath.Join(dir, "config.yaml"))
	t.Setenv("SERVER_TEST_KEY", "sk-server")
	db, err := storetest.Open(t, filepath.Join(dir, "legato.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	ctx := context.Background()
	if err := db.CreateTask(ctx, store.Task{ID: "task-1", Title: "Narrate", Status: "Doing"}); err != nil {
		t.Fatal(err)
	}
	if err := db.CreateExecution(ctx, store.Execution{ID: "ex-1", Kind: store.ExecutionInteractive, Status: store.ExecutionRunning, TaskID: "task-1", ExecutionTaskID: "task-1", StartedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	approvals := service.NewApprovalService(db, service.ApprovalServiceOptions{})
	broker, err := service.NewCredentialBroker(db, approvals, service.CredentialBrokerOptions{WaitTimeout: 50 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	settings := service.NewSettingsService(db, nil)
	service.ApplyCredentialChanges(settings, broker)
	srv := New(nil, nil, nil, ":0")
	srv.SetAuthToken("secret")
	srv.SetSettingsService(settings)
	srv.SetCredentialBroker(broker)
	return srv, broker, db
}

type savedEntry struct {
	Status  string                  `json:"status"`
	Effects []service.SettingEffect `json:"effects"`
}

func saveEntry(t *testing.T, srv *Server, method, path, body string) savedEntry {
	t.Helper()
	rec := callUpdates(srv, method, path, body)
	var got savedEntry
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &got) != nil {
		t.Fatalf("%s %s: %d %s", method, path, rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), "sk-server") {
		t.Fatalf("the answer holds the secret: %s", rec.Body)
	}
	return got
}

func readUse() service.CredentialUse {
	return service.CredentialUse{TaskID: "task-1", ExecutionID: "ex-1", Credential: "eleven", Operation: "read"}
}

func TestACredentialSavedThroughTheAPIAppliesWithoutARestartAndSaysSo(t *testing.T) {
	srv, broker, db := liveCredentialsServer(t)
	ctx := context.Background()
	path := "/api/config/lists/credentials/eleven"

	added := saveEntry(t, srv, http.MethodPut, path, `{"value": {"secret": "env://SERVER_TEST_KEY", "profile": "secret", "policy": [{"operation": "read", "approve": "deny"}]}}`)
	if len(added.Effects) != 1 || added.Effects[0].Change != service.ChangeAdded || added.Effects[0].Applies != service.AppliesNewSessions {
		t.Fatalf("added = %+v", added)
	}
	if d, _ := broker.Authorize(ctx, readUse()); d.Allowed {
		t.Fatalf("a deny rule allowed the use: %+v", d)
	}

	changed := saveEntry(t, srv, http.MethodPut, path, `{"value": {"secret": "env://SERVER_TEST_KEY", "profile": "secret", "policy": [{"operation": "read", "approve": "auto"}]}}`)
	if len(changed.Effects) != 1 || changed.Effects[0].Applies != service.AppliesNow || strings.Contains(changed.Effects[0].Detail, "restart") {
		t.Fatalf("changed = %+v", changed)
	}
	if d, _ := broker.Authorize(ctx, readUse()); !d.Allowed {
		t.Fatalf("the changed rule does not apply: %+v", d)
	}

	removed := saveEntry(t, srv, http.MethodDelete, path, "")
	if len(removed.Effects) != 1 || removed.Effects[0].Change != service.ChangeRemoved || removed.Effects[0].Applies != service.AppliesNow {
		t.Fatalf("removed = %+v", removed)
	}
	if _, err := broker.Authorize(ctx, readUse()); err == nil {
		t.Fatal("a removed credential was used")
	}

	rows, err := db.ListCredentialAudit(ctx, store.CredentialAuditFilter{Event: "settings"})
	if err != nil || len(rows) != 3 {
		t.Fatalf("settings audit = %+v, %v", rows, err)
	}
	for _, row := range rows {
		if row.Credential != "eleven" || row.DecidedBy != "web" {
			t.Fatalf("audit row = %+v", row)
		}
	}
}

func TestAnInvalidCredentialIsRefusedAtSaveTimeAndTheRulesStay(t *testing.T) {
	srv, broker, _ := liveCredentialsServer(t)
	ctx := context.Background()
	path := "/api/config/lists/credentials/eleven"
	saveEntry(t, srv, http.MethodPut, path, `{"value": {"secret": "env://SERVER_TEST_KEY", "profile": "secret", "policy": [{"operation": "read", "approve": "auto"}]}}`)

	rec := callUpdates(srv, http.MethodPut, path, `{"value": {"secret": "env://SERVER_TEST_KEY", "profile": "no-such-profile"}}`)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "no profile") {
		t.Fatalf("PUT an unknown profile: %d %s", rec.Code, rec.Body)
	}
	if d, _ := broker.Authorize(ctx, readUse()); !d.Allowed {
		t.Fatalf("the rules in use changed: %+v", d)
	}
}
