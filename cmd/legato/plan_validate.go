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
	path, taskID := planValidateArgs(args)
	if path == "" {
		fmt.Fprintln(os.Stderr, "usage: legato plan validate <markdown-file> [--task <task-id>]")
		return exitUsage
	}
	markdown, code := readPlanMarkdown(path)
	if code != 0 {
		return code
	}
	diagnostics, code := planVisualProblems(markdown)
	if code != 0 {
		return code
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
	warnWireframes(path, markdown)
	fmt.Fprintln(os.Stdout, "Plan is valid.")
	return 0
}

// planValidateArgs reads the Markdown file and --task (else
// LEGATO_TASK_ID); an argument it does not know leaves the path empty.
func planValidateArgs(args []string) (path, taskID string) {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--task" && i+1 < len(args):
			i++
			taskID = args[i]
		case strings.HasPrefix(arg, "--task="):
			taskID = strings.TrimPrefix(arg, "--task=")
		case path == "" && !strings.HasPrefix(arg, "-"):
			path = arg
		default:
			return "", ""
		}
	}
	if taskID == "" {
		taskID = os.Getenv("LEGATO_TASK_ID")
	}
	return path, taskID
}

func readPlanMarkdown(path string) ([]byte, int) {
	markdown, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: read plan Markdown: %v\n", err)
		return nil, exitUsage
	}
	if strings.TrimSpace(string(markdown)) == "" {
		fmt.Fprintln(os.Stderr, "error: plan Markdown must not be empty")
		return nil, exitUsage
	}
	return markdown, 0
}

// planVisualProblems checks the Mermaid and Wiremark blocks with Node.
func planVisualProblems(markdown []byte) ([]planvalidate.Diagnostic, int) {
	diagnostics, err := planvalidate.Validate(markdown, planvalidate.Options{})
	if err == nil {
		return diagnostics, 0
	}
	var dependency *planvalidate.DependencyError
	if errors.As(err, &dependency) {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return nil, exitDependency
	}
	fmt.Fprintf(os.Stderr, "error: validate plan Markdown: %v\n", err)
	return nil, exitInternal
}

// warnWireframes warns on each wireframe block: they still render, so old
// plans show, but a new screen is a design, embedded with a design block.
func warnWireframes(path string, markdown []byte) {
	blocks, _ := planvalidate.Extract(markdown)
	for _, block := range blocks {
		if block.Kind != planvalidate.Wireframe {
			continue
		}
		fmt.Fprintf(os.Stderr, "warning: %s\n", planvalidate.FormatDiagnostic(path, planvalidate.Diagnostic{
			Kind: block.Kind, Index: block.Index, Line: block.Line - 1,
			Message: "prefer a design for a screen: submit one with legato design submit and embed it with a design block; wireframe blocks still render",
		}))
	}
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
