package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/cli"
	"github.com/cpave3/legato/internal/engine/broker"
	"github.com/cpave3/legato/internal/service"
)

// The work commands act for whoever runs them. In an agent session that is
// the agent of the execution, from its broker token (or, where no broker
// answers and the store can be reached, its environment), on its own card
// alone: no flag says who asks, and it reads of another's only the key, title
// and state. The Reeve's session is the Reeve by its broker token alone.
// Outside any session it is the operator.

// declareCallWait is how long a call that declares may take: the host reads
// what is declared from GitHub.
const declareCallWait = time.Minute

// workAnswerMax and workAnswerWait bound what a command reads of the running
// Legato's API.
const (
	workAnswerMax  = 32 << 20
	workAnswerWait = 10 * time.Second
)

// workCallCtx is the context of a call of the host's broker.
func workCallCtx(op string) (context.Context, context.CancelFunc) {
	ctx := fallbackCtx(context.Background())
	if op == "work.block" || op == "review_pass.answer_blocked" {
		return context.WithTimeout(ctx, declareCallWait)
	}
	return ctx, func() {}
}

// workCall is one work command as it was typed.
type workCall struct {
	command string
	op      string
	parsed  parsedArgs
	in      cli.WorkRequest
}

// parseWorkCall reads a work command's arguments: the card, which a session
// may leave out for its own, and the flags.
func parseWorkCall(verb string, args []string) (workCall, *commandError) {
	c := workCall{command: "work." + verb, op: "work." + verb}
	var err *commandError
	if c.parsed, err = parseCommandArgs(args, commandFlagSpecs("work", verb)); err != nil {
		return c, err
	}
	switch cards := c.parsed.Positionals; {
	case verb == "list" && len(cards) > 0:
		return c, usageError("unexpected_argument", "work list takes no task: work show does")
	case len(cards) > 1:
		return c, usageError("unexpected_argument", "work "+verb+" takes one task")
	case len(cards) == 1:
		c.in.Card = strings.TrimSpace(cards[0])
	case verb != "list" && !inAgentSession():
		return c, usageError("missing_argument", "outside an agent session, work "+verb+" needs a task")
	}
	c.in.On, c.in.Reason, c.in.Lane = strings.TrimSpace(c.parsed.Values["on"]), c.parsed.Values["reason"], c.parsed.Values["lane"]
	return c, nil
}

func (c workCall) json() bool { return c.parsed.Present["json"] }

// missing is a usage error of a flag that was not given, nil for none.
func (c workCall) missing(flags ...string) *commandError {
	for _, flag := range flags {
		if strings.TrimSpace(c.parsed.Values[flag]) == "" {
			return usageError("missing_argument", strings.ReplaceAll(c.command, ".", " ")+" needs --"+flag)
		}
	}
	return nil
}

// do runs the command, as the session or the operator, and reads its result
// into out.
func (c workCall) do(out any) *commandError {
	if socket, token, ok := brokerSession(); ok {
		ctx, cancel := workCallCtx(c.op)
		defer cancel()
		err := broker.Call(ctx, socket, token, c.op, c.in, out)
		if err == nil {
			return nil
		}
		if !errors.Is(err, broker.ErrUnreachable) || sandboxed() {
			return workBrokerError(err)
		}
	}
	return c.onStore(out)
}

// onStore runs the command with the store this process opens.
func (c workCall) onStore(out any) *commandError {
	cfg, db, err := openStoreForCommand()
	if err != nil {
		return err
	}
	defer db.Close()
	ctx := context.Background()
	work := newWorkConditions(cfg, db, nil, workConditionsTeller(ctx, db, broadcastWorkItems))
	if c.reads() && !inAgentSession() && c.fromServer(ctx, localAPIWithin(cfg, workAnswerMax, workAnswerWait), work, out) {
		return nil
	}
	result, runErr := c.as(ctx, work)
	if runErr != nil {
		return workError(cli.WorkErrorCode(runErr), runErr.Error())
	}
	raw, runErr := json.Marshal(result)
	if runErr == nil {
		runErr = json.Unmarshal(raw, out)
	}
	if runErr != nil {
		return workError("", runErr.Error())
	}
	return nil
}

// as runs the command as the session's agent, or as the operator outside one.
func (c workCall) as(ctx context.Context, work cli.WorkItems) (any, error) {
	command := cli.WorkCommands[c.op]
	if inAgentSession() {
		return cli.WorkAsAgent(ctx, work, strings.TrimSpace(os.Getenv("LEGATO_EXECUTION_ID")), command, c.in)
	}
	return command.Run(ctx, work, service.OperatorCaller(), c.in)
}

// workBrokerError is a host's refusal in the command's terms.
func workBrokerError(err error) *commandError {
	var refused *broker.Error
	switch {
	case !errors.As(err, &refused):
		return &commandError{Code: "broker_unreachable", Message: err.Error(), Exit: exitEnvironment}
	case refused.Code == "unknown_op":
		return &commandError{Code: "host_too_old", Message: "the Legato running this session does not have legato work: update and restart it", Exit: exitEnvironment}
	}
	return workError(refused.Code, refused.Message)
}

// workExits are the exit codes of the refusals that have one of their own.
var workExits = map[string]int{
	"forbidden": exitForbidden, "unauthorized": exitForbidden, "not_found": exitNotFound, "condition_invalid": exitUsage, "lane_invalid": exitUsage, "bad_request": exitUsage,
}

func workError(code, message string) *commandError {
	if code == "" {
		code = "internal_error"
	}
	return &commandError{Code: code, Message: message, Exit: workExits[code]}
}

func (c workCall) reads() bool { return cli.WorkCommands[c.op].Reads }

// fromServer reads the operator's answer from the Legato that runs, whose
// engine knows when each item was last read; false when it gives none, and
// the store answers, behind.
func (c workCall) fromServer(ctx context.Context, get service.CallRunner, work *service.WorkEngine, out any) bool {
	path := "/api/work-items?" + url.Values{"lane": {c.in.Lane}}.Encode()
	if c.op == "work.show" {
		id, err := work.WorkItemID(ctx, c.in.Card)
		if err != nil {
			return false
		}
		path = "/api/work-items/" + url.PathEscape(id)
	}
	status, body, err := get(ctx, http.MethodGet, path, nil)
	return err == nil && status == http.StatusOK && json.Unmarshal([]byte(body), out) == nil
}

// runWorkBlockContract is `legato work block`.
func runWorkBlockContract(args []string) int {
	c, err := parseWorkCall("block", args)
	if err == nil {
		err = c.missing("on", "reason")
	}
	var declared service.DeclaredCondition
	if err == nil {
		err = c.do(&declared)
	}
	if err != nil {
		return renderCommandError(c.command, err, c.json())
	}
	return writeCommandSuccess(c.command, declared, fmt.Sprintf("%s waits for %s (condition %d).", declared.TaskID, declared.Label, declared.ID), c.json())
}

// runWorkUnblockContract is `legato work unblock`.
func runWorkUnblockContract(args []string) int {
	c, err := parseWorkCall("unblock", args)
	if err == nil {
		err = c.which()
	}
	var cleared cli.WorkCleared
	if err == nil {
		err = c.do(&cleared)
	}
	if err != nil {
		return renderCommandError(c.command, err, c.json())
	}
	return writeCommandSuccess(c.command, cleared, cleared.Card+" no longer waits for it.", c.json())
}

// which reads the condition to clear: --on or --id.
func (c *workCall) which() *commandError {
	if c.parsed.Present["on"] == c.parsed.Present["id"] {
		return usageError("missing_argument", "work unblock needs one of --on and --id (legato work conditions lists them)")
	}
	if !c.parsed.Present["id"] {
		return c.missing("on")
	}
	id, err := strconv.ParseInt(c.parsed.Values["id"], 10, 64)
	if err != nil || id <= 0 {
		return usageError("invalid_flag_value", "--id is a condition's number, as legato work conditions lists it")
	}
	c.in.ID = id
	return nil
}

// runWorkConditionsContract is `legato work conditions`.
func runWorkConditionsContract(args []string) int {
	c, err := parseWorkCall("conditions", args)
	var list cli.WorkDeclaredList
	if err == nil {
		err = c.do(&list)
	}
	if err != nil {
		return renderCommandError(c.command, err, c.json())
	}
	lines := []string{}
	for _, d := range list.Conditions {
		lines = append(lines, fmt.Sprintf("%d\t%s:%s\t%s\t%s\t%s", d.ID, d.Predicate, d.Target, d.Label, d.Source, d.Reason))
	}
	if len(lines) == 0 {
		lines = append(lines, "Nothing declared.")
	}
	return writeCommandSuccess(c.command, list, strings.Join(lines, "\n"), c.json())
}
