package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/cli"
	"github.com/cpave3/legato/internal/engine/broker"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// The review-pass commands act for whoever runs them (B4, LEG-571). Inside an
// agent session that is the session: its loop is found from the session the
// broker token names, and only the author task's main slot may answer. --task
// is refused there, and so is --loop. Outside any session it is the operator
// on the host, who names a loop by its ID with --loop (LEG-583), or a task
// with --task as before.

// inAgentSession reports whether a command runs for an agent session:
// it has a broker, or a session's identity (the host sets both variables
// when it runs a forwarded command for a session, from the broker token).
func inAgentSession() bool {
	if _, _, ok := brokerSession(); ok {
		return true
	}
	return os.Getenv("LEGATO_TASK_ID") != "" || os.Getenv("LEGATO_EXECUTION_ID") != ""
}

// reviewPassAnswerer is who the command acts for, or why it is refused.
func reviewPassAnswerer(verb string, parsed parsedArgs) (service.ReviewAnswerer, *commandError) {
	if inAgentSession() {
		if parsed.Present["loop"] {
			return service.ReviewAnswerer{}, loopInSession(verb)
		}
		if parsed.Present["task"] {
			return service.ReviewAnswerer{}, &commandError{Code: "task_in_session", Exit: exitForbidden,
				Message: "--task is refused inside an agent session: review-pass " + verb + " finds the review loop your own task authors, so give no task"}
		}
		return service.ReviewAnswerer{TaskID: strings.TrimSpace(os.Getenv("LEGATO_TASK_ID")), ExecutionID: strings.TrimSpace(os.Getenv("LEGATO_EXECUTION_ID"))}, nil
	}
	loop, task := strings.TrimSpace(parsed.Values["loop"]), strings.TrimSpace(parsed.Values["task"])
	switch {
	case loop != "" && task != "":
		return service.ReviewAnswerer{}, usageError("conflicting_input", "give --loop or --task, not both")
	case loop != "":
		return service.ReviewAnswerer{LoopID: loop, Operator: true}, nil
	case task == "":
		return service.ReviewAnswerer{}, usageError("missing_argument", "outside an agent session, review-pass "+verb+" needs --loop <loop-id> (or --task)")
	}
	return service.ReviewAnswerer{TaskID: task, Operator: true}, nil
}

// loopInSession refuses --loop to an agent session: a loop by its ID is the
// operator's, on the host (B4).
func loopInSession(verb string) *commandError {
	return &commandError{Code: "loop_in_session", Exit: exitForbidden,
		Message: "--loop is refused inside an agent session: it is the operator's, on the host; review-pass " + verb + " in a session acts only on the review loop your own task authors"}
}

// reviewPassHostAnswer is what asking the host's broker came to.
type reviewPassHostAnswer int

const (
	// reviewPassAskedNobody: no broker, or none answered outside the
	// sandbox. The command opens the store, with the session's identity.
	reviewPassAskedNobody reviewPassHostAnswer = iota
	// reviewPassHostAnswered: the host decided, with the result or an error.
	reviewPassHostAnswered
	// reviewPassHostTooOld: a sandboxed session's host has no review_pass
	// operations; the command is forwarded whole, as before.
	reviewPassHostTooOld
)

// reviewPassFromHost asks the host's broker to run op for this session.
func reviewPassFromHost(op string, args, out any) (reviewPassHostAnswer, error) {
	socket, token, ok := brokerSession()
	if !ok {
		return reviewPassAskedNobody, nil
	}
	ctx, cancel := workCallCtx(op)
	defer cancel()
	err := broker.Call(ctx, socket, token, op, args, out)
	var refused *broker.Error
	switch {
	case err == nil:
		return reviewPassHostAnswered, nil
	case errors.As(err, &refused) && refused.Code == "unknown_op":
		if sandboxed() {
			return reviewPassHostTooOld, nil
		}
		return reviewPassAskedNobody, nil
	case errors.Is(err, broker.ErrUnreachable) && !sandboxed():
		return reviewPassAskedNobody, nil
	}
	return reviewPassHostAnswered, err
}

// reviewPassBrokerError is a host's refusal in the command's terms.
func reviewPassBrokerError(err error) *commandError {
	var refused *broker.Error
	if errors.As(err, &refused) {
		switch refused.Code {
		case "forbidden", "unauthorized":
			return &commandError{Code: refused.Code, Message: refused.Message, Exit: exitForbidden}
		case "rejected":
			return commandDomainError(errors.New(refused.Message))
		case "condition_invalid", "condition_met", "condition_cycle", "task_away":
			return workError(refused.Code, refused.Message)
		}
	}
	if errors.Is(err, broker.ErrUnreachable) {
		return &commandError{Code: "broker_unreachable", Message: err.Error(), Exit: exitEnvironment}
	}
	return commandDomainError(err)
}

// reviewPassError is a store-side error in the command's terms.
func reviewPassError(err error) *commandError {
	switch {
	case errors.Is(err, service.ErrReviewAnswerRefused):
		return &commandError{Code: "forbidden", Message: err.Error(), Exit: exitForbidden}
	case errors.Is(err, store.ErrReviewLoopClosed):
		return &commandError{Code: "loop_closed", Message: err.Error(), Exit: exitNotFound}
	case errors.Is(err, service.ErrReviewNotStuck):
		return &commandError{Code: "loop_not_stuck", Message: err.Error(), Exit: exitInternal}
	case errors.Is(err, service.ErrStewardNotWatching):
		return &commandError{Code: "steward_not_watching", Message: err.Error(), Exit: exitInternal}
	case errors.Is(err, service.ErrStewardNotHeld):
		return &commandError{Code: "steward_not_held", Message: err.Error(), Exit: exitInternal}
	case errors.Is(err, service.ErrReviewNotWaiting):
		return &commandError{Code: "loop_not_waiting", Message: err.Error(), Exit: exitInternal}
	}
	if code := cli.ConditionErrorCode(err); code != "" {
		return workError(code, err.Error())
	}
	return commandDomainError(err)
}

// reviewLoopError is reviewPassError for a command that named a loop by
// its ID: an unknown ID is the loop's, not a task's.
func reviewLoopError(err error, loopID string) *commandError {
	if loopID != "" && errors.Is(err, store.ErrNotFound) {
		return &commandError{Code: "loop_not_found", Message: err.Error(), Exit: exitNotFound}
	}
	return reviewPassError(err)
}

// forwardReviewPass runs the command whole on a sandboxed session's host
// that has no review_pass operations; the host runs it as the session.
func forwardReviewPass(args []string, stdin []byte) int {
	out, err := runOnHost(args, stdin)
	if err != nil {
		fmt.Fprintf(os.Stderr, "legato: %v\n", err)
		return exitEnvironment
	}
	_, _ = os.Stdout.Write(out.Stdout)
	_, _ = os.Stderr.Write(out.Stderr)
	return out.Exit
}

// runReviewPassFeedbackContract prints the current round of the feedback
// on the loop the caller's task authors. Its text is data: it is printed as
// JSON whatever the flags, so text from GitHub never reads as the author's
// own instructions.
func runReviewPassFeedbackContract(args []string) int {
	const command = "review-pass.feedback"
	parsed, parseErr := parseCommandArgs(args, commandFlagSpecs("review-pass", "feedback"))
	jsonMode := parsed.Present["json"]
	if parseErr != nil {
		return renderCommandError(command, parseErr, jsonMode)
	}
	who, refusal := reviewPassAnswerer("feedback", parsed)
	if refusal != nil {
		return renderCommandError(command, refusal, jsonMode)
	}
	var view service.ReviewFeedbackView
	asked, err := reviewPassFromHost("review_pass.feedback", map[string]any{}, &view)
	switch {
	case asked == reviewPassHostTooOld:
		return forwardReviewPass(append([]string{"review-pass", "feedback"}, args...), nil)
	case asked == reviewPassHostAnswered && err != nil:
		return renderCommandError(command, reviewPassBrokerError(err), jsonMode)
	case asked == reviewPassAskedNobody:
		cfg, db, code := openCommandStoreWithConfig(command, jsonMode)
		if db == nil {
			return code
		}
		defer db.Close()
		// The guidance for a stack names the skill that works through it,
		// when the author's agent has it.
		view, err = service.OwnReviewFeedback(context.Background(), db, who, service.ReviewFeedbackOptions{HasSkill: agentHasSkill(cfg, db)})
		if err != nil {
			return renderCommandError(command, reviewLoopError(err, who.LoopID), jsonMode)
		}
	}
	text, _ := json.MarshalIndent(view, "", "  ")
	return writeCommandSuccess(command, view, string(text), jsonMode)
}

// reviewPassAnswer is an author's answer to one item, with what a failing
// check waits for (--blocked-by), if anything.
type reviewPassAnswer struct{ item, answer, note, blockedBy string }

// parseReviewPassAnswer reads the answer that was typed.
func parseReviewPassAnswer(parsed parsedArgs) (a reviewPassAnswer, err *commandError) {
	if len(parsed.Positionals) != 1 {
		return a, usageError("missing_argument", "review-pass answer takes one item ID")
	}
	var answers []string
	for _, name := range []string{service.AnswerFixed, service.AnswerReplied, service.AnswerSkipped} {
		if parsed.Present[name] {
			answers = append(answers, name)
		}
	}
	if len(answers) != 1 {
		return a, usageError("missing_argument", "give one of --fixed, --replied or --skipped")
	}
	a = reviewPassAnswer{item: parsed.Positionals[0], answer: answers[0], blockedBy: strings.TrimSpace(parsed.Values["blocked-by"])}
	if parsed.Present["blocked-by"] && (a.blockedBy == "" || a.answer != service.AnswerReplied) {
		return a, usageError("missing_argument", "--blocked-by goes with --replied, and names a pull request: merged:owner/name#12")
	}
	a.note, err = readNamedTextInput("note", "--note", "--file", parsed.Values["note"], parsed.Present["note"], parsed.Values["file"], parsed.Present["file"], os.Stdin)
	return a, err
}

// fromHost asks the host's broker to record the answer. One with what it
// waits for has an operation of its own, which an older host refuses instead
// of dropping that.
func (a reviewPassAnswer) fromHost(out *cli.ReviewPassAnswerResult) (reviewPassHostAnswer, error) {
	if a.blockedBy != "" {
		return reviewPassFromHost("review_pass.answer_blocked", map[string]string{"item": a.item, "note": a.note, "blocked_by": a.blockedBy}, out)
	}
	return reviewPassFromHost("review_pass.answer", map[string]string{"item": a.item, "answer": a.answer, "note": a.note}, out)
}

// forward runs the command on a host without the operation. The text was read
// here: the host gets it on stdin.
func (a reviewPassAnswer) forward() int {
	args := []string{"review-pass", "answer", a.item, "--" + a.answer}
	if a.note != "" {
		args = append(args, "--file", "-")
	}
	if a.blockedBy != "" {
		args = append(args, "--blocked-by", a.blockedBy)
	}
	return forwardReviewPass(args, []byte(a.note))
}

// onStore records the answer in the store this process opens.
func (a reviewPassAnswer) onStore(who service.ReviewAnswerer) (result cli.ReviewPassAnswerResult, _ *commandError) {
	cfg, db, openErr := openStoreForCommand()
	if openErr != nil {
		return result, openErr
	}
	defer db.Close()
	ctx := context.Background()
	var err error
	if a.blockedBy != "" {
		work := newWorkConditions(cfg, db, nil, workConditionsTeller(ctx, db, broadcastWorkItems))
		result, err = cli.AnswerBlockedCheck(ctx, work, who, a.item, a.note, a.blockedBy)
	} else {
		result = cli.ReviewPassAnswerResult{Item: a.item, Answer: a.answer}
		result.TaskID, err = service.AnswerOwnReviewItem(ctx, db, who, a.item, a.answer, a.note, time.Now())
	}
	if err != nil {
		return result, reviewLoopError(err, who.LoopID)
	}
	return result, nil
}

// answeredText is what the command prints of a recorded answer.
func answeredText(result cli.ReviewPassAnswerResult) string {
	text := fmt.Sprintf("Answered %s (%s). Legato posts it to GitHub.", result.Item, result.Answer)
	if c := result.BlockedBy; c != nil {
		text += fmt.Sprintf(" %s waits for %s (condition %d).", c.TaskID, c.Label, c.ID)
	}
	return text
}

// runReviewPassAnswerContract records the author's answer to one item.
func runReviewPassAnswerContract(args []string) int {
	const command = "review-pass.answer"
	parsed, parseErr := parseCommandArgs(args, commandFlagSpecs("review-pass", "answer"))
	jsonMode := parsed.Present["json"]
	if parseErr != nil {
		return renderCommandError(command, parseErr, jsonMode)
	}
	who, refusal := reviewPassAnswerer("answer", parsed)
	if refusal != nil {
		return renderCommandError(command, refusal, jsonMode)
	}
	a, inputErr := parseReviewPassAnswer(parsed)
	if inputErr != nil {
		return renderCommandError(command, inputErr, jsonMode)
	}
	var result cli.ReviewPassAnswerResult
	asked, err := a.fromHost(&result)
	switch {
	case asked == reviewPassHostTooOld:
		return a.forward()
	case asked == reviewPassHostAnswered && err != nil:
		return renderCommandError(command, reviewPassBrokerError(err), jsonMode)
	case asked == reviewPassAskedNobody:
		if result, refusal = a.onStore(who); refusal != nil {
			return renderCommandError(command, refusal, jsonMode)
		}
	}
	return writeCommandSuccess(command, result, answeredText(result), jsonMode)
}
