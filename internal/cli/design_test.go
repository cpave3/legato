package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
	"github.com/cpave3/legato/internal/storetest"
)

func TestDesignShowListsSectionsAndNotes(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, err := storetest.Open(t, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	if err := s.CreateTask(ctx, store.Task{ID: "task-1", Title: "Checkout", Status: "Doing", CreatedAt: "2026-01-01T00:00:00Z", UpdatedAt: "2026-01-01T00:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	bundle := filepath.Join(t.TempDir(), "checkout")
	if err := os.MkdirAll(bundle, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{"schema_version":1,"title":"Checkout","sections":[{"id":"cart","title":"Cart","note":"Two states.\nBoth on a phone.","frames":["full","empty"]}],
"frames":[{"id":"empty","name":"Empty","entry":"a.html","width":390,"height":844},{"id":"full","name":"Full","entry":"a.html","width":390,"height":844,"note":"The total sticks."},{"id":"done","name":"Done","entry":"a.html","width":390,"height":844}]}`
	for name, content := range map[string]string{"design.json": manifest, "a.html": "x"} {
		if err := os.WriteFile(filepath.Join(bundle, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	svc := service.NewDesignService(s, service.NewDesignFileStore(t.TempDir()), nil)
	view, err := svc.Submit(ctx, service.DesignSubmitInput{TaskID: "task-1", BundleDir: bundle})
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := DesignShow(svc, view.Design.ID, 0, false, &out); err != nil {
		t.Fatal(err)
	}
	want := "checkout — Checkout\nDesign " + view.Design.ID + ", revision 1 of 1, proposed\n" +
		"section cart: Cart\n" +
		"  Two states.\n  Both on a phone.\n" +
		"  frame full: Full (390x844) a.html\n" +
		"    The total sticks.\n" +
		"  frame empty: Empty (390x844) a.html\n" +
		"in no section:\n" +
		"  frame done: Done (390x844) a.html\n" +
		"0 open comments\n"
	if out.String() != want {
		t.Fatalf("show =\n%s\nwant\n%s", out.String(), want)
	}
}
