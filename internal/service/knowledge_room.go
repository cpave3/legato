package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/engine/changeset"
	"github.com/cpave3/legato/internal/engine/obsidianvault"
	"github.com/cpave3/legato/internal/engine/store"
)

// A knowledge room (LEG-1048) is a page of the knowledge base edited live
// by the operator and an agent. Its text and an ordered log of CodeMirror
// change sets are kept in the database, so every Legato process can add to
// it and serve it: an add counts only at the room's head version, which is
// what @codemirror/collab expects of its authority. One process, the one
// holding rooms.lock, runs Tick: it saves a room's text to the page through
// KnowledgeService.Edit once the edits stop, and takes in changes made to
// the file outside the room (Obsidian, Obsidian Sync, another agent's
// knowledge_edit) by mapping them over what the room has not saved.

var (
	// ErrKnowledgeRoomNotFound is a room that is not open.
	ErrKnowledgeRoomNotFound = errors.New("room_not_found: the room is not open")
	// ErrKnowledgeRoomClosing is a change to a room that is being closed.
	ErrKnowledgeRoomClosing = errors.New("room_closing: the room is being saved and closed")
	// ErrKnowledgeRoomBadUpdate is an update that does not fit the room's text.
	ErrKnowledgeRoomBadUpdate = errors.New("bad_update: the update does not fit the room's text")
)

// Who changes a room.
const (
	RoomAuthorOperator = "operator"
	RoomAuthorAgent    = "agent"
	RoomAuthorOutside  = "outside"
)

// roomOutsideClient is the client ID of an update taking in a change made
// outside the room; no editor has it, so every editor applies it.
const roomOutsideClient = "legato-outside"

// RoomKnowledge is what a room needs of the knowledge base.
type RoomKnowledge interface {
	Read(ctx context.Context, path string) (KnowledgePageView, error)
	Edit(ctx context.Context, actor KnowledgeActor, in EditPage) (WrittenPage, error)
	RootKey(ctx context.Context) string
	URLFor(ctx context.Context, path string) string
}

// KnowledgeRoomOptions are a room service's clock, IDs and timings. Changed
// is told the room's ID after every change to a room: an add, a save, an
// error, a close.
type KnowledgeRoomOptions struct {
	Now     func() time.Time
	NewID   func() string
	Changed func(roomID string)
	// Messenger tells agents they are paired, or no longer; nil tells none.
	Messenger RoomMessenger
	// SaveAfter is the quiet after the last edit that saves (3 s);
	// SaveAtMost how long edits may go on unsaved (30 s).
	SaveAfter, SaveAtMost time.Duration
	// WatchFor is how long after a viewer was last seen the room's file is
	// watched for outside changes (1 minute); CloseAfter how long a room
	// with nothing to save stays open with no viewer (24 hours).
	WatchFor, CloseAfter time.Duration
}

// KnowledgeRooms opens, changes, saves and closes knowledge rooms.
type KnowledgeRooms struct {
	db  *store.Store
	kb  RoomKnowledge
	opt KnowledgeRoomOptions
}

// NewKnowledgeRooms makes the room service.
func NewKnowledgeRooms(db *store.Store, kb RoomKnowledge, opt KnowledgeRoomOptions) *KnowledgeRooms {
	if opt.Now == nil {
		opt.Now = time.Now
	}
	if opt.NewID == nil {
		opt.NewID = func() string { return "kr-" + randomHex(8) }
	}
	if opt.Changed == nil {
		opt.Changed = func(string) {}
	}
	if opt.SaveAfter == 0 {
		opt.SaveAfter = 3 * time.Second
	}
	if opt.SaveAtMost == 0 {
		opt.SaveAtMost = 30 * time.Second
	}
	if opt.WatchFor == 0 {
		opt.WatchFor = time.Minute
	}
	if opt.CloseAfter == 0 {
		opt.CloseAfter = 24 * time.Hour
	}
	return &KnowledgeRooms{db: db, kb: kb, opt: opt}
}

// KnowledgeRoomView is a room as an editor opens it: its text at Version,
// and the page's properties as last read.
type KnowledgeRoomView struct {
	ID               string         `json:"id"`
	Path             string         `json:"path"`
	Title            string         `json:"title"`
	Version          int64          `json:"version"`
	Text             string         `json:"text"`
	Tags             []string       `json:"tags"`
	Frontmatter      map[string]any `json:"frontmatter,omitempty"`
	FrontmatterError string         `json:"frontmatter_error,omitempty"`
	// URL opens the page in Obsidian ("" with no usable root).
	URL string `json:"url,omitempty"`
	KnowledgeRoomState
}

// KnowledgeRoomState is how a room's saving stands.
type KnowledgeRoomState struct {
	Saved        bool   `json:"saved"`
	SavedVersion int64  `json:"saved_version"`
	SavedAt      string `json:"saved_at,omitempty"`
	OutsideAt    string `json:"outside_at,omitempty"`
	SaveError    string `json:"save_error,omitempty"`
	Closing      bool   `json:"closing,omitempty"`
	// PairedTask is the task whose agent the room is paired with; Running
	// says whether that agent runs now, with its tool and title.
	PairedTask    string `json:"paired_task,omitempty"`
	PairedRunning bool   `json:"paired_running,omitempty"`
	PairedKind    string `json:"paired_kind,omitempty"`
	PairedTitle   string `json:"paired_title,omitempty"`
}

// KnowledgeRoomSummary is a room in the list of open rooms.
type KnowledgeRoomSummary struct {
	ID        string `json:"id"`
	Path      string `json:"path"`
	Title     string `json:"title"`
	Version   int64  `json:"version"`
	UpdatedAt string `json:"updated_at"`
	SeenAt    string `json:"seen_at"`
	KnowledgeRoomState
}

// KnowledgeRoomUpdate is one change set of a room's log, as an editor
// applies it.
type KnowledgeRoomUpdate struct {
	Version    int64           `json:"version"`
	ClientID   string          `json:"client_id"`
	AuthorKind string          `json:"author_kind"`
	Author     string          `json:"author,omitempty"`
	Changes    json.RawMessage `json:"changes"`
}

// RoomPush is one change set an editor sends.
type RoomPush struct {
	ClientID string          `json:"client_id"`
	Changes  json.RawMessage `json:"changes"`
}

// RoomAuthor is who makes a change: a RoomAuthor* kind, and who.
type RoomAuthor struct {
	Kind, Name string
}

// Open opens a page's room, or joins the one open, and gives it.
func (r *KnowledgeRooms) Open(ctx context.Context, pagePath string) (KnowledgeRoomView, error) {
	page, err := r.kb.Read(ctx, pagePath)
	if err != nil {
		return KnowledgeRoomView{}, err
	}
	text := roomText(page.Body)
	room, _, err := r.db.OpenKnowledgeRoom(ctx, store.KnowledgeRoom{
		ID: r.opt.NewID(), Root: r.kb.RootKey(ctx), Path: page.Path, PathKey: obsidianvault.Fold(page.Path),
		Head: text, BaseText: text, BaseFileVersion: page.Version,
	}, r.opt.Now())
	if err != nil {
		return KnowledgeRoomView{}, err
	}
	if room.Closing {
		return KnowledgeRoomView{}, ErrKnowledgeRoomClosing
	}
	return r.roomView(ctx, room, &page), nil
}

// Get gives an open room, with the page's properties read now.
func (r *KnowledgeRooms) Get(ctx context.Context, id string) (KnowledgeRoomView, error) {
	room, err := r.room(ctx, id)
	if err != nil {
		return KnowledgeRoomView{}, err
	}
	page, err := r.kb.Read(ctx, room.Path)
	if err != nil {
		return r.roomView(ctx, room, nil), nil
	}
	return r.roomView(ctx, room, &page), nil
}

// State gives how a room's saving stands.
func (r *KnowledgeRooms) State(ctx context.Context, id string) (KnowledgeRoomState, int64, error) {
	room, err := r.room(ctx, id)
	if err != nil {
		return KnowledgeRoomState{}, 0, err
	}
	return r.roomState(ctx, room), room.Version, nil
}

// List lists the open rooms of the knowledge base's root now.
func (r *KnowledgeRooms) List(ctx context.Context) ([]KnowledgeRoomSummary, error) {
	rooms, err := r.db.ListKnowledgeRooms(ctx)
	if err != nil {
		return nil, err
	}
	root := r.kb.RootKey(ctx)
	out := []KnowledgeRoomSummary{}
	for _, room := range rooms {
		if room.Root != root {
			continue
		}
		out = append(out, KnowledgeRoomSummary{
			ID: room.ID, Path: room.Path, Title: pageTitle(room.Path), Version: room.Version,
			UpdatedAt: roomStamp(room.UpdatedAt), SeenAt: roomStamp(room.LastSeenAt), KnowledgeRoomState: r.roomState(ctx, room),
		})
	}
	return out, nil
}

// Updates lists a room's updates after version.
func (r *KnowledgeRooms) Updates(ctx context.Context, id string, since int64) ([]KnowledgeRoomUpdate, error) {
	if _, err := r.room(ctx, id); err != nil {
		return nil, err
	}
	rows, err := r.db.KnowledgeRoomUpdatesSince(ctx, id, since)
	if err != nil {
		return nil, err
	}
	out := make([]KnowledgeRoomUpdate, len(rows))
	for i, u := range rows {
		out[i] = KnowledgeRoomUpdate{Version: u.Version, ClientID: u.ClientID, AuthorKind: u.AuthorKind, Author: u.Author, Changes: json.RawMessage(u.Changes)}
	}
	return out, nil
}

// Seen records that someone has the room open now.
func (r *KnowledgeRooms) Seen(ctx context.Context, id string) error {
	return r.db.SeeKnowledgeRoom(ctx, id, r.opt.Now())
}

// Push adds an editor's change sets made at version from. It gives false
// and the room's version when from is not the head: the editor takes the
// updates it lacks, rebases its own and pushes again.
func (r *KnowledgeRooms) Push(ctx context.Context, id string, from int64, pushes []RoomPush, author RoomAuthor) (bool, int64, error) {
	room, err := r.room(ctx, id)
	if err != nil {
		return false, 0, err
	}
	if room.Closing {
		return false, room.Version, ErrKnowledgeRoomClosing
	}
	if room.Version != from || len(pushes) == 0 {
		return false, room.Version, nil
	}
	sets := make([]changeset.ChangeSet, len(pushes))
	updates := make([]store.KnowledgeRoomUpdate, len(pushes))
	for i, p := range pushes {
		cs, err := changeset.FromJSON(p.Changes)
		if err != nil {
			return false, room.Version, fmt.Errorf("%w: %v", ErrKnowledgeRoomBadUpdate, err)
		}
		sets[i] = cs
		updates[i] = store.KnowledgeRoomUpdate{ClientID: p.ClientID, AuthorKind: author.Kind, Author: author.Name, Changes: string(p.Changes)}
	}
	room, err = r.apply(ctx, room, sets, updates)
	if errors.Is(err, store.ErrKnowledgeRoomMoved) {
		current, gerr := r.room(ctx, id)
		if gerr != nil {
			return false, 0, gerr
		}
		return false, current.Version, nil
	}
	if err != nil {
		return false, 0, err
	}
	return true, room.Version, nil
}

// Change applies a change that change builds from the room's head text,
// at the head, trying again when another writer moves the room first. It
// gives the change applied and the room's version after it.
func (r *KnowledgeRooms) Change(ctx context.Context, id string, author RoomAuthor, change func(head string) (changeset.ChangeSet, error)) (changeset.ChangeSet, int64, error) {
	for range 5 {
		room, err := r.room(ctx, id)
		if err != nil {
			return changeset.ChangeSet{}, 0, err
		}
		if room.Closing {
			return changeset.ChangeSet{}, 0, ErrKnowledgeRoomClosing
		}
		cs, err := change(room.Head)
		if err != nil {
			return changeset.ChangeSet{}, 0, err
		}
		data, err := json.Marshal(cs)
		if err != nil {
			return changeset.ChangeSet{}, 0, err
		}
		update := store.KnowledgeRoomUpdate{ClientID: "legato-" + author.Kind, AuthorKind: author.Kind, Author: author.Name, Changes: string(data)}
		room, err = r.apply(ctx, room, []changeset.ChangeSet{cs}, []store.KnowledgeRoomUpdate{update})
		if errors.Is(err, store.ErrKnowledgeRoomMoved) {
			continue
		}
		if err != nil {
			return changeset.ChangeSet{}, 0, err
		}
		return cs, room.Version, nil
	}
	return changeset.ChangeSet{}, 0, store.ErrKnowledgeRoomMoved
}

// apply adds change sets made on the room's head and its updates.
func (r *KnowledgeRooms) apply(ctx context.Context, room store.KnowledgeRoom, sets []changeset.ChangeSet, updates []store.KnowledgeRoomUpdate) (store.KnowledgeRoom, error) {
	head, pending := room.Head, pendingOf(room)
	for _, cs := range sets {
		next, err := cs.Apply(head)
		if err != nil {
			return store.KnowledgeRoom{}, fmt.Errorf("%w: %v", ErrKnowledgeRoomBadUpdate, err)
		}
		if pending, err = pending.Compose(cs); err != nil {
			return store.KnowledgeRoom{}, fmt.Errorf("%w: %v", ErrKnowledgeRoomBadUpdate, err)
		}
		// Each step, so a batch cannot pass through a size it may not hold.
		if len(next) > knowledgeMaxBytes {
			return store.KnowledgeRoom{}, knowledgeErr(KnowledgePageTooLarge, fmt.Sprintf("the page would be over %d bytes", knowledgeMaxBytes))
		}
		head = next
	}
	add := store.KnowledgeRoomAppend{From: room.Version, Head: head}
	add.Pending, add.DirtySince = r.pendingState(pending, room.DirtySince)
	saved, err := r.db.AppendKnowledgeRoomUpdates(ctx, room.ID, add, updates, r.opt.Now())
	if errors.Is(err, store.ErrKnowledgeRoomClosing) {
		return store.KnowledgeRoom{}, ErrKnowledgeRoomClosing
	}
	if errors.Is(err, store.ErrNotFound) {
		return store.KnowledgeRoom{}, ErrKnowledgeRoomNotFound
	}
	if err != nil {
		return store.KnowledgeRoom{}, err
	}
	r.opt.Changed(room.ID)
	return saved, nil
}

// pendingState is what is stored of a pending change set: "" and no time
// when it changes nothing, else its JSON and since (now when unset).
func (r *KnowledgeRooms) pendingState(pending changeset.ChangeSet, since time.Time) (string, time.Time) {
	if pending.Empty() {
		return "", time.Time{}
	}
	data, err := json.Marshal(pending)
	if err != nil {
		return "", time.Time{}
	}
	if since.IsZero() {
		since = r.opt.Now()
	}
	return string(data), since
}

// Close marks a room to be closed: Tick saves what it has not saved, then
// removes it.
func (r *KnowledgeRooms) Close(ctx context.Context, id string) error {
	room, err := r.room(ctx, id)
	if err != nil {
		return err
	}
	err = r.db.SetKnowledgeRoomClosing(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return ErrKnowledgeRoomNotFound
	}
	if err != nil {
		return err
	}
	r.opt.Changed(id)
	if room.PairedTask != "" {
		r.tell(ctx, room.PairedTask, fmt.Sprintf("[legato room] The operator closed the room of %q: it is saved, and you are no longer paired with it.", room.Path))
	}
	return nil
}

// Tick saves the rooms whose edits have stopped, takes in outside changes
// to the files of rooms someone has open, and closes the rooms marked
// closing or left with no viewer. Only one process runs it.
func (r *KnowledgeRooms) Tick(ctx context.Context) error {
	rooms, err := r.db.ListKnowledgeRooms(ctx)
	if err != nil {
		return err
	}
	root := r.kb.RootKey(ctx)
	var errs []error
	for _, room := range rooms {
		if room.Root != root {
			continue
		}
		if err := r.tickRoom(ctx, room); err != nil {
			errs = append(errs, fmt.Errorf("room %s (%s): %w", room.ID, room.Path, err))
		}
	}
	return errors.Join(errs...)
}

func (r *KnowledgeRooms) tickRoom(ctx context.Context, room store.KnowledgeRoom) error {
	now := r.opt.Now()
	dirty := room.Pending != ""
	switch {
	case dirty && (room.Closing || now.Sub(room.UpdatedAt) >= r.opt.SaveAfter || now.Sub(room.DirtySince) >= r.opt.SaveAtMost):
		return r.save(ctx, room)
	case room.Closing, !dirty && now.Sub(room.LastSeenAt) >= r.opt.CloseAfter:
		// Only as the room was read: an edit, or a viewer, since keeps it.
		seen := room.LastSeenAt
		if room.Closing {
			seen = time.Time{}
		}
		err := r.db.CloseKnowledgeRoom(ctx, room.ID, room.Version, seen)
		if errors.Is(err, store.ErrKnowledgeRoomMoved) {
			return nil
		}
		if err != nil {
			return err
		}
		r.opt.Changed(room.ID)
		return nil
	case now.Sub(room.LastSeenAt) <= r.opt.WatchFor:
		return r.watch(ctx, room)
	}
	return nil
}

// save writes the room's text to the page at the version the room last
// read or wrote. A page changed outside the room is taken in first; the
// next tick saves both.
func (r *KnowledgeRooms) save(ctx context.Context, room store.KnowledgeRoom) error {
	if room.SavingVersion >= 0 {
		// An earlier save whose record is missing may have reached the
		// file: take it in before this one replaces its record.
		if changed, err := r.watchFile(ctx, room); err != nil || changed {
			return err
		}
	}
	if err := r.db.BeginKnowledgeRoomSave(ctx, room.ID, room.Version, room.Head); err != nil {
		return err
	}
	written, err := r.kb.Edit(ctx, r.actor(room), EditPage{Path: room.Path, Version: room.BaseFileVersion, Body: room.Head})
	var kerr *KnowledgeError
	if errors.As(err, &kerr) && kerr.Code == KnowledgeVersionConflict && kerr.Version != "" {
		return r.takeIn(ctx, room, kerr.Version, kerr.Body)
	}
	if err != nil {
		if room.Closing && errors.As(err, &kerr) && saveRefusedForGood(kerr.Code) {
			// A close whose save cannot succeed is taken back, so the
			// operator can mend the text rather than lose the room.
			if cerr := r.db.ClearKnowledgeRoomClosing(ctx, room.ID); cerr != nil {
				return cerr
			}
			// Its editors may edit again now, whether or not the error is new.
			r.opt.Changed(room.ID)
		}
		return r.failed(ctx, room, err)
	}
	return r.saved(ctx, room.ID, room.Version, room.Head, written.Version)
}

// saveRefusedForGood is whether a save's refusal stands until the text or
// the page changes: trying again every second will not mend it.
func saveRefusedForGood(code string) bool {
	switch code {
	case KnowledgeBodyHasFrontmatter, KnowledgeFrontmatterInvalid, KnowledgePageTooLarge, KnowledgePageNotFound, KnowledgeInvalidInput:
		return true
	}
	return false
}

// saved records that the page's file holds text, the room's text at
// version, at fileVersion: what the room changed after version is still
// pending.
func (r *KnowledgeRooms) saved(ctx context.Context, id string, version int64, text, fileVersion string) error {
	for range 5 {
		room, err := r.room(ctx, id)
		if err != nil {
			return err
		}
		pending := changeset.Identity(changeset.UTF16Len(text))
		updates, err := r.allUpdatesSince(ctx, id, version)
		if err != nil {
			return err
		}
		for _, u := range updates {
			cs, err := changeset.FromJSON([]byte(u.Changes))
			if err == nil {
				pending, err = pending.Compose(cs)
			}
			if err != nil {
				return fmt.Errorf("the room's update %d: %w", u.Version, err)
			}
		}
		save := store.KnowledgeRoomSave{SavedVersion: version, BaseText: text, FileVersion: fileVersion, At: r.opt.Now()}
		save.Pending, save.DirtySince = r.pendingState(pending, room.DirtySince)
		err = r.db.MarkKnowledgeRoomSaved(ctx, id, room.Version, save)
		if errors.Is(err, store.ErrKnowledgeRoomMoved) {
			continue
		}
		if err != nil {
			return err
		}
		r.opt.Changed(id)
		return nil
	}
	return store.ErrKnowledgeRoomMoved
}

// allUpdatesSince is every update of a room after version, read a page of
// the log at a time.
func (r *KnowledgeRooms) allUpdatesSince(ctx context.Context, id string, version int64) ([]store.KnowledgeRoomUpdate, error) {
	var all []store.KnowledgeRoomUpdate
	for {
		page, err := r.db.KnowledgeRoomUpdatesSince(ctx, id, version)
		if err != nil {
			return nil, err
		}
		all = append(all, page...)
		if len(page) < store.KnowledgeRoomUpdatesLimit {
			return all, nil
		}
		version = page[len(page)-1].Version
	}
}

// failed records why a save or a read of the page failed, once.
func (r *KnowledgeRooms) failed(ctx context.Context, room store.KnowledgeRoom, err error) error {
	if room.SaveError == err.Error() {
		return nil
	}
	if serr := r.db.SetKnowledgeRoomSaveError(ctx, room.ID, err.Error()); serr != nil {
		return serr
	}
	r.opt.Changed(room.ID)
	return err
}

// watch reads the page and takes in a change made outside the room.
func (r *KnowledgeRooms) watch(ctx context.Context, room store.KnowledgeRoom) error {
	_, err := r.watchFile(ctx, room)
	return err
}

// watchFile reads the page and takes in a change made outside the room,
// saying whether the file had changed.
func (r *KnowledgeRooms) watchFile(ctx context.Context, room store.KnowledgeRoom) (bool, error) {
	page, err := r.kb.Read(ctx, room.Path)
	if err != nil {
		return false, r.failed(ctx, room, err)
	}
	if page.Version == room.BaseFileVersion {
		return false, nil
	}
	return true, r.takeIn(ctx, room, page.Version, page.Body)
}

// takeIn takes in the page's body as its file holds it at fileVersion. A
// save of the room's own that was not recorded is recorded; a change of
// the properties alone moves the base; anything else is diffed against
// the base text and mapped over what the room has not saved, so neither
// side's change is lost.
func (r *KnowledgeRooms) takeIn(ctx context.Context, room store.KnowledgeRoom, fileVersion, body string) error {
	disk := roomText(body)
	if room.SavingVersion >= 0 && sameText(disk, room.SavingText) {
		return r.saved(ctx, room.ID, room.SavingVersion, room.SavingText, fileVersion)
	}
	if sameText(disk, room.BaseText) {
		if err := r.db.SetKnowledgeRoomFileVersion(ctx, room.ID, room.BaseFileVersion, fileVersion); err != nil {
			return err
		}
		r.opt.Changed(room.ID)
		return nil
	}
	outside := changeset.Diff(room.BaseText, disk)
	pending := pendingOf(room)
	mapped, err := outside.Map(pending, true)
	if err != nil {
		return err
	}
	rest, err := pending.Map(outside, false)
	if err != nil {
		return err
	}
	head, err := mapped.Apply(room.Head)
	if err != nil {
		return err
	}
	add := store.KnowledgeRoomAppend{From: room.Version, Head: head, Base: &store.KnowledgeRoomBase{Text: disk, FileVersion: fileVersion}}
	add.Pending, add.DirtySince = r.pendingState(rest, room.DirtySince)
	var updates []store.KnowledgeRoomUpdate
	if !mapped.Empty() {
		data, err := json.Marshal(mapped)
		if err != nil {
			return err
		}
		// A Legato agent's knowledge_edit names its task; Obsidian, none.
		// codeeval-ignore lost-errors/error-to-success: who wrote it only labels the change; unknown is Obsidian's.
		author, _ := r.db.KnowledgeWriteTask(ctx, room.Root, fileVersion)
		updates = []store.KnowledgeRoomUpdate{{ClientID: roomOutsideClient, AuthorKind: RoomAuthorOutside, Author: author, Changes: string(data)}}
	}
	_, err = r.db.AppendKnowledgeRoomUpdates(ctx, room.ID, add, updates, r.opt.Now())
	if errors.Is(err, store.ErrKnowledgeRoomMoved) {
		return nil // the next tick takes it in at the new head
	}
	if err != nil {
		return err
	}
	r.opt.Changed(room.ID)
	return nil
}

// actor is who a room's save writes as: its paired agent, else the
// operator, who has no keys of its own.
func (r *KnowledgeRooms) actor(room store.KnowledgeRoom) KnowledgeActor {
	return KnowledgeActor{Task: room.PairedTask, Execution: room.PairedExecution}
}

func (r *KnowledgeRooms) room(ctx context.Context, id string) (store.KnowledgeRoom, error) {
	room, err := r.db.GetKnowledgeRoom(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return store.KnowledgeRoom{}, ErrKnowledgeRoomNotFound
	}
	return room, err
}

// pendingOf is what a room has changed since its base text.
func pendingOf(room store.KnowledgeRoom) changeset.ChangeSet {
	if room.Pending != "" {
		if cs, err := changeset.FromJSON([]byte(room.Pending)); err == nil {
			return cs
		}
	}
	return changeset.Identity(changeset.UTF16Len(room.BaseText))
}

// roomText is a page's body as an editor has it: CodeMirror keeps lines
// apart with \n (it reads a lone \r as a break too), and Edit writes them
// back in the file's own ending.
func roomText(body string) string {
	return strings.ReplaceAll(strings.ReplaceAll(body, "\r\n", "\n"), "\r", "\n")
}

// sameText is whether two texts differ at most by the final newline Edit
// adds to a body without one.
func sameText(a, b string) bool {
	return strings.TrimSuffix(a, "\n") == strings.TrimSuffix(b, "\n")
}

func pageTitle(p string) string {
	base := path.Base(p)
	if strings.EqualFold(path.Ext(base), ".md") {
		base = base[:len(base)-3]
	}
	return base
}

func roomStamp(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// roomState is how a room's saving stands, and its paired agent.
func (r *KnowledgeRooms) roomState(ctx context.Context, room store.KnowledgeRoom) KnowledgeRoomState {
	state := KnowledgeRoomState{
		Saved: room.Pending == "", SavedVersion: room.SavedVersion, SavedAt: roomStamp(room.SavedAt), OutsideAt: roomStamp(room.OutsideAt),
		SaveError: room.SaveError, Closing: room.Closing, PairedTask: room.PairedTask,
	}
	if room.PairedTask == "" {
		return state
	}
	// codeeval-ignore lost-errors/error-to-success: a pairing whose task cannot be read shows its ID alone.
	if task, err := r.db.GetTask(ctx, room.PairedTask); err == nil && task != nil {
		state.PairedTitle = task.Title
	}
	// codeeval-ignore lost-errors/error-to-success: a session that cannot be read is shown as not running, which offers Resume and Pair with….
	if session, err := r.db.GetAgentSessionByTaskID(ctx, room.PairedTask); err == nil {
		state.PairedRunning, state.PairedKind = true, session.AgentKind
	}
	return state
}

func (r *KnowledgeRooms) roomView(ctx context.Context, room store.KnowledgeRoom, page *KnowledgePageView) KnowledgeRoomView {
	view := KnowledgeRoomView{ID: room.ID, Path: room.Path, Title: pageTitle(room.Path), Version: room.Version, Text: room.Head, Tags: []string{}, URL: r.kb.URLFor(ctx, room.Path), KnowledgeRoomState: r.roomState(ctx, room)}
	if page != nil {
		view.Tags, view.Frontmatter, view.FrontmatterError = page.Tags, page.Frontmatter, page.FrontmatterError
		if view.Tags == nil {
			view.Tags = []string{}
		}
	}
	return view
}
