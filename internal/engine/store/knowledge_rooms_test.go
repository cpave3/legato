package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func openTestRoom(t *testing.T, s *Store, id, path string) KnowledgeRoom {
	t.Helper()
	room, _, err := s.OpenKnowledgeRoom(context.Background(), KnowledgeRoom{
		ID: id, Root: "vault", Path: path, PathKey: path, Head: "Hello\n", BaseText: "Hello\n", BaseFileVersion: "sha256:a",
	}, time.Unix(100, 0))
	if err != nil {
		t.Fatal(err)
	}
	return room
}

func TestOpeningAPagesRoomAgainJoinsTheRoomThatIsOpen(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	first, created, err := s.OpenKnowledgeRoom(ctx, KnowledgeRoom{ID: "kr-1", Root: "vault", Path: "a/Plan.md", PathKey: "a/plan.md", Head: "x", BaseText: "x", BaseFileVersion: "sha256:a"}, time.Unix(100, 0))
	if err != nil || !created {
		t.Fatalf("first open: created %v, err %v", created, err)
	}
	again, created, err := s.OpenKnowledgeRoom(ctx, KnowledgeRoom{ID: "kr-2", Root: "vault", Path: "A/plan.md", PathKey: "a/plan.md", Head: "other", BaseText: "other", BaseFileVersion: "sha256:b"}, time.Unix(200, 0))
	if err != nil || created {
		t.Fatalf("second open: created %v, err %v", created, err)
	}
	if again.ID != first.ID || again.Head != "x" || again.Path != "a/Plan.md" {
		t.Fatalf("second open gave %+v, want the first room", again)
	}
	other, created, err := s.OpenKnowledgeRoom(ctx, KnowledgeRoom{ID: "kr-3", Root: "trial", Path: "a/Plan.md", PathKey: "a/plan.md", Head: "y", BaseText: "y", BaseFileVersion: "sha256:c"}, time.Unix(200, 0))
	if err != nil || !created || other.ID != "kr-3" {
		t.Fatalf("a page of another root has its own room: %+v %v %v", other, created, err)
	}
}

func TestUpdatesAddOnlyAtTheRoomsHeadVersion(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	openTestRoom(t, s, "kr-1", "Plan.md")
	updates := []KnowledgeRoomUpdate{
		{ClientID: "c1", AuthorKind: "operator", Changes: `[5,[0,"!"],1]`},
		{ClientID: "c1", AuthorKind: "operator", Changes: `[6,[0,"!"],1]`},
	}
	room, err := s.AppendKnowledgeRoomUpdates(ctx, "kr-1", KnowledgeRoomAppend{From: 0, Head: "Hello!!\n", Pending: `[5,[0,"!!"],1]`, DirtySince: time.Unix(300, 0)}, updates, time.Unix(300, 0))
	if err != nil {
		t.Fatal(err)
	}
	if room.Version != 2 || room.Head != "Hello!!\n" || room.Pending != `[5,[0,"!!"],1]` || !room.DirtySince.Equal(time.Unix(300, 0)) {
		t.Fatalf("room after the add: %+v", room)
	}
	if _, err := s.AppendKnowledgeRoomUpdates(ctx, "kr-1", KnowledgeRoomAppend{From: 1, Head: "lost"}, updates[:1], time.Unix(301, 0)); !errors.Is(err, ErrKnowledgeRoomMoved) {
		t.Fatalf("an add at a stale version: err %v, want ErrKnowledgeRoomMoved", err)
	}
	got, err := s.KnowledgeRoomUpdatesSince(ctx, "kr-1", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Version != 1 || got[1].Version != 2 || got[1].Changes != `[6,[0,"!"],1]` {
		t.Fatalf("updates since 0: %+v", got)
	}
	later, err := s.KnowledgeRoomUpdatesSince(ctx, "kr-1", 1)
	if err != nil || len(later) != 1 || later[0].Version != 2 {
		t.Fatalf("updates since 1: %+v %v", later, err)
	}
	room, err = s.GetKnowledgeRoom(ctx, "kr-1")
	if err != nil || room.Head != "Hello!!\n" || room.Version != 2 {
		t.Fatalf("the stale add changed the room: %+v %v", room, err)
	}
	if !room.UpdatedAt.Equal(time.Unix(300, 0)) {
		t.Fatalf("updated at %v, want the time of the last add", room.UpdatedAt)
	}
}

func TestASavedRoomRemembersWhatTheFileHolds(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	openTestRoom(t, s, "kr-1", "Plan.md")
	if _, err := s.AppendKnowledgeRoomUpdates(ctx, "kr-1", KnowledgeRoomAppend{From: 0, Head: "Hello!\n", Pending: `[5,[0,"!"],1]`, DirtySince: time.Unix(300, 0)},
		[]KnowledgeRoomUpdate{{ClientID: "c", AuthorKind: "operator", Changes: `[5,[0,"!"],1]`}}, time.Unix(300, 0)); err != nil {
		t.Fatal(err)
	}
	if err := s.SetKnowledgeRoomSaveError(ctx, "kr-1", "knowledge_unavailable: the vault is missing"); err != nil {
		t.Fatal(err)
	}
	if err := s.BeginKnowledgeRoomSave(ctx, "kr-1", 1, "Hello!\n"); err != nil {
		t.Fatal(err)
	}
	if room, _ := s.GetKnowledgeRoom(ctx, "kr-1"); room.SavingVersion != 1 || room.SavingText != "Hello!\n" {
		t.Fatalf("a save under way: %+v", room)
	}
	save := KnowledgeRoomSave{SavedVersion: 1, BaseText: "Hello!\n", FileVersion: "sha256:b", At: time.Unix(310, 0)}
	if err := s.MarkKnowledgeRoomSaved(ctx, "kr-1", 0, save); !errors.Is(err, ErrKnowledgeRoomMoved) {
		t.Fatalf("a save recorded at a stale version: err %v, want ErrKnowledgeRoomMoved", err)
	}
	if err := s.MarkKnowledgeRoomSaved(ctx, "kr-1", 1, save); err != nil {
		t.Fatal(err)
	}
	room, err := s.GetKnowledgeRoom(ctx, "kr-1")
	if err != nil {
		t.Fatal(err)
	}
	if room.SavedVersion != 1 || room.BaseText != "Hello!\n" || room.BaseFileVersion != "sha256:b" || room.Pending != "" || !room.DirtySince.IsZero() ||
		room.SaveError != "" || room.SavingVersion != -1 || room.SavingText != "" || !room.SavedAt.Equal(time.Unix(310, 0)) {
		t.Fatalf("saved room: %+v", room)
	}
}

func TestAChangeFromOutsideMovesTheRoomsBase(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	openTestRoom(t, s, "kr-1", "Plan.md")
	room, err := s.AppendKnowledgeRoomUpdates(ctx, "kr-1", KnowledgeRoomAppend{
		From: 0, Head: "Hi\n", Base: &KnowledgeRoomBase{Text: "Hi\n", FileVersion: "sha256:obsidian"},
	}, []KnowledgeRoomUpdate{{ClientID: "legato", AuthorKind: "outside", Changes: `[[5,"Hi"],1]`}}, time.Unix(400, 0))
	if err != nil {
		t.Fatal(err)
	}
	if room.BaseText != "Hi\n" || room.BaseFileVersion != "sha256:obsidian" || !room.OutsideAt.Equal(time.Unix(400, 0)) || room.Version != 1 {
		t.Fatalf("room after an outside change: %+v", room)
	}
	if err := s.SetKnowledgeRoomFileVersion(ctx, "kr-1", "sha256:other", "sha256:x"); err != nil {
		t.Fatal(err)
	}
	if room, _ := s.GetKnowledgeRoom(ctx, "kr-1"); room.BaseFileVersion != "sha256:obsidian" {
		t.Fatalf("a file version set from a version the room no longer has: %+v", room)
	}
	if err := s.SetKnowledgeRoomFileVersion(ctx, "kr-1", "sha256:obsidian", "sha256:props"); err != nil {
		t.Fatal(err)
	}
	if room, _ := s.GetKnowledgeRoom(ctx, "kr-1"); room.BaseFileVersion != "sha256:props" || room.BaseText != "Hi\n" {
		t.Fatalf("a properties-only change: %+v", room)
	}
}

func TestClosingARoomRemovesItAndItsLog(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	openTestRoom(t, s, "kr-1", "Plan.md")
	openTestRoom(t, s, "kr-2", "Notes.md")
	if _, err := s.AppendKnowledgeRoomUpdates(ctx, "kr-1", KnowledgeRoomAppend{From: 0, Head: "Hello!\n"}, []KnowledgeRoomUpdate{{ClientID: "c", AuthorKind: "operator", Changes: `[5,[0,"!"],1]`}}, time.Unix(300, 0)); err != nil {
		t.Fatal(err)
	}
	if err := s.SetKnowledgeRoomClosing(ctx, "kr-1"); err != nil {
		t.Fatal(err)
	}
	if room, _ := s.GetKnowledgeRoom(ctx, "kr-1"); !room.Closing {
		t.Fatal("the room is not marked closing")
	}
	rooms, err := s.ListKnowledgeRooms(ctx)
	if err != nil || len(rooms) != 2 {
		t.Fatalf("rooms: %+v %v", rooms, err)
	}
	if err := s.CloseKnowledgeRoom(ctx, "kr-1", 0, time.Time{}); !errors.Is(err, ErrKnowledgeRoomMoved) {
		t.Fatalf("closing at a version the room left: %v", err)
	}
	if err := s.CloseKnowledgeRoom(ctx, "kr-1", 1, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetKnowledgeRoom(ctx, "kr-1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a closed room: err %v, want ErrNotFound", err)
	}
	if updates, err := s.KnowledgeRoomUpdatesSince(ctx, "kr-1", 0); err != nil || len(updates) != 0 {
		t.Fatalf("a closed room's log: %+v %v", updates, err)
	}
	if rooms, _ := s.ListKnowledgeRooms(ctx); len(rooms) != 1 || rooms[0].ID != "kr-2" {
		t.Fatalf("rooms after closing one: %+v", rooms)
	}
}

func TestAClosingRoomTakesNoEditButAnOutsideChange(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	openTestRoom(t, s, "kr-1", "Plan.md")
	if err := s.SetKnowledgeRoomClosing(ctx, "kr-1"); err != nil {
		t.Fatal(err)
	}
	edit := []KnowledgeRoomUpdate{{ClientID: "c", AuthorKind: "operator", Changes: `[5,[0,"!"],1]`}}
	if _, err := s.AppendKnowledgeRoomUpdates(ctx, "kr-1", KnowledgeRoomAppend{From: 0, Head: "Hello!\n"}, edit, time.Unix(300, 0)); !errors.Is(err, ErrKnowledgeRoomClosing) {
		t.Fatalf("an edit to a closing room: %v", err)
	}
	outside := KnowledgeRoomAppend{From: 0, Head: "Hi\n", Base: &KnowledgeRoomBase{Text: "Hi\n", FileVersion: "sha256:o"}}
	if _, err := s.AppendKnowledgeRoomUpdates(ctx, "kr-1", outside, []KnowledgeRoomUpdate{{ClientID: "o", AuthorKind: "outside", Changes: `[[5,"Hi"],1]`}}, time.Unix(301, 0)); err != nil {
		t.Fatalf("an outside change taken into a closing room: %v", err)
	}
	if _, err := s.AppendKnowledgeRoomUpdates(ctx, "kr-none", KnowledgeRoomAppend{From: 0, Head: "x"}, edit, time.Unix(302, 0)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an edit to no room: %v", err)
	}
	if err := s.ClearKnowledgeRoomClosing(ctx, "kr-1"); err != nil {
		t.Fatal(err)
	}
	if room, _ := s.GetKnowledgeRoom(ctx, "kr-1"); room.Closing {
		t.Fatal("the close was not taken back")
	}
}

func TestAnIdleRoomSeenSinceIsNotClosed(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	openTestRoom(t, s, "kr-1", "Plan.md")
	if err := s.SeeKnowledgeRoom(ctx, "kr-1", time.Unix(500, 0)); err != nil {
		t.Fatal(err)
	}
	if err := s.CloseKnowledgeRoom(ctx, "kr-1", 0, time.Unix(100, 0)); !errors.Is(err, ErrKnowledgeRoomMoved) {
		t.Fatalf("closing a room seen since: %v", err)
	}
	if err := s.CloseKnowledgeRoom(ctx, "kr-1", 0, time.Unix(500, 0)); err != nil {
		t.Fatal(err)
	}
}

func TestSeeingARoomKeepsItsLastSeenTime(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	openTestRoom(t, s, "kr-1", "Plan.md")
	if err := s.SeeKnowledgeRoom(ctx, "kr-1", time.Unix(500, 0)); err != nil {
		t.Fatal(err)
	}
	room, err := s.GetKnowledgeRoom(ctx, "kr-1")
	if err != nil || !room.LastSeenAt.Equal(time.Unix(500, 0)) {
		t.Fatalf("last seen %v, err %v", room.LastSeenAt, err)
	}
}

func TestARoomIsPairedWithAnAgentAndFoundByItsPage(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	openTestRoom(t, s, "kr-1", "a/plan.md")
	if err := s.SetKnowledgeRoomPair(ctx, "kr-1", "T-1", "ex-1"); err != nil {
		t.Fatal(err)
	}
	room, err := s.KnowledgeRoomByPage(ctx, "vault", "a/plan.md")
	if err != nil || room.ID != "kr-1" || room.PairedTask != "T-1" || room.PairedExecution != "ex-1" {
		t.Fatalf("room by page: %+v %v", room, err)
	}
	if _, err := s.KnowledgeRoomByPage(ctx, "vault", "other.md"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a page with no room: %v", err)
	}
	if err := s.SetKnowledgeRoomPair(ctx, "kr-none", "T-1", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("pairing a room that is not open: %v", err)
	}
}
