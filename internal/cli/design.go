package cli

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/cpave3/legato/internal/engine/ipc"
	"github.com/cpave3/legato/internal/service"
)

// DesignSubmit stores a bundle as a design's next revision and tells every
// running Legato.
func DesignSubmit(svc *service.DesignService, in service.DesignSubmitInput, jsonMode bool, w io.Writer) error {
	view, err := svc.Submit(context.Background(), in)
	if err != nil {
		return err
	}
	broadcastDesignChanged(view.Design.ID, view.Design.TaskID, view.Revision.ID, "submitted")
	if jsonMode {
		return writeJSON(w, view)
	}
	_, err = fmt.Fprintf(w, "Design %q (%s) is at revision %d, %s: %d frames.\n", view.Design.Name, view.Design.ID, view.Design.LatestRevision, view.Design.Status, len(view.Frames))
	return err
}

// DesignShow writes a design at a revision (0 for its latest).
func DesignShow(svc *service.DesignService, designID string, revision int, jsonMode bool, w io.Writer) error {
	view, err := svc.Design(context.Background(), designID, revision)
	if err != nil {
		return err
	}
	if jsonMode {
		return writeJSON(w, view)
	}
	fmt.Fprintf(w, "%s — %s\nDesign %s, revision %d of %d, %s\n", view.Design.Name, view.Design.Title, view.Design.ID, view.Revision.Revision, view.Design.LatestRevision, view.Design.Status)
	writeDesignFrames(w, view)
	open := 0
	for _, c := range view.Comments {
		if c.ResolvedAt == nil {
			open++
		}
	}
	_, err = fmt.Fprintf(w, "%d open comments\n", open)
	return err
}

// writeDesignFrames writes the frames, under their sections when the design
// has any, with the notes the agent wrote indented beneath.
func writeDesignFrames(w io.Writer, view *service.DesignView) {
	byID := make(map[string]service.DesignFrame, len(view.Frames))
	for _, f := range view.Frames {
		byID[f.ID] = f
	}
	frame := func(f service.DesignFrame) {
		fmt.Fprintf(w, "  frame %s: %s (%dx%d) %s\n", f.ID, f.Name, f.Width, f.Height, f.Entry)
		writeIndented(w, "    ", f.Note)
	}
	grouped := map[string]bool{}
	for _, s := range view.Sections {
		fmt.Fprintf(w, "section %s: %s\n", s.ID, s.Title)
		writeIndented(w, "  ", s.Note)
		for _, id := range s.Frames {
			grouped[id] = true
			frame(byID[id])
		}
	}
	header := len(view.Sections) > 0
	for _, f := range view.Frames {
		if grouped[f.ID] {
			continue
		}
		if header {
			fmt.Fprintln(w, "in no section:")
			header = false
		}
		frame(f)
	}
}

func writeIndented(w io.Writer, indent, text string) {
	if text == "" {
		return
	}
	fmt.Fprintf(w, "%s%s\n", indent, strings.ReplaceAll(text, "\n", "\n"+indent))
}

// DesignFeedback writes the open pins and comments for the design's agent.
func DesignFeedback(svc *service.DesignService, designID string, jsonMode bool, w io.Writer) error {
	feedback, err := svc.Feedback(context.Background(), designID)
	if err != nil {
		return err
	}
	if jsonMode {
		return writeJSON(w, feedback)
	}
	fmt.Fprintf(w, "Design %q, revision %d, %s: %d open comments.\n", feedback.Name, feedback.Revision, feedback.Status, len(feedback.Comments))
	for _, c := range feedback.Comments {
		where := "general"
		if c.FrameID != "" {
			where = fmt.Sprintf("frame %s at (%.3f, %.3f)", c.FrameID, *c.X, *c.Y)
			if c.Element != nil {
				where += fmt.Sprintf(", near %q %q", c.Element.Selector, c.Element.Text)
			}
		}
		fmt.Fprintf(w, "- [%s, from revision %d] %s\n  %s\n", c.ID, c.Revision, where, strings.ReplaceAll(c.Text, "\n", "\n  "))
	}
	return nil
}

// DesignStatus writes where a design stands.
func DesignStatus(svc *service.DesignService, designID string, w io.Writer) error {
	view, err := svc.Design(context.Background(), designID, 0)
	if err != nil {
		return err
	}
	return writeJSON(w, map[string]any{"design_id": view.Design.ID, "name": view.Design.Name, "status": view.Design.Status,
		"revision": view.Design.LatestRevision, "completed_at": view.Design.CompletedAt})
}

// DesignList writes a task's designs.
func DesignList(svc *service.DesignService, taskID string, jsonMode bool, w io.Writer) error {
	items, err := svc.TaskDesigns(context.Background(), taskID)
	if err != nil {
		return err
	}
	if jsonMode {
		return writeJSON(w, items)
	}
	if len(items) == 0 {
		_, err := fmt.Fprintln(w, "No designs.")
		return err
	}
	for _, item := range items {
		fmt.Fprintf(w, "%s\t%s\trevision %d\t%s\t%d open comments\n", item.Name, item.Title, item.Revision, item.Status, item.OpenComments)
	}
	return nil
}

// DesignComplete marks an approved design done.
func DesignComplete(svc *service.DesignService, designID string, w io.Writer) error {
	design, err := svc.Complete(context.Background(), designID)
	if err != nil {
		return err
	}
	broadcastDesignChanged(design.ID, design.TaskID, "", "completed")
	return writeJSON(w, map[string]any{"design_id": design.ID, "status": design.Status})
}

// DesignWithdraw removes a design that was not approved.
func DesignWithdraw(svc *service.DesignService, designID, taskID string) error {
	if err := svc.Withdraw(context.Background(), designID); err != nil {
		return err
	}
	broadcastDesignChanged(designID, taskID, "", "withdrawn")
	return nil
}

func broadcastDesignChanged(designID, taskID, revisionID, kind string) {
	ipc.Broadcast(ipc.Message{Type: "design_changed", DesignID: designID, TaskID: taskID, RevisionID: revisionID, Kind: kind})
}
