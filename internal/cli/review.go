package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/cpave3/legato/internal/engine/ipc"
	"github.com/cpave3/legato/internal/service"
)

// ReviewChapter creates an authored review chapter and notifies running instances.
func ReviewChapter(svc *service.ReviewService, tourID string, args service.ChapterArgs) (string, error) {
	stepID, err := svc.CreateChapter(context.Background(), tourID, args)
	if err != nil {
		return "", err
	}
	broadcastReviewChanged(tourID, stepID, "chapter")
	return stepID, nil
}

// ReviewChapterEdit replaces chapter metadata and notifies running instances.
func ReviewChapterEdit(svc *service.ReviewService, tourID, stepPrefix string, args service.ChapterEditArgs) (string, error) {
	id, err := svc.EditChapter(context.Background(), tourID, stepPrefix, args)
	if err != nil {
		return "", err
	}
	broadcastReviewChanged(tourID, id, "chapter_edited")
	return id, nil
}

// ReviewChapterRemove deletes an authored chapter and notifies running instances.
func ReviewChapterRemove(svc *service.ReviewService, tourID, stepPrefix string) (string, error) {
	id, err := svc.RemoveChapter(context.Background(), tourID, stepPrefix)
	if err != nil {
		return "", err
	}
	broadcastReviewChanged(tourID, id, "chapter_removed")
	return id, nil
}

// ReviewAnnotate records an agent annotation and notifies running instances.
// Returns the annotated/created step ID.
func ReviewAnnotate(svc *service.ReviewService, tourID string, args service.AnnotateArgs) (string, error) {
	stepID, err := svc.Annotate(context.Background(), tourID, args)
	if err != nil {
		return "", err
	}
	broadcastReviewChanged(tourID, stepID, "annotated")
	return stepID, nil
}

// ReviewAnnotationEdit replaces a durable annotation and notifies running instances.
func ReviewAnnotationEdit(svc *service.ReviewService, tourID, prefix string, args service.AnnotationEditArgs) (string, error) {
	id, err := svc.EditAnnotation(context.Background(), tourID, prefix, args)
	if err != nil {
		return "", err
	}
	broadcastReviewChanged(tourID, id, "annotation_edited")
	return id, nil
}

// ReviewAnnotationRemove deletes a durable annotation and notifies running instances.
func ReviewAnnotationRemove(svc *service.ReviewService, tourID, prefix string) (string, error) {
	id, err := svc.RemoveAnnotation(context.Background(), tourID, prefix)
	if err != nil {
		return "", err
	}
	broadcastReviewChanged(tourID, id, "annotation_removed")
	return id, nil
}

// ReviewAnswer records an agent's reply to a reviewer question.
func ReviewAnswer(svc *service.ReviewService, tourID, stepPrefix, text, imageDir string) error {
	if err := svc.AnswerFrom(context.Background(), tourID, stepPrefix, text, imageDir); err != nil {
		return err
	}
	broadcastReviewChanged(tourID, stepPrefix, "answer")
	return nil
}

// ReviewBriefAnswer records an agent's answer to a question about a review
// brief item (legato review answer bi-…): it needs no review tour.
func ReviewBriefAnswer(svc *service.ReviewService, itemID, text string) error {
	if err := svc.AnswerBriefItem(context.Background(), itemID, text); err != nil {
		return err
	}
	broadcastReviewChanged("", itemID, "brief_answer")
	return nil
}

// ReviewDiscard removes a stale review packet and notifies running instances.
func ReviewDiscard(svc *service.ReviewService, tourID string) error {
	if err := svc.Delete(context.Background(), tourID); err != nil {
		return err
	}
	broadcastReviewChanged(tourID, "", "deleted")
	return nil
}

// ReviewRestart replaces a stale packet while retaining its capture boundary.
func ReviewRestart(svc *service.ReviewService, tourID, feedback string) error {
	if err := svc.RestartWithFeedback(context.Background(), tourID, feedback); err != nil {
		return err
	}
	broadcastReviewChanged(tourID, "", "restarted")
	return nil
}

// ReviewReady marks the tour ready for human review.
func ReviewReady(svc *service.ReviewService, tourID, summary string) error {
	if err := svc.Ready(context.Background(), tourID, summary); err != nil {
		return err
	}
	broadcastReviewChanged(tourID, "", "ready")
	return nil
}

// ReviewSync imports worktree commits into the tour.
func ReviewSync(svc *service.ReviewService, tourID string) error {
	if err := svc.Sync(context.Background(), tourID); err != nil {
		return err
	}
	broadcastReviewChanged(tourID, "", "synced")
	return nil
}

// ReviewChapters writes the ordered chapter index as JSON.
func ReviewChapters(svc *service.ReviewService, tourID string, w io.Writer) error {
	view, err := svc.Chapters(context.Background(), tourID)
	if err != nil {
		return err
	}
	return writeJSON(w, view)
}

// ReviewChapterShow writes one chapter and its selected structured diff as JSON.
func ReviewChapterShow(svc *service.ReviewService, tourID, stepPrefix string, w io.Writer) error {
	view, err := svc.Chapter(context.Background(), tourID, stepPrefix)
	if err != nil {
		return err
	}
	return writeJSON(w, view)
}

// ReviewShow writes the tour to w — human-readable by default, JSON with
// asJSON.
func ReviewShow(svc *service.ReviewService, tourID string, asJSON bool, w io.Writer) error {
	view, err := svc.Tour(context.Background(), tourID)
	if err != nil {
		return err
	}
	if asJSON {
		return writeJSON(w, view)
	}

	fmt.Fprintf(w, "Review tour for %s — %s\n", view.Tour.TaskID, view.Tour.Status)
	if view.Tour.Summary != "" {
		fmt.Fprintf(w, "Summary: %s\n", view.Tour.Summary)
	}
	fmt.Fprintln(w)
	for i, s := range view.Steps {
		mark := "[ ]"
		if s.ReviewedAt != nil {
			mark = "[x]"
		}
		flags := ""
		if s.Risk != "" {
			flags += " !" + s.Risk
		}
		if s.OrphanedAt != nil {
			flags += " (orphaned)"
		}
		fmt.Fprintf(w, "%s %d. %s — %s%s\n", mark, i+1, s.ID, s.Title, flags)
		if s.Narration != "" {
			fmt.Fprintf(w, "      %s\n", strings.ReplaceAll(s.Narration, "\n", "\n      "))
		}
	}
	return nil
}

func writeJSON(w io.Writer, value any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(value)
}

func broadcastReviewChanged(tourID, stepID, kind string) {
	ipc.Broadcast(ipc.Message{Type: "review_changed", TourID: tourID, StepID: stepID, Kind: kind})
}
