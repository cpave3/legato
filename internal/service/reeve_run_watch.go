package service

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

const watchWorkflow = "workflow"

func WatchRun(ctx context.Context, db *store.Store, w store.RunWatch) error {
	switch w.Event {
	case "completion":
		if w.Path != "" {
			return fmt.Errorf("completion takes a run alone")
		}
	case "step_finished":
		if w.Path == "" {
			return fmt.Errorf("give the full step path")
		}
	case "review_failure":
	default:
		return fmt.Errorf("choose completion, step_finished or review_failure")
	}
	if len(w.Path) > 1024 || strings.ContainsAny(w.Path, "\r\n") {
		return fmt.Errorf("invalid step path")
	}
	_, seen, done, err := runNews(ctx, db, w, time.Time{})
	if err != nil {
		return err
	}
	if done {
		return fmt.Errorf("run already ended, read workflow_run")
	}
	w.Seen = seen
	return db.AddRunWatch(ctx, w)
}

// A full path is authoritative. Without one, recognize review
// executors and review steps by word, excluding names like preview.
var reviewStep = regexp.MustCompile(`(?i)(^|[._/-])review(er|s)?([._/-]|$)`)

func runNews(ctx context.Context, db *store.Store, w store.RunWatch, at time.Time) ([]string, string, bool, error) {
	r, attempts, err := db.RunWatchState(ctx, w)
	if err != nil {
		return nil, "", false, err
	}
	done := r.Status == "succeeded" || r.Status == "failed" || r.Status == "cancelled" || r.Status == "stopped"
	seen := map[string]bool{}
	if w.Seen != "" {
		if err := json.Unmarshal([]byte(w.Seen), &seen); err != nil {
			return nil, "", false, err
		}
	}
	var bodies []string
	add := func(status string, a store.WorkflowStepAttempt, reason string) {
		detail := fmt.Sprintf("%s %s · /workflows/runs/%s · path %s · attempt %d %s", w.Event, status, url.PathEscape(r.ID), a.Path, a.AttemptNumber, a.ID)
		if reason != "" {
			detail += " · " + clipRunes(oneLine(RedactReeveText(reason)), 200)
		}
		body, _ := json.Marshal(WatchEvent{Kind: watchWorkflow, TaskID: r.ID, At: at, Detail: detail})
		bodies = append(bodies, string(body))
	}
	if w.Event == "completion" && done {
		last := store.WorkflowStepAttempt{Path: r.CurrentStepID}
		for _, a := range attempts {
			if r.CurrentStepID == "" || a.Path == r.CurrentStepID {
				last = a
			}
		}
		add(r.Status, last, r.Error)
	} else {
		for _, a := range attempts {
			if w.Event == "review_failure" && (a.Status != "failed" || w.Path == "" && !reviewStep.MatchString(a.ExecutorType) && !reviewStep.MatchString(a.StepID)) {
				continue
			}
			if !seen[a.ID] {
				seen[a.ID] = true
				add(a.Status, a, a.Error)
			}
		}
	}
	raw, _ := json.Marshal(seen)
	return bodies, string(raw), done, nil
}

func (w *ReeveWatcher) checkRuns(ctx context.Context) {
	subs, err := w.opts.Store.RunWatches(ctx)
	if err != nil {
		log.Printf("reeve: listing workflow watches: %v", err)
		return
	}
	for _, sub := range subs {
		bodies, seen, done, err := runNews(ctx, w.opts.Store, sub, w.opts.Now())
		if err == nil && (done || seen != sub.Seen) {
			err = w.opts.Store.AdvanceRunWatch(ctx, sub, seen, done, bodies)
		}
		if err != nil {
			log.Printf("reeve: checking workflow watch %d: %v", sub.ID, err)
		}
	}
}
