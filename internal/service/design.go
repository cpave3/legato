package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
)

// Design statuses: the same states as a plan's, kept apart (LEG-768 D1).
const (
	DesignProposed         = "proposed"
	DesignChangesRequested = "changes_requested"
	DesignApproved         = "approved"
	DesignRejected         = "rejected"
	DesignCompleted        = "completed"
)

// DesignMessenger tells a design's author agent of a decision, between its
// turns. The agent service is one (QueueMessage).
type DesignMessenger interface {
	QueueMessage(ctx context.Context, taskID, message string) error
}

// ErrDesignAuthorOffline: the decision is stored, and the agent was not
// told; it reads it with `legato design feedback` when it next looks.
var ErrDesignAuthorOffline = errors.New("the design's agent could not be told; it can read the feedback with legato design feedback")

// DesignService keeps designs: agent-made canvases of HTML frames, their
// immutable revisions, the operator's pins and comments, and the verdicts.
// Only agents write designs; people comment and decide (LEG-768 D2).
type DesignService struct {
	store     *store.Store
	files     *DesignFileStore
	bus       *events.Bus
	messenger DesignMessenger
}

func NewDesignService(s *store.Store, files *DesignFileStore, bus *events.Bus) *DesignService {
	return &DesignService{store: s, files: files, bus: bus}
}

// SetMessenger wires how the author agent is told of decisions.
func (d *DesignService) SetMessenger(m DesignMessenger) { d.messenger = m }

// Files is where the revisions' files are kept.
func (d *DesignService) Files() *DesignFileStore { return d.files }

// DesignSubmitInput is a submission: the task and design name, the bundle,
// and the agent that made it, which decisions are sent to.
type DesignSubmitInput struct {
	TaskID       string
	Name         string
	BundleDir    string
	AuthorTaskID string
	AuthorSlot   string
}

// DesignFrame is a frame of a revision, with the path the content origin
// serves its entry at (DesignContentPath).
type DesignFrame struct {
	DesignFrameSpec
	URL          string `json:"url"`
	ThumbnailURL string `json:"thumbnail_url,omitempty"`
}

// DesignView is a design at one revision.
type DesignView struct {
	Design    store.Design           `json:"design"`
	Revision  store.DesignRevision   `json:"revision"`
	Sections  []DesignSectionSpec    `json:"sections,omitempty"`
	Frames    []DesignFrame          `json:"frames"`
	Files     []store.DesignFile     `json:"files"`
	Revisions []store.DesignRevision `json:"revisions"`
	// Comments are every comment on the design, whatever revision each
	// was made on (its Revision); the UI marks those of earlier ones.
	Comments []store.DesignComment `json:"comments"`
}

// DesignListItem is a design in brief.
type DesignListItem struct {
	DesignID     string `json:"design_id"`
	TaskID       string `json:"task_id"`
	Name         string `json:"name"`
	Title        string `json:"title"`
	Summary      string `json:"summary"`
	Status       string `json:"status"`
	Revision     int    `json:"revision"`
	Frames       int    `json:"frames"`
	OpenComments int    `json:"open_comments"`
	ThumbnailURL string `json:"thumbnail_url,omitempty"`
	UpdatedAt    string `json:"updated_at"`
}

// DesignContentPath is where the content origin serves a revision's file.
// The revision ID is long and random, so the address is its capability.
func DesignContentPath(revisionID, filePath string) string {
	segments := strings.Split(filePath, "/")
	for i, s := range segments {
		segments[i] = url.PathEscape(s)
	}
	return "/r/" + revisionID + "/" + strings.Join(segments, "/")
}

// newDesignRevisionID is 128 random bits: the content origin serves a
// revision's files to whoever names it, as an iframe cannot send a token.
func newDesignRevisionID() string { return "dr-" + randomHex(16) }

// Submit stores a bundle as the next revision of the task's design of that
// name, which then waits for the operator's verdict again.
func (d *DesignService) Submit(ctx context.Context, in DesignSubmitInput) (*DesignView, error) {
	if _, err := d.store.GetTask(ctx, in.TaskID); err != nil {
		return nil, err
	}
	if in.Name == "" {
		in.Name = DesignNameFromDir(in.BundleDir)
		if in.Name == "" {
			return nil, fmt.Errorf("name the design with --name: its folder's name is not a valid design name (%s)", designNamePattern)
		}
	}
	if !designName.MatchString(in.Name) {
		return nil, fmt.Errorf("design name %q must match %s", in.Name, designNamePattern)
	}
	bundle, err := LoadDesignBundle(in.BundleDir)
	if err != nil {
		return nil, err
	}
	designID, revision := "dz-"+randomHex(8), 1
	existing, err := d.store.GetDesignByTaskName(ctx, in.TaskID, in.Name)
	switch {
	case err == nil:
		designID, revision = existing.ID, existing.LatestRevision+1
		if in.AuthorTaskID == "" {
			in.AuthorTaskID, in.AuthorSlot = existing.AuthorTaskID, existing.AuthorSlot
		}
	case !errors.Is(err, store.ErrNotFound):
		return nil, err
	}
	for _, f := range bundle.Files {
		if err := d.files.Put(f.SHA256, f.Content); err != nil {
			return nil, fmt.Errorf("keep %s: %w", f.Path, err)
		}
	}
	manifest, err := json.Marshal(bundle.Manifest)
	if err != nil {
		return nil, err
	}
	design := store.Design{ID: designID, TaskID: in.TaskID, Name: in.Name, Title: bundle.Manifest.Title,
		Summary: bundle.Manifest.Summary, Status: DesignProposed, LatestRevision: revision,
		AuthorTaskID: in.AuthorTaskID, AuthorSlot: in.AuthorSlot, SourceBundlePath: bundle.Dir}
	rev := store.DesignRevision{ID: newDesignRevisionID(), DesignID: designID, Revision: revision, ManifestJSON: string(manifest), Bytes: bundle.Bytes}
	files := make([]store.DesignFile, 0, len(bundle.Files))
	for _, f := range bundle.Files {
		files = append(files, store.DesignFile{Path: f.Path, SHA256: f.SHA256, Size: int64(len(f.Content)), ContentType: f.ContentType})
	}
	if err := d.store.InsertDesignRevision(ctx, design, rev, files); err != nil {
		return nil, err
	}
	d.publish(design, rev.ID, "submitted")
	return d.Design(ctx, designID, 0)
}

// Resolve finds the task's design of a name, for a change.
func (d *DesignService) Resolve(ctx context.Context, taskID, name string) (*store.Design, error) {
	return d.store.GetDesignByTaskName(ctx, taskID, name)
}

// ResolveForRead finds the design a read names: the task's design of that
// name, or with no name its latest.
func (d *DesignService) ResolveForRead(ctx context.Context, taskID, name string) (*store.Design, error) {
	if name != "" {
		return d.store.GetDesignByTaskName(ctx, taskID, name)
	}
	designs, err := d.store.ListDesignsByTask(ctx, taskID)
	if err != nil {
		return nil, err
	}
	if len(designs) == 0 {
		return nil, store.ErrNotFound
	}
	return &designs[0], nil
}

// ResolveForChange finds the design a change names: with no name, the
// task's only design.
func (d *DesignService) ResolveForChange(ctx context.Context, taskID, name string) (*store.Design, error) {
	if name != "" {
		return d.store.GetDesignByTaskName(ctx, taskID, name)
	}
	designs, err := d.store.ListDesignsByTask(ctx, taskID)
	if err != nil {
		return nil, err
	}
	switch len(designs) {
	case 0:
		return nil, store.ErrNotFound
	case 1:
		return &designs[0], nil
	}
	return nil, fmt.Errorf("the task has %d designs: name one with --name", len(designs))
}

// Design reads a design at a revision, 0 for its latest.
func (d *DesignService) Design(ctx context.Context, designID string, revision int) (*DesignView, error) {
	design, err := d.store.GetDesign(ctx, designID)
	if err != nil {
		return nil, err
	}
	if revision == 0 {
		revision = design.LatestRevision
	}
	rev, err := d.store.GetDesignRevision(ctx, designID, revision)
	if err != nil {
		return nil, err
	}
	manifest, err := decodeDesignManifest(rev.ManifestJSON)
	if err != nil {
		return nil, err
	}
	files, err := d.store.ListDesignFiles(ctx, rev.ID)
	if err != nil {
		return nil, err
	}
	revisions, err := d.store.ListDesignRevisions(ctx, designID)
	if err != nil {
		return nil, err
	}
	comments, err := d.store.ListDesignComments(ctx, designID)
	if err != nil {
		return nil, err
	}
	return &DesignView{Design: *design, Revision: *rev, Sections: manifest.Sections, Frames: designFrames(rev.ID, manifest), Files: files, Revisions: revisions, Comments: comments}, nil
}

func decodeDesignManifest(raw string) (DesignManifest, error) {
	var m DesignManifest
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return m, fmt.Errorf("read design manifest: %w", err)
	}
	return m, nil
}

func designFrames(revisionID string, m DesignManifest) []DesignFrame {
	frames := make([]DesignFrame, 0, len(m.Frames))
	for _, f := range m.Frames {
		frame := DesignFrame{DesignFrameSpec: f, URL: DesignContentPath(revisionID, f.Entry)}
		if f.Thumbnail != "" {
			frame.ThumbnailURL = DesignContentPath(revisionID, f.Thumbnail)
		}
		frames = append(frames, frame)
	}
	return frames
}

// TaskDesigns lists a task's designs, newest first.
func (d *DesignService) TaskDesigns(ctx context.Context, taskID string) ([]DesignListItem, error) {
	if _, err := d.store.GetTask(ctx, taskID); err != nil {
		return nil, err
	}
	designs, err := d.store.ListDesignsByTask(ctx, taskID)
	if err != nil {
		return nil, err
	}
	return d.listItems(ctx, designs)
}

// Proposed lists the designs that wait for the operator's verdict.
func (d *DesignService) Proposed(ctx context.Context) ([]DesignListItem, error) {
	designs, err := d.store.ListDesigns(ctx)
	if err != nil {
		return nil, err
	}
	waiting := designs[:0]
	for _, design := range designs {
		if design.Status == DesignProposed {
			waiting = append(waiting, design)
		}
	}
	return d.listItems(ctx, waiting)
}

func (d *DesignService) listItems(ctx context.Context, designs []store.Design) ([]DesignListItem, error) {
	out := []DesignListItem{}
	for _, design := range designs {
		rev, err := d.store.GetDesignRevision(ctx, design.ID, design.LatestRevision)
		if err != nil {
			return nil, err
		}
		manifest, err := decodeDesignManifest(rev.ManifestJSON)
		if err != nil {
			return nil, err
		}
		comments, err := d.store.ListDesignComments(ctx, design.ID)
		if err != nil {
			return nil, err
		}
		open := 0
		for _, c := range comments {
			if c.ResolvedAt == nil {
				open++
			}
		}
		item := DesignListItem{DesignID: design.ID, TaskID: design.TaskID, Name: design.Name, Title: design.Title, Summary: design.Summary,
			Status: design.Status, Revision: design.LatestRevision, Frames: len(manifest.Frames), OpenComments: open, UpdatedAt: design.UpdatedAt}
		for _, f := range manifest.Frames {
			if f.Thumbnail != "" {
				item.ThumbnailURL = DesignContentPath(rev.ID, f.Thumbnail)
				break
			}
		}
		out = append(out, item)
	}
	return out, nil
}

// DesignCommentInput is a comment: a pin on a frame of a revision (FrameID
// with X and Y, fractions of the frame from its top left) or a general
// comment (no frame). The hint is what the frame's code reported was under
// the pin: kept as plain text, for display and for the agent.
type DesignCommentInput struct {
	Revision     int      `json:"revision,omitempty"`
	FrameID      string   `json:"frame_id,omitempty"`
	X            *float64 `json:"x,omitempty"`
	Y            *float64 `json:"y,omitempty"`
	ViewportW    int      `json:"viewport_w,omitempty"`
	ViewportH    int      `json:"viewport_h,omitempty"`
	HintSelector string   `json:"hint_selector,omitempty"`
	HintText     string   `json:"hint_text,omitempty"`
	Body         string   `json:"body"`
}

// AddComment adds a comment to a revision, the latest when none is named.
func (d *DesignService) AddComment(ctx context.Context, designID string, in DesignCommentInput) (*store.DesignComment, error) {
	view, err := d.Design(ctx, designID, in.Revision)
	if err != nil {
		return nil, err
	}
	if view.Design.Status == DesignCompleted {
		return nil, fmt.Errorf("the design is completed: it takes no more comments")
	}
	body, err := designCommentBody(in.Body)
	if err != nil {
		return nil, err
	}
	comment := store.DesignComment{ID: "dc-" + randomHex(8), DesignID: designID, RevisionID: view.Revision.ID, Revision: view.Revision.Revision, Body: body}
	if in.FrameID != "" {
		known := false
		for _, f := range view.Frames {
			known = known || f.ID == in.FrameID
		}
		if !known {
			return nil, fmt.Errorf("revision %d has no frame %q", view.Revision.Revision, in.FrameID)
		}
		if !designFraction(in.X) || !designFraction(in.Y) {
			return nil, fmt.Errorf("a pin needs x and y from 0 to 1, as fractions of the frame")
		}
		if in.ViewportW < 0 || in.ViewportH < 0 || in.ViewportW > DesignMaxFrameSide || in.ViewportH > DesignMaxFrameSide {
			return nil, fmt.Errorf("the viewport must be from 0 to %d", DesignMaxFrameSide)
		}
		comment.FrameID, comment.X, comment.Y = in.FrameID, in.X, in.Y
		comment.ViewportW, comment.ViewportH = in.ViewportW, in.ViewportH
		comment.HintSelector = designHint(in.HintSelector, designMaxHintSelector)
		comment.HintText = designHint(in.HintText, designMaxHintText)
	} else if in.X != nil || in.Y != nil {
		return nil, fmt.Errorf("a pin needs the frame it is on")
	}
	if err := d.store.InsertDesignComment(ctx, comment); err != nil {
		return nil, err
	}
	d.publish(view.Design, view.Revision.ID, "comment")
	return d.store.GetDesignComment(ctx, designID, comment.ID)
}

func designFraction(v *float64) bool {
	return v != nil && !math.IsNaN(*v) && *v >= 0 && *v <= 1
}

func designCommentBody(body string) (string, error) {
	body = strings.TrimSpace(body)
	if body == "" {
		return "", fmt.Errorf("comment body is required")
	}
	if utf8.RuneCountInString(body) > designMaxCommentBody {
		return "", fmt.Errorf("a comment is at most %d characters", designMaxCommentBody)
	}
	return body, nil
}

// designHint keeps an untrusted hint as one short line of printable text.
func designHint(s string, max int) string {
	s = strings.ToValidUTF8(s, "")
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) > max {
		s = string([]rune(s)[:max])
	}
	return s
}

// UpdateComment changes a comment's text.
func (d *DesignService) UpdateComment(ctx context.Context, designID, commentID, body string) (*store.DesignComment, error) {
	body, err := designCommentBody(body)
	if err != nil {
		return nil, err
	}
	design, err := d.store.GetDesign(ctx, designID)
	if err != nil {
		return nil, err
	}
	if err := d.store.UpdateDesignCommentBody(ctx, designID, commentID, body); err != nil {
		return nil, err
	}
	comment, err := d.store.GetDesignComment(ctx, designID, commentID)
	if err != nil {
		return nil, err
	}
	d.publish(*design, comment.RevisionID, "comment_updated")
	return comment, nil
}

// ResolveComment resolves a comment, or opens it again.
func (d *DesignService) ResolveComment(ctx context.Context, designID, commentID string, resolved bool) (*store.DesignComment, error) {
	design, err := d.store.GetDesign(ctx, designID)
	if err != nil {
		return nil, err
	}
	if err := d.store.SetDesignCommentResolved(ctx, designID, commentID, resolved); err != nil {
		return nil, err
	}
	comment, err := d.store.GetDesignComment(ctx, designID, commentID)
	if err != nil {
		return nil, err
	}
	d.publish(*design, comment.RevisionID, "comment_resolved")
	return comment, nil
}

// decide moves a design from one of the statuses allowed to another, and
// tells its author agent. The decision stands when the agent cannot be
// told: ErrDesignAuthorOffline says so.
func (d *DesignService) decide(ctx context.Context, designID, to, kind string, from []string, before func(store.Design) error, message func(store.Design) string) error {
	design, err := d.store.GetDesign(ctx, designID)
	if err != nil {
		return err
	}
	allowed := false
	for _, s := range from {
		allowed = allowed || design.Status == s
	}
	if !allowed {
		return fmt.Errorf("the design is %s: it must be %s to be %s", design.Status, strings.Join(from, " or "), kind)
	}
	if before != nil {
		if err := before(*design); err != nil {
			return err
		}
	}
	if err := d.store.SetDesignStatus(ctx, designID, to); err != nil {
		return err
	}
	rev, err := d.store.GetDesignRevision(ctx, designID, design.LatestRevision)
	if err != nil {
		return err
	}
	design.Status = to
	d.publish(*design, rev.ID, kind)
	if message == nil {
		return nil
	}
	return d.tell(ctx, *design, message(*design))
}

func (d *DesignService) tell(ctx context.Context, design store.Design, message string) error {
	taskID := design.AuthorTaskID
	if taskID == "" {
		taskID = design.TaskID
	}
	if d.messenger == nil {
		return ErrDesignAuthorOffline
	}
	if err := d.messenger.QueueMessage(WithAgentSlot(ctx, design.AuthorSlot), taskID, message); err != nil {
		return fmt.Errorf("%w: %v", ErrDesignAuthorOffline, err)
	}
	return nil
}

// designFlags are the flags that name a design in the agent's commands.
func designFlags(design store.Design) string {
	return fmt.Sprintf("--task %s --name %s", design.TaskID, design.Name)
}

// RequestChanges sends the open comments to the design's agent, which
// reads them with `legato design feedback` and submits the next revision.
// While a workflow gate waits on the design (LEG-780), the request is that
// gate's revise: the workflow's revise steps tell the agent, so the design
// does not as well; a gate with no revise refuses it.
func (d *DesignService) RequestChanges(ctx context.Context, designID string) error {
	bound, err := requestChangesWhileBound(ctx, d.store, "design", designID)
	if err != nil {
		return err
	}
	message := func(design store.Design) string {
		return fmt.Sprintf("[legato design] Changes requested on design %q (revision %d). Run `legato design feedback --json %s` to read the pins and comments, change the bundle, then submit it again with `legato design submit <bundle-dir> %s`.",
			design.Name, design.LatestRevision, designFlags(design), designFlags(design))
	}
	if bound {
		message = nil
	}
	return d.decide(ctx, designID, DesignChangesRequested, "changes_requested", []string{DesignProposed},
		func(design store.Design) error { return d.store.SubmitDesignComments(ctx, design.ID) }, message)
}

// AwaitVerdict puts a design up for the operator's verdict again on its
// latest revision: a workflow gate that names it opens (LEG-780). A design
// changes were requested on, which no new revision has answered, is
// proposed again; any other is left as it is.
func (d *DesignService) AwaitVerdict(ctx context.Context, designID string) error {
	design, err := d.store.GetDesign(ctx, designID)
	if err != nil || design.Status != DesignChangesRequested {
		return err
	}
	return d.decide(ctx, designID, DesignProposed, "proposed", []string{DesignChangesRequested}, nil, nil)
}

// Approve accepts the latest revision.
func (d *DesignService) Approve(ctx context.Context, designID string) error {
	return d.decide(ctx, designID, DesignApproved, "approved", []string{DesignProposed}, nil,
		func(design store.Design) string {
			return fmt.Sprintf("[legato design] Design %q was approved at revision %d. When the work it was for is done, run `legato design complete %s`.",
				design.Name, design.LatestRevision, designFlags(design))
		})
}

// Reject turns the design down.
func (d *DesignService) Reject(ctx context.Context, designID string) error {
	return d.decide(ctx, designID, DesignRejected, "rejected", []string{DesignProposed, DesignChangesRequested}, nil,
		func(design store.Design) string {
			return fmt.Sprintf("[legato design] Design %q was rejected. Do not build on it unless it is reopened and approved.", design.Name)
		})
}

// Reopen puts a rejected design back to proposed.
func (d *DesignService) Reopen(ctx context.Context, designID string) error {
	return d.decide(ctx, designID, DesignProposed, "reopened", []string{DesignRejected}, nil, nil)
}

// Complete marks an approved design done; completing it again changes
// nothing.
func (d *DesignService) Complete(ctx context.Context, designID string) (*store.Design, error) {
	design, err := d.store.GetDesign(ctx, designID)
	if err != nil {
		return nil, err
	}
	if design.Status != DesignCompleted {
		if err := d.decide(ctx, designID, DesignCompleted, "completed", []string{DesignApproved}, nil, nil); err != nil {
			return nil, err
		}
	}
	return d.store.GetDesign(ctx, designID)
}

// Withdraw removes a design that was not approved. Its kept files go at the
// next sweep.
func (d *DesignService) Withdraw(ctx context.Context, designID string) error {
	design, err := d.store.GetDesign(ctx, designID)
	if err != nil {
		return err
	}
	if design.Status == DesignApproved || design.Status == DesignCompleted {
		return fmt.Errorf("an %s design cannot be withdrawn", design.Status)
	}
	if err := d.store.DeleteDesign(ctx, designID); err != nil {
		return err
	}
	d.publish(*design, "", "withdrawn")
	return nil
}

// SweepFiles removes the kept files no revision names any more.
func (d *DesignService) SweepFiles(ctx context.Context) error {
	named, err := d.store.ListDesignFileHashes(ctx)
	if err != nil {
		return err
	}
	return d.files.Sweep(named)
}

// DesignFeedback is what the agent reads after changes were asked for.
type DesignFeedback struct {
	DesignID string `json:"design_id"`
	TaskID   string `json:"task_id"`
	Name     string `json:"name"`
	Title    string `json:"title"`
	Status   string `json:"status"`
	Revision int    `json:"revision"`
	// Sections and Frames are the latest revision's, with the notes the
	// agent wrote, so it reads the comments beside what it said.
	Sections []DesignSectionSpec     `json:"sections,omitempty"`
	Frames   []DesignFeedbackFrame   `json:"frames"`
	Comments []DesignFeedbackComment `json:"comments"`
}

// DesignFeedbackFrame is a frame of the latest revision as the agent reads
// it: its section's ID, if any, and its note.
type DesignFeedbackFrame struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Section string `json:"section,omitempty"`
	Note    string `json:"note,omitempty"`
}

// DesignFeedbackComment is a comment as the agent reads it. Element is the
// frame's own report of what was under the pin, which its code could have
// made up: a hint, not a fact.
type DesignFeedbackComment struct {
	ID        string                 `json:"id"`
	Revision  int                    `json:"revision"`
	FrameID   string                 `json:"frame_id,omitempty"`
	FrameName string                 `json:"frame_name,omitempty"`
	X         *float64               `json:"x,omitempty"`
	Y         *float64               `json:"y,omitempty"`
	Viewport  *DesignFeedbackSize    `json:"viewport,omitempty"`
	Element   *DesignFeedbackElement `json:"element,omitempty"`
	Text      string                 `json:"text"`
	Submitted bool                   `json:"submitted"`
	CreatedAt string                 `json:"created_at"`
}

type DesignFeedbackSize struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

type DesignFeedbackElement struct {
	Selector string `json:"selector,omitempty"`
	Text     string `json:"text,omitempty"`
}

// Feedback is the design's open comments, for its agent: pins with their
// frame, position, element hint and text, and general comments.
func (d *DesignService) Feedback(ctx context.Context, designID string) (*DesignFeedback, error) {
	view, err := d.Design(ctx, designID, 0)
	if err != nil {
		return nil, err
	}
	names := map[string]string{}
	revisions := append([]store.DesignRevision{}, view.Revisions...)
	for _, rev := range revisions {
		m, err := decodeDesignManifest(rev.ManifestJSON)
		if err != nil {
			return nil, err
		}
		for _, f := range m.Frames {
			names[f.ID] = f.Name
		}
	}
	out := &DesignFeedback{DesignID: view.Design.ID, TaskID: view.Design.TaskID, Name: view.Design.Name, Title: view.Design.Title,
		Status: view.Design.Status, Revision: view.Design.LatestRevision, Sections: view.Sections,
		Frames: designFeedbackFrames(view), Comments: []DesignFeedbackComment{}}
	for _, c := range view.Comments {
		if c.ResolvedAt != nil {
			continue
		}
		item := DesignFeedbackComment{ID: c.ID, Revision: c.Revision, FrameID: c.FrameID, FrameName: names[c.FrameID], X: c.X, Y: c.Y,
			Text: c.Body, Submitted: c.SubmittedAt != nil, CreatedAt: c.CreatedAt}
		if c.ViewportW > 0 || c.ViewportH > 0 {
			item.Viewport = &DesignFeedbackSize{Width: c.ViewportW, Height: c.ViewportH}
		}
		if c.HintSelector != "" || c.HintText != "" {
			item.Element = &DesignFeedbackElement{Selector: c.HintSelector, Text: c.HintText}
		}
		out.Comments = append(out.Comments, item)
	}
	return out, nil
}

func designFeedbackFrames(view *DesignView) []DesignFeedbackFrame {
	sectionOf := map[string]string{}
	for _, s := range view.Sections {
		for _, id := range s.Frames {
			sectionOf[id] = s.ID
		}
	}
	frames := make([]DesignFeedbackFrame, 0, len(view.Frames))
	for _, f := range view.Frames {
		frames = append(frames, DesignFeedbackFrame{ID: f.ID, Name: f.Name, Section: sectionOf[f.ID], Note: f.Note})
	}
	return frames
}

func (d *DesignService) publish(design store.Design, revisionID, kind string) {
	if d.bus == nil {
		return
	}
	d.bus.Publish(events.Event{Type: events.EventDesignChanged, Payload: events.DesignChangedPayload{
		DesignID: design.ID, TaskID: design.TaskID, RevisionID: revisionID, Kind: kind}})
}

// OpenFile opens a revision's file by its path in the bundle, for the
// content origin. store.ErrNotFound for a revision or path it does not have.
func (d *DesignService) OpenFile(ctx context.Context, revisionID, filePath string) (*store.DesignFile, *os.File, error) {
	file, err := d.store.GetDesignFile(ctx, revisionID, filePath)
	if err != nil {
		return nil, nil, err
	}
	f, err := d.files.Open(file.SHA256)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, store.ErrNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	return file, f, nil
}
