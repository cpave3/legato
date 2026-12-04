package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// runCloneHookCmd runs a job clone's hook again for the operator, or shows
// how it last ran (--show) or what it printed (--log). The hook runs on the
// host, outside any sandbox, so an agent session never runs it: the agent
// asks the operator.
func runCloneHookCmd(args []string) int {
	const command = "clone.hook"
	parsed, parseErr := parseCommandArgs(args, commandFlagSpecs("clone", "hook"))
	jsonMode := parsed.Present["json"]
	if parseErr != nil {
		return renderCommandError(command, parseErr, jsonMode)
	}
	req, reqErr := cloneHookRequestOf(parsed)
	if reqErr != nil {
		return renderCommandError(command, reqErr, jsonMode)
	}
	cfg, db, code := openCommandStoreWithConfig(command, jsonMode)
	if db == nil {
		return code
	}
	defer db.Close()
	ctx := context.Background()
	hooks := cloneHooksFor(cfg, db)
	ids, idErr := namedJobClones(ctx, db, req.clone, req.task)
	if idErr != nil {
		return renderCommandError(command, idErr, jsonMode)
	}
	if req.logs {
		return printCloneHookLogs(ctx, command, hooks, ids, jsonMode)
	}
	if !req.show {
		hooks.SetNotify(newCloneHookNotifier(cfg, db))
	}
	views := []service.CloneHookView{}
	var text []string
	for _, id := range ids {
		view, err := cloneHookViewOf(ctx, hooks, id, req.show)
		if err != nil {
			return renderCommandError(command, cloneHookError(err, id), jsonMode)
		}
		views = append(views, view)
		text = append(text, cloneHookText(view))
	}
	return writeCommandSuccess(command, map[string]any{"clones": views}, strings.Join(text, "\n"), jsonMode)
}

// cloneHookRequest is what `legato clone hook` was asked.
type cloneHookRequest struct {
	clone, task string
	show, logs  bool
}

// cloneHookRequestOf checks the command's arguments, and refuses it in an
// agent session.
func cloneHookRequestOf(parsed parsedArgs) (cloneHookRequest, *commandError) {
	if len(parsed.Positionals) != 0 {
		return cloneHookRequest{}, usageError("unexpected_argument", "clone hook accepts no positional arguments")
	}
	if _, _, ok := brokerSession(); ok || sandboxed() {
		return cloneHookRequest{}, &commandError{Code: "clone_hook_in_session", Exit: exitForbidden,
			Message: "a clone hook runs on the host, outside the sandbox, so an agent session cannot run it: ask the operator to run it again"}
	}
	req := cloneHookRequest{clone: strings.TrimSpace(parsed.Values["clone"]), task: strings.TrimSpace(parsed.Values["task"]),
		show: parsed.Present["show"], logs: parsed.Present["log"]}
	if (req.clone == "") == (req.task == "") {
		return cloneHookRequest{}, usageError("missing_argument", "clone hook needs --clone <id> or --task <task-id>")
	}
	if req.show && req.logs {
		return cloneHookRequest{}, usageError("invalid_input", "--show and --log go apart")
	}
	return req, nil
}

// cloneHookViewOf shows a clone's hook, or runs it again.
func cloneHookViewOf(ctx context.Context, hooks *service.CloneHooks, id int64, show bool) (service.CloneHookView, error) {
	if show {
		return hooks.View(ctx, id)
	}
	return hooks.Again(ctx, id)
}

// printCloneHookLogs prints what each clone's hook last printed.
func printCloneHookLogs(ctx context.Context, command string, hooks *service.CloneHooks, ids []int64, jsonMode bool) int {
	var out []string
	for _, id := range ids {
		data, err := hooks.Log(ctx, id)
		if err != nil {
			return renderCommandError(command, cloneHookError(err, id), jsonMode)
		}
		out = append(out, string(data))
	}
	if jsonMode {
		return writeCommandSuccess(command, map[string]any{"logs": out}, "", true)
	}
	fmt.Fprint(os.Stdout, strings.Join(out, "\n"))
	return exitOK
}

// newCloneHookNotifier is how the operator's command tells a clone's agents
// that its hook ran again.
func newCloneHookNotifier(cfg *config.Config, db *store.Store) func(ctx context.Context, taskID, message string) error {
	agents, _, err := commandAgentService(cfg, db, "", nil, events.New(), nil, nil, nil)
	if err != nil {
		return nil
	}
	queuer, ok := agents.(service.AgentMessageQueuer)
	if !ok {
		return nil
	}
	return queuer.QueueMessage
}

// namedJobClones are the clone named, or the live clones the task works in.
func namedJobClones(ctx context.Context, db *store.Store, clone, task string) ([]int64, *commandError) {
	if clone != "" {
		id, err := strconv.ParseInt(clone, 10, 64)
		if err != nil {
			return nil, usageError("invalid_input", "--clone takes a job clone's number (GET /api/job-clones lists them)")
		}
		return []int64{id}, nil
	}
	clones, err := db.ListLiveTaskJobClones(ctx, task)
	if err != nil {
		return nil, commandDomainError(err)
	}
	if len(clones) == 0 {
		return nil, &commandError{Code: "not_found", Message: "task " + task + " works in no clone Legato made", Exit: exitNotFound}
	}
	var ids []int64
	for _, c := range clones {
		ids = append(ids, c.ID)
	}
	return ids, nil
}

func cloneHookError(err error, id int64) *commandError {
	switch {
	case errors.Is(err, store.ErrNotFound):
		return &commandError{Code: "not_found", Message: fmt.Sprintf("no job clone %d, or its hook has not run", id), Exit: exitNotFound}
	case errors.Is(err, service.ErrNoCloneHook):
		return &commandError{Code: "no_clone_hook", Message: err.Error(), Exit: exitForbidden}
	}
	return commandDomainError(err)
}

// cloneHookText says how a clone's hook last ran: names only.
func cloneHookText(v service.CloneHookView) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s (clone %d)\n", v.Repo, v.CloneID)
	if !v.Configured {
		b.WriteString("  no hook is set for this repository now\n")
	}
	r := v.Record
	if r == nil {
		b.WriteString("  the hook has not run on this clone")
		return b.String()
	}
	fmt.Fprintf(&b, "  %s (%s, exit %d, %s)\n", r.State, r.Event, r.ExitCode, r.StartedAt.Local().Format("2006-01-02 15:04:05"))
	if len(r.Placed) > 0 {
		fmt.Fprintf(&b, "  placed: %s\n", strings.Join(r.Placed, ", "))
	}
	for _, s := range r.Skipped {
		fmt.Fprintf(&b, "  not placed: %s: %s\n", s.Name, s.Why)
	}
	if r.Problem != "" {
		fmt.Fprintf(&b, "  problem: %s\n", r.Problem)
	}
	if len(v.Told) > 0 {
		fmt.Fprintf(&b, "  told: %s\n", strings.Join(v.Told, ", "))
	}
	if v.HasLog {
		fmt.Fprintf(&b, "  output: legato clone hook --clone %d --log", v.CloneID)
	}
	return strings.TrimRight(b.String(), "\n")
}
