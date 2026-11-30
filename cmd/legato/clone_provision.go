package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/cli"
	"github.com/cpave3/legato/internal/engine/broker"
	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// cloneProvisionTimeout bounds a session's request: copying many files takes
// longer than a hook's report.
const cloneProvisionTimeout = 2 * time.Minute

// newCloneNotifier is how the operator's command tells a clone's agents;
// tests replace it.
var newCloneNotifier = func(cfg *config.Config, db *store.Store) func(ctx context.Context, taskID, message string) error {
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

// runCloneProvisionCmd gives a clone the operator's local files again. In an
// agent session it is the session's own clone, found by the host, and the
// setup's commands then run here, in the agent's sandbox. Outside one it is
// the operator, who names a clone or a task; the clone's agents are told to
// run the commands.
func runCloneProvisionCmd(args []string) int {
	const command = "clone.provision"
	parsed, parseErr := parseCommandArgs(args, commandFlagSpecs("clone", "provision"))
	jsonMode := parsed.Present["json"]
	if parseErr != nil {
		return renderCommandError(command, parseErr, jsonMode)
	}
	if len(parsed.Positionals) != 0 {
		return renderCommandError(command, usageError("unexpected_argument", "clone provision accepts no positional arguments"), jsonMode)
	}
	clone, task := strings.TrimSpace(parsed.Values["clone"]), strings.TrimSpace(parsed.Values["task"])
	if socket, token, ok := brokerSession(); ok {
		if clone != "" || task != "" {
			return renderCommandError(command, &commandError{Code: "clone_in_session", Exit: exitForbidden,
				Message: "--clone and --task are refused inside an agent session: it provisions its own clone"}, jsonMode)
		}
		return provisionOwnClone(command, socket, token, jsonMode)
	}
	if sandboxed() {
		return renderCommandError(command, &commandError{Code: "broker_unreachable", Exit: exitEnvironment,
			Message: "this command needs Legato's broker, which this sandboxed session has not been given"}, jsonMode)
	}
	if (clone == "") == (task == "") {
		return renderCommandError(command, usageError("missing_argument", "outside an agent session, clone provision needs --clone <id> or --task <task-id>"), jsonMode)
	}
	return provisionNamedClones(command, clone, task, jsonMode)
}

func provisionOwnClone(command, socket, token string, jsonMode bool) int {
	ctx, cancel := context.WithTimeout(context.Background(), cloneProvisionTimeout)
	defer cancel()
	var view service.CloneProvisionView
	if err := broker.Call(ctx, socket, token, cli.CloneProvisionOp, nil, &view); err != nil {
		var refusal *broker.Error
		if errors.As(err, &refusal) {
			exit := exitForbidden
			if refusal.Code == "not_found" {
				exit = exitNotFound
			}
			return renderCommandError(command, &commandError{Code: refusal.Code, Message: refusal.Message, Exit: exit}, jsonMode)
		}
		return renderCommandError(command, &commandError{Code: "broker_unreachable", Message: err.Error(), Exit: exitEnvironment}, jsonMode)
	}
	if !jsonMode {
		writeCommandSuccess(command, view, cloneProvisionText(view), false)
	}
	if view.Provision != nil && view.Provision.Commands > 0 {
		if err := runOwnCloneSetup(view, jsonMode); err != nil {
			return renderCommandError(command, &commandError{Code: "setup_failed", Message: err.Error(), Exit: exitInternal}, jsonMode)
		}
		view.Commands = service.CloneCommandsOK
	}
	if jsonMode {
		return writeCommandSuccess(command, view, "", true)
	}
	return exitOK
}

// runOwnCloneSetup runs the setup's commands of the session's own clone. In
// JSON mode what they write goes to their log alone: stdout and stderr each
// hold one JSON object.
func runOwnCloneSetup(view service.CloneProvisionView, jsonMode bool) error {
	terminal := io.Writer(os.Stdout)
	if jsonMode {
		terminal = io.Discard
	}
	_, err := runCloneSetup(view.Path, "", view.Provision.Primary, terminal)
	return err
}

func provisionNamedClones(command, clone, task string, jsonMode bool) int {
	cfg, db, code := openCommandStoreWithConfig(command, jsonMode)
	if db == nil {
		return code
	}
	defer db.Close()
	ctx := context.Background()
	provisioner := newCloneProvisioner(cfg, db, newRepositoryPresetService(cfg, db, nil))
	provisioner.SetNotify(newCloneNotifier(cfg, db))
	ids, idErr := namedClones(ctx, provisioner, clone, task)
	if idErr != nil {
		return renderCommandError(command, idErr, jsonMode)
	}
	views := []service.CloneProvisionView{}
	var text []string
	for _, id := range ids {
		view, err := provisioner.Again(ctx, id, true)
		if err != nil {
			return renderCommandError(command, cloneProvisionError(err, id), jsonMode)
		}
		views = append(views, view)
		text = append(text, cloneProvisionText(view))
	}
	return writeCommandSuccess(command, map[string]any{"clones": views}, strings.Join(text, "\n"), jsonMode)
}

// namedClones are the clone named, or those the task named works in.
func namedClones(ctx context.Context, provisioner *service.CloneProvisioner, clone, task string) ([]int64, *commandError) {
	if clone != "" {
		id, err := strconv.ParseInt(clone, 10, 64)
		if err != nil {
			return nil, usageError("invalid_input", "--clone takes a job clone's number (GET /api/job-clones lists them)")
		}
		return []int64{id}, nil
	}
	clones, err := provisioner.ClonesOfTask(ctx, task)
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

func cloneProvisionError(err error, id int64) *commandError {
	switch {
	case errors.Is(err, store.ErrNotFound):
		return &commandError{Code: "not_found", Message: fmt.Sprintf("no job clone %d", id), Exit: exitNotFound}
	case errors.Is(err, service.ErrProvisionOff):
		return &commandError{Code: "provision_off", Message: err.Error(), Exit: exitForbidden}
	}
	return commandDomainError(err)
}

// cloneProvisionText says what a clone was given: names only.
func cloneProvisionText(v service.CloneProvisionView) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s (clone %d) at %s\n", v.Repo, v.CloneID, v.Path)
	p := v.Provision
	if p == nil {
		return b.String() + "  never provisioned"
	}
	line := func(label string, names []string) {
		if len(names) > 0 {
			fmt.Fprintf(&b, "  %s: %s\n", label, strings.Join(names, ", "))
		}
	}
	line("copied", p.Copied)
	line("linked", p.Linked)
	line("kept", p.Kept)
	for _, s := range p.Skipped {
		fmt.Fprintf(&b, "  not given: %s: %s\n", s.Name, s.Why)
	}
	if p.Problem != "" {
		fmt.Fprintf(&b, "  problem: %s\n", p.Problem)
	}
	switch {
	case p.Commands == 0:
		b.WriteString("  no commands to run")
	case len(v.Told) > 0:
		fmt.Fprintf(&b, "  %s: told to run the setup's commands", strings.Join(v.Told, ", "))
	default:
		b.WriteString("  run `legato clone setup` in the clone to run its commands")
	}
	return b.String()
}
