package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/cli"
	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// designFileRoot is where the files of design revisions are kept.
func designFileRoot(cfg *config.Config) string {
	return filepath.Join(config.ResolveDataDir(cfg), "design-files")
}

func newDesignService(cfg *config.Config, db *store.Store, bus *events.Bus) *service.DesignService {
	return service.NewDesignService(db, service.NewDesignFileStore(designFileRoot(cfg)), bus)
}

var designVerbs = []string{"submit", "show", "feedback", "status", "list", "complete", "withdraw"}

// designArgs are a design command's positionals and flags: --task, --name,
// --revision and --json.
type designArgs struct {
	positional []string
	task, name string
	revision   int
	json       bool
}

func parseDesignArgs(args []string) (designArgs, error) {
	var out designArgs
	seen := map[string]bool{}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !strings.HasPrefix(arg, "--") {
			out.positional = append(out.positional, arg)
			continue
		}
		name, value, hasValue := strings.Cut(strings.TrimPrefix(arg, "--"), "=")
		if seen[name] {
			return out, fmt.Errorf("flag --%s may only be given once", name)
		}
		seen[name] = true
		if name == "json" {
			if hasValue {
				return out, fmt.Errorf("--json takes no value")
			}
			out.json = true
			continue
		}
		if name != "task" && name != "name" && name != "revision" {
			return out, fmt.Errorf("unknown flag --%s", name)
		}
		if !hasValue {
			if i+1 >= len(args) {
				return out, fmt.Errorf("missing value for --%s", name)
			}
			value = args[i+1]
			i++
		}
		switch name {
		case "task":
			out.task = value
		case "name":
			out.name = value
		case "revision":
			n, err := strconv.Atoi(value)
			if err != nil || n < 1 {
				return out, fmt.Errorf("--revision must be a revision number")
			}
			out.revision = n
		}
	}
	return out, nil
}

func runDesignCmd(args []string) int {
	usage := "usage: legato design [" + strings.Join(designVerbs, "|") + "] ..."
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, usage)
		return exitUsage
	}
	verb := args[0]
	parsed, err := parseDesignArgs(args[1:])
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return exitUsage
	}
	agentTaskID := os.Getenv("LEGATO_TASK_ID")
	taskID := parsed.task
	if taskID == "" {
		taskID = agentTaskID
	}
	if taskID == "" {
		fmt.Fprintln(os.Stderr, "error: no task — pass --task <id> or run inside a legato agent session (LEGATO_TASK_ID)")
		return exitUsage
	}
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "config: %v\n", err)
		return exitInternal
	}
	db, err := openStore(cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "database: %v\n", err)
		return exitInternal
	}
	defer db.Close()
	svc := newDesignService(cfg, db, nil)
	ctx := context.Background()
	fail := func(err error) int {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		if errors.Is(err, store.ErrNotFound) {
			return exitNotFound
		}
		if errors.Is(err, service.ErrDesignBundle) {
			return exitUsage
		}
		return exitInternal
	}
	noPositionals := func() bool {
		if len(parsed.positional) != 0 {
			fmt.Fprintf(os.Stderr, "usage: legato design %s [--task <id>] [--name <name>] [--json]\n", verb)
			return false
		}
		return true
	}
	forRead := func() (*store.Design, error) {
		d, err := svc.ResolveForRead(ctx, taskID, parsed.name)
		if errors.Is(err, store.ErrNotFound) {
			return nil, fmt.Errorf("%w: task %s has no design%s", store.ErrNotFound, taskID, designNamed(parsed.name))
		}
		return d, err
	}
	forChange := func() (*store.Design, error) {
		d, err := svc.ResolveForChange(ctx, taskID, parsed.name)
		if errors.Is(err, store.ErrNotFound) {
			return nil, fmt.Errorf("%w: task %s has no design%s", store.ErrNotFound, taskID, designNamed(parsed.name))
		}
		return d, err
	}
	switch verb {
	case "submit":
		if len(parsed.positional) != 1 {
			fmt.Fprintln(os.Stderr, "usage: legato design submit <bundle-dir> [--task <id>] [--name <name>] [--json]")
			return exitUsage
		}
		in := service.DesignSubmitInput{TaskID: taskID, Name: parsed.name, BundleDir: parsed.positional[0]}
		in.AuthorTaskID, in.AuthorSlot = designAuthor(ctx, db, agentTaskID)
		if err := cli.DesignSubmit(svc, in, parsed.json, os.Stdout); err != nil {
			return fail(err)
		}
	case "show", "feedback", "status":
		if !noPositionals() {
			return exitUsage
		}
		design, err := forRead()
		if err != nil {
			return fail(err)
		}
		switch verb {
		case "show":
			err = cli.DesignShow(svc, design.ID, parsed.revision, parsed.json, os.Stdout)
		case "feedback":
			err = cli.DesignFeedback(svc, design.ID, parsed.json, os.Stdout)
		default:
			err = cli.DesignStatus(svc, design.ID, os.Stdout)
		}
		if err != nil {
			return fail(err)
		}
	case "list":
		if !noPositionals() {
			return exitUsage
		}
		if err := cli.DesignList(svc, taskID, parsed.json, os.Stdout); err != nil {
			return fail(err)
		}
	case "complete", "withdraw":
		if !noPositionals() {
			return exitUsage
		}
		design, err := forChange()
		if err != nil {
			return fail(err)
		}
		if verb == "complete" {
			err = cli.DesignComplete(svc, design.ID, os.Stdout)
		} else {
			err = cli.DesignWithdraw(svc, design.ID, design.TaskID)
		}
		if err != nil {
			return fail(err)
		}
	default:
		fmt.Fprintln(os.Stderr, usage)
		return exitUsage
	}
	return 0
}

func designNamed(name string) string {
	if name == "" {
		return ""
	}
	return " named " + name
}

// designAuthor is the agent a submission comes from: the session's task and
// slot, from its execution when the host knows it. Outside a session there
// is none, and decisions go to the task's main agent.
func designAuthor(ctx context.Context, db *store.Store, agentTaskID string) (string, string) {
	if executionID := strings.TrimSpace(os.Getenv("LEGATO_EXECUTION_ID")); executionID != "" {
		if taskID, slot, err := db.ExecutionSlot(ctx, executionID); err == nil {
			if slot == store.SlotMain {
				slot = ""
			}
			return taskID, slot
		}
	}
	return agentTaskID, ""
}
