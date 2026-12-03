package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
)

type designMessages struct {
	mu   sync.Mutex
	sent []string
	to   []string
	err  error
}

func (m *designMessages) QueueMessage(ctx context.Context, taskID, message string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return m.err
	}
	m.sent = append(m.sent, message)
	m.to = append(m.to, taskID+"/"+AgentSlotFrom(ctx))
	return nil
}

const twoFrames = `{
  "schema_version": 1,
  "title": "Sidebar",
  "summary": "A narrower sidebar",
  "frames": [
    {"id": "desktop", "name": "Desktop", "entry": "desktop.html", "width": 1280, "height": 800, "thumbnail": "thumbs/desktop.png"},
    {"id": "phone", "name": "Phone", "entry": "./phone/index.html", "width": 390, "height": 844}
  ]
}`

func writeDesignBundle(t *testing.T, dir string, files map[string]string) string {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func sidebarBundle(t *testing.T) string {
	t.Helper()
	return writeDesignBundle(t, filepath.Join(t.TempDir(), "sidebar"), map[string]string{
		"design.json":        twoFrames,
		"desktop.html":       "<!doctype html><link rel=stylesheet href=style.css><h1>Desktop</h1>",
		"phone/index.html":   "<!doctype html><link rel=stylesheet href=../style.css><h1>Phone</h1><script>document.body.dataset.ok=1</script>",
		"style.css":          "h1{color:teal}",
		"thumbs/desktop.png": designPNGSignature + "rest",
	})
}

func newDesignFixture(t *testing.T) (*store.Store, *DesignService, *designMessages) {
	t.Helper()
	s := newReviewTestStore(t)
	createTask(t, s, "task-1")
	svc := NewDesignService(s, NewDesignFileStore(filepath.Join(t.TempDir(), "design-files")), nil)
	messages := &designMessages{}
	svc.SetMessenger(messages)
	return s, svc, messages
}

func TestDesignBundleRefusals(t *testing.T) {
	t.Parallel()
	frame := func(extra string) string {
		return `{"schema_version":1,"title":"T","frames":[{"id":"a","name":"A","entry":"a.html","width":100,"height":100` + extra + `}]}`
	}
	cases := []struct {
		name  string
		files map[string]string
		setup func(t *testing.T, dir string)
		want  string
	}{
		{name: "no manifest", files: map[string]string{"a.html": "x"}, want: "design.json"},
		{name: "unknown field", files: map[string]string{"design.json": `{"schema_version":1,"title":"T","frames":[],"extra":1}`}, want: "unknown field"},
		{name: "schema version", files: map[string]string{"design.json": `{"schema_version":2,"title":"T"}`}, want: "schema_version"},
		{name: "no title", files: map[string]string{"design.json": `{"schema_version":1,"title":" ","frames":[]}`}, want: "title is required"},
		{name: "no frames", files: map[string]string{"design.json": `{"schema_version":1,"title":"T","frames":[]}`}, want: "at least one frame"},
		{name: "bad frame id", files: map[string]string{"a.html": "x", "design.json": `{"schema_version":1,"title":"T","frames":[{"id":"a b","name":"A","entry":"a.html","width":1,"height":1}]}`}, want: "id \"a b\""},
		{name: "duplicate frame id", files: map[string]string{"a.html": "x", "design.json": `{"schema_version":1,"title":"T","frames":[{"id":"a","name":"A","entry":"a.html","width":1,"height":1},{"id":"a","name":"B","entry":"a.html","width":1,"height":1}]}`}, want: "used twice"},
		{name: "no frame name", files: map[string]string{"a.html": "x", "design.json": `{"schema_version":1,"title":"T","frames":[{"id":"a","name":"","entry":"a.html","width":1,"height":1}]}`}, want: "name is required"},
		{name: "size", files: map[string]string{"a.html": "x", "design.json": `{"schema_version":1,"title":"T","frames":[{"id":"a","name":"A","entry":"a.html","width":0,"height":1}]}`}, want: "width and height"},
		{name: "entry climbs out", files: map[string]string{"design.json": `{"schema_version":1,"title":"T","frames":[{"id":"a","name":"A","entry":"../a.html","width":1,"height":1}]}`}, want: "relative path inside the bundle"},
		{name: "absolute entry", files: map[string]string{"design.json": `{"schema_version":1,"title":"T","frames":[{"id":"a","name":"A","entry":"/etc/a.html","width":1,"height":1}]}`}, want: "relative path inside the bundle"},
		{name: "entry not html", files: map[string]string{"a.txt": "x", "design.json": `{"schema_version":1,"title":"T","frames":[{"id":"a","name":"A","entry":"a.txt","width":1,"height":1}]}`}, want: "must be an HTML file"},
		{name: "missing entry", files: map[string]string{"design.json": frame("")}, want: "not a file of the bundle"},
		{name: "thumbnail not png", files: map[string]string{"a.html": "x", "t.png": "GIF89a", "design.json": frame(`,"thumbnail":"t.png"`)}, want: "must be a PNG"},
		{name: "missing thumbnail", files: map[string]string{"a.html": "x", "design.json": frame(`,"thumbnail":"t.png"`)}, want: "thumbnail \"t.png\" is not a file"},
		{name: "link out", files: map[string]string{"a.html": "x", "design.json": frame("")}, setup: func(t *testing.T, dir string) {
			outside := filepath.Join(t.TempDir(), "secret.txt")
			if err := os.WriteFile(outside, []byte("secret"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(outside, filepath.Join(dir, "secret.txt")); err != nil {
				t.Fatal(err)
			}
		}, want: "leads out of the bundle"},
		{name: "link to folder", files: map[string]string{"a.html": "x", "sub/b.css": "x", "design.json": frame("")}, setup: func(t *testing.T, dir string) {
			if err := os.Symlink(filepath.Join(dir, "sub"), filepath.Join(dir, "again")); err != nil {
				t.Fatal(err)
			}
		}, want: "links to folders"},
		{name: "too many files", files: map[string]string{"a.html": "x", "design.json": frame("")}, setup: func(t *testing.T, dir string) {
			for i := 0; i < DesignBundleMaxFiles; i++ {
				if err := os.WriteFile(filepath.Join(dir, "f"+strings.Repeat("x", i%7)+string(rune('a'+i%26))+string(rune('a'+i/26))), nil, 0o644); err != nil {
					t.Fatal(err)
				}
			}
		}, want: "more than 200 files"},
		{name: "too large", files: map[string]string{"a.html": "x", "design.json": frame("")}, setup: func(t *testing.T, dir string) {
			if err := os.WriteFile(filepath.Join(dir, "big.bin"), make([]byte, DesignBundleMaxBytes), 0o644); err != nil {
				t.Fatal(err)
			}
		}, want: "larger than 25 MiB"},
		{name: "control character", files: map[string]string{"a.html": "x", "b\x01.css": "x", "design.json": frame("")}, want: "character"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := writeDesignBundle(t, t.TempDir(), tc.files)
			if tc.setup != nil {
				tc.setup(t, dir)
			}
			_, err := LoadDesignBundle(dir)
			if !errors.Is(err, ErrDesignBundle) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestDesignBundleFollowsLinksInsideAndNormalisesPaths(t *testing.T) {
	t.Parallel()
	dir := sidebarBundle(t)
	if err := os.Symlink(filepath.Join(dir, "style.css"), filepath.Join(dir, "same.css")); err != nil {
		t.Fatal(err)
	}
	bundle, err := LoadDesignBundle(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := bundle.Manifest.Frames[1].Entry; got != "phone/index.html" {
		t.Fatalf("entry = %q", got)
	}
	var paths []string
	for _, f := range bundle.Files {
		paths = append(paths, f.Path+" "+f.ContentType)
	}
	want := "desktop.html text/html; charset=utf-8,phone/index.html text/html; charset=utf-8,same.css text/css; charset=utf-8,style.css text/css; charset=utf-8,thumbs/desktop.png image/png"
	if strings.Join(paths, ",") != want {
		t.Fatalf("files = %v", paths)
	}
}

func TestSubmitDesignKeepsImmutableRevisions(t *testing.T) {
	t.Parallel()
	s, svc, _ := newDesignFixture(t)
	ctx := context.Background()
	dir := sidebarBundle(t)
	first, err := svc.Submit(ctx, DesignSubmitInput{TaskID: "task-1", BundleDir: dir, AuthorTaskID: "task-1"})
	if err != nil {
		t.Fatal(err)
	}
	if first.Design.Name != "sidebar" || first.Design.Status != DesignProposed || first.Design.LatestRevision != 1 {
		t.Fatalf("design = %+v", first.Design)
	}
	if len(first.Frames) != 2 || first.Frames[1].URL != "/r/"+first.Revision.ID+"/phone/index.html" || first.Frames[0].ThumbnailURL == "" {
		t.Fatalf("frames = %+v", first.Frames)
	}
	if len(first.Revision.ID) != len("dr-")+32 {
		t.Fatalf("revision ID %q is not 128 random bits", first.Revision.ID)
	}
	oldStyle, err := s.GetDesignFile(ctx, first.Revision.ID, "style.css")
	if err != nil {
		t.Fatal(err)
	}

	writeDesignBundle(t, dir, map[string]string{"style.css": "h1{color:red}"})
	second, err := svc.Submit(ctx, DesignSubmitInput{TaskID: "task-1", Name: "sidebar", BundleDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if second.Design.ID != first.Design.ID || second.Design.LatestRevision != 2 || second.Revision.ID == first.Revision.ID {
		t.Fatalf("second = %+v %+v", second.Design, second.Revision)
	}
	if second.Design.AuthorTaskID != "task-1" {
		t.Fatalf("a resubmission without an author kept none: %+v", second.Design)
	}
	again, err := s.GetDesignFile(ctx, first.Revision.ID, "style.css")
	if err != nil || again.SHA256 != oldStyle.SHA256 {
		t.Fatalf("revision 1's file changed: %+v %v", again, err)
	}
	f, err := svc.Files().Open(oldStyle.SHA256)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	buf := make([]byte, 64)
	n, _ := f.Read(buf)
	if string(buf[:n]) != "h1{color:teal}" {
		t.Fatalf("kept file = %q", buf[:n])
	}
	old, err := svc.Design(ctx, first.Design.ID, 1)
	if err != nil || old.Revision.ID != first.Revision.ID || len(old.Revisions) != 2 {
		t.Fatalf("revision 1 = %+v %v", old, err)
	}
	items, err := svc.TaskDesigns(ctx, "task-1")
	if err != nil || len(items) != 1 || items[0].Revision != 2 || items[0].Frames != 2 || items[0].ThumbnailURL == "" {
		t.Fatalf("items = %+v %v", items, err)
	}
}

func TestSubmitDesignRefusesBadNamesAndUnknownTasks(t *testing.T) {
	t.Parallel()
	_, svc, _ := newDesignFixture(t)
	ctx := context.Background()
	if _, err := svc.Submit(ctx, DesignSubmitInput{TaskID: "task-1", Name: "a b", BundleDir: sidebarBundle(t)}); err == nil || !strings.Contains(err.Error(), "must match") {
		t.Fatalf("error = %v", err)
	}
	if _, err := svc.Submit(ctx, DesignSubmitInput{TaskID: "nope", BundleDir: sidebarBundle(t)}); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("error = %v", err)
	}
	bad := writeDesignBundle(t, filepath.Join(t.TempDir(), "has space"), map[string]string{"design.json": twoFrames})
	if _, err := svc.Submit(ctx, DesignSubmitInput{TaskID: "task-1", BundleDir: bad}); err == nil || !strings.Contains(err.Error(), "--name") {
		t.Fatalf("error = %v", err)
	}
}

func TestDesignLifecycle(t *testing.T) {
	t.Parallel()
	_, svc, messages := newDesignFixture(t)
	ctx := context.Background()
	dir := sidebarBundle(t)
	view, err := svc.Submit(ctx, DesignSubmitInput{TaskID: "task-1", BundleDir: dir, AuthorTaskID: "task-1", AuthorSlot: "design"})
	if err != nil {
		t.Fatal(err)
	}
	id := view.Design.ID
	status := func() string {
		d, err := svc.Design(ctx, id, 0)
		if err != nil {
			t.Fatal(err)
		}
		return d.Design.Status
	}
	if _, err := svc.Complete(ctx, id); err == nil {
		t.Fatal("a proposed design was completed")
	}
	if err := svc.Reopen(ctx, id); err == nil {
		t.Fatal("a proposed design was reopened")
	}
	if err := svc.RequestChanges(ctx, id); err != nil {
		t.Fatal(err)
	}
	if status() != DesignChangesRequested {
		t.Fatalf("status = %s", status())
	}
	if err := svc.Approve(ctx, id); err == nil {
		t.Fatal("approved a design with changes requested")
	}
	if _, err := svc.Submit(ctx, DesignSubmitInput{TaskID: "task-1", BundleDir: dir}); err != nil {
		t.Fatal(err)
	}
	if status() != DesignProposed {
		t.Fatalf("a new revision left status %s", status())
	}
	if err := svc.Reject(ctx, id); err != nil {
		t.Fatal(err)
	}
	if err := svc.Reopen(ctx, id); err != nil || status() != DesignProposed {
		t.Fatalf("reopen: %v %s", err, status())
	}
	if err := svc.Approve(ctx, id); err != nil {
		t.Fatal(err)
	}
	if err := svc.Withdraw(ctx, id); err == nil {
		t.Fatal("withdrew an approved design")
	}
	if d, err := svc.Complete(ctx, id); err != nil || d.Status != DesignCompleted || d.CompletedAt == nil {
		t.Fatalf("complete: %+v %v", d, err)
	}
	if d, err := svc.Complete(ctx, id); err != nil || d.Status != DesignCompleted {
		t.Fatalf("completing again: %+v %v", d, err)
	}
	if len(messages.sent) != 3 {
		t.Fatalf("messages = %q", messages.sent)
	}
	for i, m := range messages.sent {
		if !strings.HasPrefix(m, "[legato design] ") || messages.to[i] != "task-1/design" {
			t.Fatalf("message %d = %q to %s", i, m, messages.to[i])
		}
	}
	if !strings.Contains(messages.sent[0], "legato design feedback --json --task task-1 --name sidebar") {
		t.Fatalf("changes message = %q", messages.sent[0])
	}
}

func TestDesignDecisionStandsWhenTheAgentCannotBeTold(t *testing.T) {
	t.Parallel()
	_, svc, messages := newDesignFixture(t)
	ctx := context.Background()
	view, err := svc.Submit(ctx, DesignSubmitInput{TaskID: "task-1", BundleDir: sidebarBundle(t)})
	if err != nil {
		t.Fatal(err)
	}
	messages.err = errors.New("no session")
	if err := svc.RequestChanges(ctx, view.Design.ID); !errors.Is(err, ErrDesignAuthorOffline) {
		t.Fatalf("error = %v", err)
	}
	d, _ := svc.Design(ctx, view.Design.ID, 0)
	if d.Design.Status != DesignChangesRequested {
		t.Fatalf("status = %s", d.Design.Status)
	}
}

func TestDesignWithdraw(t *testing.T) {
	t.Parallel()
	_, svc, _ := newDesignFixture(t)
	ctx := context.Background()
	view, err := svc.Submit(ctx, DesignSubmitInput{TaskID: "task-1", BundleDir: sidebarBundle(t)})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Withdraw(ctx, view.Design.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Design(ctx, view.Design.ID, 0); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("error = %v", err)
	}
}

func f64(v float64) *float64 { return &v }

func TestDesignPinsCarryAcrossRevisionsIntoFeedback(t *testing.T) {
	t.Parallel()
	_, svc, _ := newDesignFixture(t)
	ctx := context.Background()
	dir := sidebarBundle(t)
	view, err := svc.Submit(ctx, DesignSubmitInput{TaskID: "task-1", BundleDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	id := view.Design.ID
	pin, err := svc.AddComment(ctx, id, DesignCommentInput{FrameID: "phone", X: f64(0.25), Y: f64(0.5), ViewportW: 390, ViewportH: 844,
		HintSelector: "nav > a.item", HintText: "  Settings\n\t<b>x</b>  ", Body: " Make this bigger "})
	if err != nil {
		t.Fatal(err)
	}
	if pin.Revision != 1 || pin.Body != "Make this bigger" || pin.HintText != "Settings <b>x</b>" {
		t.Fatalf("pin = %+v", pin)
	}
	general, err := svc.AddComment(ctx, id, DesignCommentInput{Body: "Overall too busy"})
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []DesignCommentInput{
		{FrameID: "watch", X: f64(0.1), Y: f64(0.1), Body: "x"},
		{FrameID: "phone", X: f64(1.5), Y: f64(0.1), Body: "x"},
		{FrameID: "phone", Y: f64(0.1), Body: "x"},
		{X: f64(0.1), Y: f64(0.1), Body: "x"},
		{FrameID: "phone", X: f64(0.1), Y: f64(0.1), Body: "  "},
	} {
		if _, err := svc.AddComment(ctx, id, bad); err == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
	if err := svc.RequestChanges(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Submit(ctx, DesignSubmitInput{TaskID: "task-1", BundleDir: dir}); err != nil {
		t.Fatal(err)
	}
	latest, err := svc.Design(ctx, id, 0)
	if err != nil {
		t.Fatal(err)
	}
	if latest.Revision.Revision != 2 || len(latest.Comments) != 2 || latest.Comments[0].Revision != 1 || *latest.Comments[0].X != 0.25 {
		t.Fatalf("revision 2 comments = %+v", latest.Comments)
	}
	if _, err := svc.ResolveComment(ctx, id, general.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.UpdateComment(ctx, id, pin.ID, "Make this much bigger"); err != nil {
		t.Fatal(err)
	}
	feedback, err := svc.Feedback(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if feedback.Revision != 2 || len(feedback.Comments) != 1 {
		t.Fatalf("feedback = %+v", feedback)
	}
	c := feedback.Comments[0]
	if c.FrameName != "Phone" || *c.X != 0.25 || *c.Y != 0.5 || c.Viewport.Width != 390 || c.Element.Selector != "nav > a.item" ||
		c.Text != "Make this much bigger" || !c.Submitted || c.Revision != 1 {
		t.Fatalf("feedback comment = %+v", c)
	}
}
