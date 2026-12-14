package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/cpave3/legato/internal/service"
)

// runReviewPassListContract is `legato review-pass list`: every review loop
// Ship looks after, as the Shipping page and GET /api/shipping list them
// (LEG-706). It reads the loop records, so it needs no running Legato.
func runReviewPassListContract(args []string) int {
	const command = "review-pass.list"
	parsed, parseErr := parseCommandArgs(args, commandFlagSpecs("review-pass", "list"))
	jsonMode := parsed.Present["json"]
	if parseErr != nil {
		return renderCommandError(command, parseErr, jsonMode)
	}
	cfg, db, code := openCommandStoreWithConfig(command, jsonMode)
	if db == nil {
		return code
	}
	defer db.Close()
	engine := service.NewReviewPassService(db, service.ReviewPassOptions{Config: reviewPassConfig(cfg)})
	caller := service.NewReviewRunCaller(engine, service.ReviewRunOptions{ReeveWakes: cfg.Reeve.Watch.Wake})
	// A command hears no sweep of the state engine: what it says is last known.
	caller.SetWork(service.NewWorkEngine(db, service.WorkEngineOptions{}))
	view, err := caller.Shipping(context.Background())
	if err != nil {
		return renderCommandError(command, &commandError{Code: "review_loops_unreadable", Message: err.Error(), Exit: exitInternal}, jsonMode)
	}
	return writeCommandSuccess(command, view, shippingText(view), jsonMode)
}

// workSuffix is the state of a loop's work item, and that it is last known.
func workSuffix(loop service.ShippingLoop) string {
	switch {
	case loop.Untied:
		return ", not tied to any work"
	case loop.Work == nil:
		return ""
	}
	words := ", " + strings.ToLower(loop.Work.StateWords())
	if loop.Work.LastKnown() {
		words += " (last known)"
	}
	return words
}

// shippingText is one line per loop: its phase, its pull requests, its
// review preset, its task and its ID.
func shippingText(view service.ShippingView) string {
	if len(view.Loops) == 0 {
		return "No review loops."
	}
	var b strings.Builder
	for _, loop := range view.Loops {
		numbers := make([]string, 0, len(loop.Layers))
		for _, layer := range loop.Layers {
			numbers = append(numbers, fmt.Sprintf("#%d", layer.Number))
		}
		phase := loop.Phase
		if loop.Outcome != "" && phase == service.ShippingEnded {
			phase += " (" + loop.Outcome + ")"
		}
		phase += workSuffix(loop)
		task := ""
		if loop.Task != nil {
			task = loop.Task.ID
		}
		fmt.Fprintf(&b, "%-28s %s%s  %s  %s  %s\n", phase, loop.Repo, strings.Join(numbers, ","), loop.Preset, task, loop.LoopID)
	}
	return b.String()
}
