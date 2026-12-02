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

func newDesignService(cfg *config.Config, db *store.Store, bus *events.Bus) *service.DesignService {
	return service.NewDesignService(db, service.NewDesignFileStore(filepath.Join(config.ResolveDataDir(cfg), "design-files")), bus)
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
	cmd := designCommand{ctx: context.Background(), db: db, svc: newDesignService(cfg, db, nil), verb: verb, args: parsed, taskID: taskID}
	switch verb {
	case "submit":
		return cmd.submit(agentTaskID)
	case "show", "feedback", "status":
		return cmd.read()
	case "list":
		return cmd.list()
	case "complete", "withdraw":
		return cmd.change()
	}
	fmt.Fprintln(os.Stderr, usage)
	return exitUsage
}

// designCommand is one design verb, its task and flags resolved.
type designCommand struct {
	ctx    context.Context
	db     *store.Store
	svc    *service.DesignService
	verb   string
	args   designArgs
	taskID string
}

func (c designCommand) fail(err error) int {
	fmt.Fprintf(os.Stderr, "error: %v\n", err)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return exitNotFound
	case errors.Is(err, service.ErrDesignBundle):
		return exitUsage
	}
	return exitInternal
}

// noPositionals refuses positionals, which only submit takes.
func (c designCommand) noPositionals() bool {
	if len(c.args.positional) == 0 {
		return true
	}
	fmt.Fprintf(os.Stderr, "usage: legato design %s [--task <id>] [--name <name>] [--json]\n", c.verb)
	return false
}

// resolve finds the design a command names, saying which task had none.
func (c designCommand) resolve(find func(context.Context, string, string) (*store.Design, error)) (*store.Design, error) {
	d, err := find(c.ctx, c.taskID, c.args.name)
	if errors.Is(err, store.ErrNotFound) {
		return nil, fmt.Errorf("%w: task %s has no design%s", store.ErrNotFound, c.taskID, designNamed(c.args.name))
	}
	return d, err
}

func (c designCommand) submit(agentTaskID string) int {
	if len(c.args.positional) != 1 {
		fmt.Fprintln(os.Stderr, "usage: legato design submit <bundle-dir> [--task <id>] [--name <name>] [--json]")
		return exitUsage
	}
	in := service.DesignSubmitInput{TaskID: c.taskID, Name: c.args.name, BundleDir: c.args.positional[0]}
	in.AuthorTaskID, in.AuthorSlot = designAuthor(c.ctx, c.db, agentTaskID)
	if err := cli.DesignSubmit(c.svc, in, c.args.json, os.Stdout); err != nil {
		return c.fail(err)
	}
	return 0
}

func (c designCommand) read() int {
	if !c.noPositionals() {
		return exitUsage
	}
	design, err := c.resolve(c.svc.ResolveForRead)
	if err != nil {
		return c.fail(err)
	}
	switch c.verb {
	case "show":
		err = cli.DesignShow(c.svc, design.ID, c.args.revision, c.args.json, os.Stdout)
	case "feedback":
		err = cli.DesignFeedback(c.svc, design.ID, c.args.json, os.Stdout)
	default:
		err = cli.DesignStatus(c.svc, design.ID, os.Stdout)
	}
	if err != nil {
		return c.fail(err)
	}
	return 0
}

func (c designCommand) list() int {
	if !c.noPositionals() {
		return exitUsage
	}
	if err := cli.DesignList(c.svc, c.taskID, c.args.json, os.Stdout); err != nil {
		return c.fail(err)
	}
	return 0
}

func (c designCommand) change() int {
	if !c.noPositionals() {
		return exitUsage
	}
	design, err := c.resolve(c.svc.ResolveForChange)
	if err != nil {
		return c.fail(err)
	}
	if c.verb == "complete" {
		err = cli.DesignComplete(c.svc, design.ID, os.Stdout)
	} else {
		err = cli.DesignWithdraw(c.svc, design.ID, design.TaskID)
	}
	if err != nil {
		return c.fail(err)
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
