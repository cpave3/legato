package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// A design of four frames: two sections, a frame in neither, and notes.
const sectionedDesign = `{
  "schema_version": 1,
  "title": "Checkout",
  "sections": [
    {"id": "cart", "title": " Cart ", "note": " Two states of the cart. ", "frames": ["cart-full", "cart-empty"]},
    {"id": "pay", "title": "Payment", "frames": ["pay"]}
  ],
  "frames": [
    {"id": "cart-empty", "name": "Empty cart", "entry": "a.html", "width": 390, "height": 844},
    {"id": "cart-full", "name": "Full cart", "entry": "a.html", "width": 390, "height": 844, "note": "  The **total** sticks to the bottom.  "},
    {"id": "pay", "name": "Pay", "entry": "a.html", "width": 390, "height": 844},
    {"id": "done", "name": "Done", "entry": "a.html", "width": 390, "height": 844}
  ]
}`

func TestDesignBundleKeepsSectionsAndNotes(t *testing.T) {
	t.Parallel()
	dir := writeDesignBundle(t, t.TempDir(), map[string]string{"design.json": sectionedDesign, "a.html": "x"})
	bundle, err := LoadDesignBundle(dir)
	if err != nil {
		t.Fatal(err)
	}
	m := bundle.Manifest
	if len(m.Sections) != 2 {
		t.Fatalf("sections = %+v", m.Sections)
	}
	cart := m.Sections[0]
	if cart.ID != "cart" || cart.Title != "Cart" || cart.Note != "Two states of the cart." || strings.Join(cart.Frames, ",") != "cart-full,cart-empty" {
		t.Fatalf("cart = %+v", cart)
	}
	if m.Frames[1].Note != "The **total** sticks to the bottom." || m.Frames[0].Note != "" {
		t.Fatalf("notes = %q, %q", m.Frames[0].Note, m.Frames[1].Note)
	}
}

func TestDesignBundleRefusesBadSectionsAndNotes(t *testing.T) {
	t.Parallel()
	frames := `"frames":[{"id":"a","name":"A","entry":"a.html","width":1,"height":1},{"id":"b","name":"B","entry":"a.html","width":1,"height":1}]`
	manifest := func(sections string) string {
		return `{"schema_version":1,"title":"T","sections":[` + sections + `],` + frames + `}`
	}
	long := strings.Repeat("x", designMaxNote+1)
	cases := []struct{ name, manifest, want string }{
		{"unknown frame", manifest(`{"id":"s","title":"S","frames":["a","zz"]}`), `section "s": frame "zz" is not a frame of the design`},
		{"frame in two sections", manifest(`{"id":"s","title":"S","frames":["a"]},{"id":"t","title":"T","frames":["b","a"]}`), `section "t": frame "a" is already in section "s"`},
		{"frame twice in one section", manifest(`{"id":"s","title":"S","frames":["a","a"]}`), `section "s": frame "a" is already in section "s"`},
		{"duplicate section id", manifest(`{"id":"s","title":"S","frames":["a"]},{"id":"s","title":"T","frames":["b"]}`), `section id "s" is used twice`},
		{"bad section id", manifest(`{"id":"s 1","title":"S","frames":["a"]}`), `section 1: id "s 1"`},
		{"no section title", manifest(`{"id":"s","title":" ","frames":["a"]}`), `section "s": title is required`},
		{"empty section", manifest(`{"id":"s","title":"S","frames":[]}`), `section "s" has no frames`},
		{"long section note", manifest(`{"id":"s","title":"S","note":"` + long + `","frames":["a"]}`), `section "s": note is longer than 2000 characters`},
		{"long frame note", `{"schema_version":1,"title":"T","frames":[{"id":"a","name":"A","entry":"a.html","width":1,"height":1,"note":"` + long + `"}]}`, `frame "a": note is longer than 2000 characters`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := writeDesignBundle(t, t.TempDir(), map[string]string{"design.json": tc.manifest, "a.html": "x"})
			_, err := LoadDesignBundle(dir)
			if !errors.Is(err, ErrDesignBundle) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestDesignViewAndFeedbackCarrySectionsAndNotes(t *testing.T) {
	t.Parallel()
	_, svc, _ := newDesignFixture(t)
	ctx := context.Background()
	dir := writeDesignBundle(t, t.TempDir()+"/checkout", map[string]string{"design.json": sectionedDesign, "a.html": "x"})
	view, err := svc.Submit(ctx, DesignSubmitInput{TaskID: "task-1", BundleDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Sections) != 2 || view.Sections[1].Title != "Payment" || view.Frames[1].Note != "The **total** sticks to the bottom." {
		t.Fatalf("view sections = %+v, frames = %+v", view.Sections, view.Frames)
	}
	feedback, err := svc.Feedback(ctx, view.Design.ID)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(feedback)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Sections []struct {
			ID     string   `json:"id"`
			Title  string   `json:"title"`
			Note   string   `json:"note"`
			Frames []string `json:"frames"`
		} `json:"sections"`
		Frames []struct {
			ID      string `json:"id"`
			Name    string `json:"name"`
			Section string `json:"section"`
			Note    string `json:"note"`
		} `json:"frames"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Sections) != 2 || got.Sections[0].Note != "Two states of the cart." || strings.Join(got.Sections[0].Frames, ",") != "cart-full,cart-empty" {
		t.Fatalf("feedback sections = %s", raw)
	}
	if len(got.Frames) != 4 || got.Frames[1].Section != "cart" || got.Frames[1].Note != "The **total** sticks to the bottom." || got.Frames[3].Section != "" || got.Frames[3].Name != "Done" {
		t.Fatalf("feedback frames = %s", raw)
	}
}

func TestADesignWithoutSectionsHasNone(t *testing.T) {
	t.Parallel()
	_, svc, _ := newDesignFixture(t)
	view, err := svc.Submit(context.Background(), DesignSubmitInput{TaskID: "task-1", BundleDir: sidebarBundle(t)})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(view)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"sections"`) || strings.Contains(string(raw), `"note"`) {
		t.Fatalf("view = %s", raw)
	}
}

func TestTheCheckoutSampleDesignLoads(t *testing.T) {
	t.Parallel()
	bundle, err := LoadDesignBundle("../../testdata/designs/checkout")
	if err != nil {
		t.Fatal(err)
	}
	if len(bundle.Manifest.Sections) != 3 || len(bundle.Manifest.Frames) != 10 {
		t.Fatalf("manifest = %+v", bundle.Manifest)
	}
}
