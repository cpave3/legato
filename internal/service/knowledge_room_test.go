package service

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/changeset"
)

type roomFixture struct {
	*knowledgeFixture
	rooms   *KnowledgeRooms
	mu      sync.Mutex
	now     time.Time
	changed []string
}

func newRoomFixture(t *testing.T) *roomFixture {
	t.Helper()
	return newRoomFixtureTelling(t, nil)
}

// newRoomFixtureTelling is a room fixture whose rooms tell agents through
// messenger.
func newRoomFixtureTelling(t *testing.T, messenger RoomMessenger) *roomFixture {
	t.Helper()
	f := &roomFixture{knowledgeFixture: newKnowledgeFixture(t), now: time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)}
	f.rooms = NewKnowledgeRooms(f.db, f.svc, KnowledgeRoomOptions{
		Now: f.clock,
		Changed: func(id string) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.changed = append(f.changed, id)
		},
		Messenger: messenger,
	})
	return f
}

func (f *roomFixture) clock() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.now
}

func (f *roomFixture) wait(d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.now = f.now.Add(d)
}

// page writes a page Obsidian made: properties, then the body.
func (f *roomFixture) page(t *testing.T, name, body string) {
	t.Helper()
	writePage(t, f.knowledgeFixture, name, "---\nowner: ops\n---\n\n"+body)
}

func (f *roomFixture) body(t *testing.T, name string) string {
	t.Helper()
	page, err := f.svc.Read(context.Background(), name)
	if err != nil {
		t.Fatal(err)
	}
	return page.Body
}

// push sends one edit as an editor would: replace from..to (UTF-16) with
// insert, at the room's version.
func (f *roomFixture) push(t *testing.T, id string, version int64, text string, from, to int, insert string) bool {
	t.Helper()
	cs, err := changeset.Of([]changeset.Change{{From: from, To: to, Insert: insert}}, changeset.UTF16Len(text))
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(cs)
	if err != nil {
		t.Fatal(err)
	}
	ok, _, err := f.rooms.Push(context.Background(), id, version, []RoomPush{{ClientID: "tab-1", Changes: data}}, RoomAuthor{Kind: RoomAuthorOperator})
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

func (f *roomFixture) tick(t *testing.T) {
	t.Helper()
	if err := f.rooms.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func (f *roomFixture) get(t *testing.T, id string) KnowledgeRoomView {
	t.Helper()
	view, err := f.rooms.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return view
}

const roomBody = "# Plan\n\nFirst paragraph.\n\nSecond paragraph.\n\nThird paragraph.\n"

func TestOpeningAPageGivesItsBodyAndOpeningItAgainJoinsTheSameRoom(t *testing.T) {
	t.Parallel()
	f := newRoomFixture(t)
	f.page(t, "projects/Plan.md", roomBody)
	ctx := context.Background()
	room, err := f.rooms.Open(ctx, "projects/plan")
	if err != nil {
		t.Fatal(err)
	}
	if room.Path != "projects/Plan.md" || room.Title != "Plan" || room.Text != roomBody || room.Version != 0 || !room.Saved {
		t.Fatalf("opened room: %+v", room)
	}
	if !strings.HasPrefix(room.URL, "obsidian://open?vault=My%20Vault&file=projects%2FPlan") {
		t.Fatalf("the room's Obsidian link: %q", room.URL)
	}
	if room.Frontmatter["owner"] != "ops" {
		t.Fatalf("the room's properties: %+v", room.Frontmatter)
	}
	again, err := f.rooms.Open(ctx, "Projects/Plan.md")
	if err != nil || again.ID != room.ID {
		t.Fatalf("opening again gave %+v, %v; want room %s", again, err, room.ID)
	}
}

func TestAnEditAtTheHeadVersionChangesTheRoomAndAStaleOneIsTurnedAway(t *testing.T) {
	t.Parallel()
	f := newRoomFixture(t)
	f.page(t, "Plan.md", roomBody)
	room, err := f.rooms.Open(context.Background(), "Plan.md")
	if err != nil {
		t.Fatal(err)
	}
	if !f.push(t, room.ID, 0, roomBody, 8, 13, "Opening") {
		t.Fatal("an edit at the head version was turned away")
	}
	if f.push(t, room.ID, 0, roomBody, 0, 0, "lost ") {
		t.Fatal("an edit at a stale version was taken")
	}
	got := f.get(t, room.ID)
	if got.Version != 1 || got.Text != strings.Replace(roomBody, "First", "Opening", 1) || got.Saved {
		t.Fatalf("room after the edits: %+v", got)
	}
	updates, err := f.rooms.Updates(context.Background(), room.ID, 0)
	if err != nil || len(updates) != 1 || updates[0].ClientID != "tab-1" || updates[0].AuthorKind != RoomAuthorOperator {
		t.Fatalf("the room's log: %+v %v", updates, err)
	}
	if len(f.changed) == 0 {
		t.Fatal("the edit told no one")
	}
}

func TestARoomSavesToThePageOnceTheEditsStop(t *testing.T) {
	t.Parallel()
	f := newRoomFixture(t)
	f.page(t, "Plan.md", roomBody)
	room, err := f.rooms.Open(context.Background(), "Plan.md")
	if err != nil {
		t.Fatal(err)
	}
	f.push(t, room.ID, 0, roomBody, 8, 13, "Opening")
	f.wait(time.Second)
	f.tick(t)
	if f.body(t, "Plan.md") != roomBody {
		t.Fatal("the room saved while the edits went on")
	}
	f.wait(2 * time.Second)
	f.tick(t)
	want := strings.Replace(roomBody, "First", "Opening", 1)
	if got := f.body(t, "Plan.md"); got != want {
		t.Fatalf("the page after the save:\n%s\nwant:\n%s", got, want)
	}
	if !strings.Contains(mustRead(t, filepath.Join(f.vault, "Plan.md")), "owner: ops") {
		t.Fatal("the save lost the page's properties")
	}
	if got := f.get(t, room.ID); !got.Saved || got.SavedVersion != 1 || got.SaveError != "" {
		t.Fatalf("room after the save: %+v", got.KnowledgeRoomState)
	}
}

func TestARoomSavesAtLeastEvery30SecondsWhileTheEditsGoOn(t *testing.T) {
	t.Parallel()
	f := newRoomFixture(t)
	f.page(t, "Plan.md", roomBody)
	room, err := f.rooms.Open(context.Background(), "Plan.md")
	if err != nil {
		t.Fatal(err)
	}
	text := roomBody
	for i := range 16 {
		if !f.push(t, room.ID, int64(i), text, 0, 0, "x") {
			t.Fatalf("edit %d was turned away", i)
		}
		text = "x" + text
		f.wait(2 * time.Second)
		f.tick(t)
	}
	if got := f.body(t, "Plan.md"); !strings.HasPrefix(got, "xxxxxxxxxxxxxxx") {
		t.Fatalf("after 32 s of edits the page is still:\n%s", got)
	}
}

func TestAnObsidianChangeIsTakenInBesideTheRoomsUnsavedEdits(t *testing.T) {
	t.Parallel()
	f := newRoomFixture(t)
	f.page(t, "Plan.md", roomBody)
	room, err := f.rooms.Open(context.Background(), "Plan.md")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.rooms.Seen(context.Background(), room.ID); err != nil {
		t.Fatal(err)
	}
	f.push(t, room.ID, 0, roomBody, 8, 13, "Opening")
	f.page(t, "Plan.md", strings.Replace(roomBody, "Third", "Last", 1))
	f.tick(t)
	both := strings.Replace(strings.Replace(roomBody, "First", "Opening", 1), "Third", "Last", 1)
	got := f.get(t, room.ID)
	if got.Text != both || got.OutsideAt == "" || got.Version != 2 {
		t.Fatalf("room after Obsidian's change: %+v", got)
	}
	updates, _ := f.rooms.Updates(context.Background(), room.ID, 1)
	if len(updates) != 1 || updates[0].AuthorKind != RoomAuthorOutside {
		t.Fatalf("the outside change's update: %+v", updates)
	}
	f.wait(3 * time.Second)
	f.tick(t)
	if body := f.body(t, "Plan.md"); body != both {
		t.Fatalf("the page after the save:\n%s\nwant both changes:\n%s", body, both)
	}
	f.tick(t)
	if got := f.get(t, room.ID); got.Text != both || !got.Saved {
		t.Fatalf("the room's own save was taken in again: %+v", got)
	}
}

func TestASaveThatMeetsAnObsidianChangeTakesItInThenSavesBoth(t *testing.T) {
	t.Parallel()
	f := newRoomFixture(t)
	f.page(t, "Plan.md", roomBody)
	room, err := f.rooms.Open(context.Background(), "Plan.md")
	if err != nil {
		t.Fatal(err)
	}
	f.push(t, room.ID, 0, roomBody, 8, 13, "Opening")
	f.page(t, "Plan.md", strings.Replace(roomBody, "Third", "Last", 1))
	f.wait(4 * time.Second)
	f.tick(t) // the save meets the change and takes it in
	f.wait(4 * time.Second)
	f.tick(t) // then saves both
	both := strings.Replace(strings.Replace(roomBody, "First", "Opening", 1), "Third", "Last", 1)
	if body := f.body(t, "Plan.md"); body != both {
		t.Fatalf("the page:\n%s\nwant:\n%s", body, both)
	}
}

func TestAChangeToThePropertiesAloneLeavesTheRoomsText(t *testing.T) {
	t.Parallel()
	f := newRoomFixture(t)
	f.page(t, "Plan.md", roomBody)
	room, err := f.rooms.Open(context.Background(), "Plan.md")
	if err != nil {
		t.Fatal(err)
	}
	_ = f.rooms.Seen(context.Background(), room.ID)
	writePage(t, f.knowledgeFixture, "Plan.md", "---\nowner: platform\n---\n\n"+roomBody)
	f.tick(t)
	if got := f.get(t, room.ID); got.Version != 0 || got.Text != roomBody || got.Frontmatter["owner"] != "platform" {
		t.Fatalf("room after a properties change: %+v", got)
	}
	f.push(t, room.ID, 0, roomBody, 0, 0, "x")
	f.wait(3 * time.Second)
	f.tick(t)
	if got := f.get(t, room.ID); got.SaveError != "" || !got.Saved {
		t.Fatalf("the save after a properties change: %+v", got.KnowledgeRoomState)
	}
}

func TestASaveWhoseRecordWasLostIsNotTakenInTwice(t *testing.T) {
	t.Parallel()
	f := newRoomFixture(t)
	f.page(t, "Plan.md", roomBody)
	ctx := context.Background()
	room, err := f.rooms.Open(ctx, "Plan.md")
	if err != nil {
		t.Fatal(err)
	}
	_ = f.rooms.Seen(ctx, room.ID)
	f.push(t, room.ID, 0, roomBody, 0, 0, "Intro\n\n")
	saving := "Intro\n\n" + roomBody
	// A save got as far as the file, and Legato stopped before recording it.
	if err := f.db.BeginKnowledgeRoomSave(ctx, room.ID, 1, saving); err != nil {
		t.Fatal(err)
	}
	stored, _ := f.db.GetKnowledgeRoom(ctx, room.ID)
	if _, err := f.svc.Edit(ctx, KnowledgeActor{}, EditPage{Path: "Plan.md", Version: stored.BaseFileVersion, Body: saving}); err != nil {
		t.Fatal(err)
	}
	f.tick(t)
	if got := f.get(t, room.ID); got.Text != saving || !got.Saved {
		t.Fatalf("room after its own save was found: %q saved %v", got.Text, got.Saved)
	}
}

func TestClosingARoomSavesItThenRemovesIt(t *testing.T) {
	t.Parallel()
	f := newRoomFixture(t)
	f.page(t, "Plan.md", roomBody)
	ctx := context.Background()
	room, err := f.rooms.Open(ctx, "Plan.md")
	if err != nil {
		t.Fatal(err)
	}
	f.push(t, room.ID, 0, roomBody, 0, 0, "x")
	if err := f.rooms.Close(ctx, room.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.rooms.Push(ctx, room.ID, 1, []RoomPush{{ClientID: "tab-1", Changes: json.RawMessage(`[[0,"y"],` + "2" + `]`)}}, RoomAuthor{Kind: RoomAuthorOperator}); err != ErrKnowledgeRoomClosing {
		t.Fatalf("an edit to a closing room: err %v, want ErrKnowledgeRoomClosing", err)
	}
	f.tick(t) // saves at once
	f.tick(t) // then closes
	if body := f.body(t, "Plan.md"); body != "x"+roomBody {
		t.Fatalf("the page after closing: %q", body)
	}
	if _, err := f.rooms.Get(ctx, room.ID); err != ErrKnowledgeRoomNotFound {
		t.Fatalf("a closed room: err %v", err)
	}
}

func TestARoomLeftWithNothingToSaveClosesAfterADay(t *testing.T) {
	t.Parallel()
	f := newRoomFixture(t)
	f.page(t, "Plan.md", roomBody)
	room, err := f.rooms.Open(context.Background(), "Plan.md")
	if err != nil {
		t.Fatal(err)
	}
	f.wait(23 * time.Hour)
	f.tick(t)
	if _, err := f.rooms.Get(context.Background(), room.ID); err != nil {
		t.Fatalf("a room closed before a day: %v", err)
	}
	f.wait(time.Hour)
	f.tick(t)
	if _, err := f.rooms.Get(context.Background(), room.ID); err != ErrKnowledgeRoomNotFound {
		t.Fatalf("a room left a day: err %v", err)
	}
}

func TestACloseWhoseSaveCannotSucceedIsTakenBack(t *testing.T) {
	t.Parallel()
	f := newRoomFixture(t)
	f.page(t, "Plan.md", roomBody)
	ctx := context.Background()
	room, err := f.rooms.Open(ctx, "Plan.md")
	if err != nil {
		t.Fatal(err)
	}
	// A body that opens with a --- block can never be saved as it is.
	f.push(t, room.ID, 0, roomBody, 0, 0, "---\nx: y\n---\n")
	if err := f.rooms.Close(ctx, room.ID); err != nil {
		t.Fatal(err)
	}
	_ = f.rooms.Tick(ctx)
	got := f.get(t, room.ID)
	if got.Closing || !strings.HasPrefix(got.SaveError, "body_has_frontmatter") {
		t.Fatalf("after the failed save: %+v", got.KnowledgeRoomState)
	}
	f.push(t, room.ID, 1, "---\nx: y\n---\n"+roomBody, 0, 14, "")
	f.wait(3 * time.Second)
	f.tick(t)
	if got := f.get(t, room.ID); !got.Saved || got.SaveError != "" {
		t.Fatalf("after mending the text: %+v", got.KnowledgeRoomState)
	}
}

func TestASaveAfterAnUnrecordedOneTakesItInFirst(t *testing.T) {
	t.Parallel()
	f := newRoomFixture(t)
	f.page(t, "Plan.md", roomBody)
	ctx := context.Background()
	room, err := f.rooms.Open(ctx, "Plan.md")
	if err != nil {
		t.Fatal(err)
	}
	f.push(t, room.ID, 0, roomBody, 0, 0, "A ")
	first := "A " + roomBody
	// The first save reached the file, and its record did not.
	if err := f.db.BeginKnowledgeRoomSave(ctx, room.ID, 1, first); err != nil {
		t.Fatal(err)
	}
	stored, _ := f.db.GetKnowledgeRoom(ctx, room.ID)
	if _, err := f.svc.Edit(ctx, KnowledgeActor{}, EditPage{Path: "Plan.md", Version: stored.BaseFileVersion, Body: first}); err != nil {
		t.Fatal(err)
	}
	f.push(t, room.ID, 1, first, 0, 0, "B ")
	for range 3 {
		f.wait(3 * time.Second)
		f.tick(t)
	}
	if body := f.body(t, "Plan.md"); body != "B A "+roomBody {
		t.Fatalf("the page after both saves: %q", body)
	}
}

func TestAnAgentsKnowledgeEditIsTakenInAsThatAgents(t *testing.T) {
	t.Parallel()
	f := newRoomFixture(t)
	f.page(t, "Plan.md", roomBody)
	ctx := context.Background()
	room, err := f.rooms.Open(ctx, "Plan.md")
	if err != nil {
		t.Fatal(err)
	}
	_ = f.rooms.Seen(ctx, room.ID)
	stored, _ := f.db.GetKnowledgeRoom(ctx, room.ID)
	if _, err := f.svc.Edit(ctx, KnowledgeActor{Task: "T-other"}, EditPage{Path: "Plan.md", Version: stored.BaseFileVersion, Body: roomBody + "\nMore.\n"}); err != nil {
		t.Fatal(err)
	}
	f.tick(t)
	updates, _ := f.rooms.Updates(ctx, room.ID, 0)
	if len(updates) != 1 || updates[0].AuthorKind != RoomAuthorOutside || updates[0].Author != "T-other" {
		t.Fatalf("the outside change: %+v", updates)
	}
}
