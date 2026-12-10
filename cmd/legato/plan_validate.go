package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/planvalidate"
	"github.com/cpave3/legato/internal/service"
)

// runPlanValidate is `legato plan validate <markdown-file> [--task <id>]`:
// the visuals, the image files and the design blocks of a plan's Markdown,
// each error at its line. Only a design block needs the task and the store
// (LEG-1051); a plan without one validates with no configuration at all.
func runPlanValidate(args []string) int {
	var path, taskID string
	for i := 0; i < len(args); i++ {
		switch arg := args[i]; {
		case arg == "--task" && i+1 < len(args):
			taskID = args[i+1]
			i++
		case strings.HasPrefix(arg, "--task="):
			taskID = strings.TrimPrefix(arg, "--task=")
		case path == "" && !strings.HasPrefix(arg, "-"):
			path = arg
		default:
			path = ""
			i = len(args)
		}
	}
	if path == "" {
		fmt.Fprintln(os.Stderr, "usage: legato plan validate <markdown-file> [--task <task-id>]")
		return exitUsage
	}
	if taskID == "" {
		taskID = os.Getenv("LEGATO_TASK_ID")
	}
	markdown, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: read plan Markdown: %v\n", err)
		return exitUsage
	}
	if strings.TrimSpace(string(markdown)) == "" {
		fmt.Fprintln(os.Stderr, "error: plan Markdown must not be empty")
		return exitUsage
	}
	diagnostics, err := planvalidate.Validate(markdown, planvalidate.Options{})
	if err != nil {
		var dependency *planvalidate.DependencyError
		if errors.As(err, &dependency) {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return exitDependency
		}
		fmt.Fprintf(os.Stderr, "error: validate plan Markdown: %v\n", err)
		return exitInternal
	}
	// The image files the plan names are files of its bundle, which is
	// the folder the Markdown is in.
	diagnostics = append(diagnostics, service.PlanImageProblems(markdown, filepath.Dir(path))...)
	designProblems, code := planDesignProblems(markdown, taskID)
	if code != 0 {
		return code
	}
	diagnostics = append(diagnostics, designProblems...)
	if len(diagnostics) != 0 {
		for _, diagnostic := range diagnostics {
			fmt.Fprintf(os.Stderr, "error: %s\n", planvalidate.FormatDiagnostic(path, diagnostic))
		}
		return exitUsage
	}
	// Wireframe blocks still render, so old plans show; a new screen is a
	// design, embedded with a design block.
	blocks, _ := planvalidate.Extract(markdown)
	for _, block := range blocks {
		if block.Kind == planvalidate.Wireframe {
			fmt.Fprintf(os.Stderr, "warning: %s\n", planvalidate.FormatDiagnostic(path, planvalidate.Diagnostic{
				Kind: block.Kind, Index: block.Index, Line: block.Line - 1,
				Message: "prefer a design for a screen: submit one with legato design submit and embed it with a design block; wireframe blocks still render",
			}))
		}
	}
	fmt.Fprintln(os.Stdout, "Plan is valid.")
	return 0
}

// planDesignProblems checks a plan's design blocks against its task's
// designs, opening the store only when there is a block to check.
func planDesignProblems(markdown []byte, taskID string) ([]planvalidate.Diagnostic, int) {
	embeds, problems := planvalidate.DesignEmbeds(markdown)
	if len(embeds) == 0 {
		return problems, 0
	}
	if taskID == "" {
		for _, embed := range embeds {
			problems = append(problems, planvalidate.Diagnostic{Kind: planvalidate.Design, Index: embed.Index, Line: embed.Line,
				Message: "no task to check the design against: pass --task <task-id>, or run inside a Legato agent session"})
		}
		return problems, 0
	}
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "config: %v\n", err)
		return nil, 1
	}
	db, err := openStore(cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "database: %v\n", err)
		return nil, 1
	}
	defer db.Close()
	if _, err := db.GetTask(context.Background(), taskID); err != nil {
		fmt.Fprintf(os.Stderr, "error: task %s: %v\n", taskID, err)
		return nil, exitUsage
	}
	found, err := service.PlanDesignProblems(context.Background(), db, taskID, markdown)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: check the plan's designs: %v\n", err)
		return nil, exitInternal
	}
	// DesignEmbeds' own problems are among those PlanDesignProblems finds.
	return found, 0
}
