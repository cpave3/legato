package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"

	"github.com/cpave3/legato/internal/engine/claudeconv"
	"github.com/cpave3/legato/internal/engine/transcript"
)

// ErrUnknownClaudeAccount is a Claude account this instance has not
// configured.
var ErrUnknownClaudeAccount = errors.New("unknown Claude account")

// AccountSwitcher starts a running Claude Code agent again on another
// Claude account, for when the one it runs on is out of usage (LEG-761).
type AccountSwitcher interface {
	// RestartAgentOnAccount restarts the agent as RestartAgent does, but
	// on account ("default" for the implicit one): its conversation is
	// copied into that account's folder and resumed there, and the
	// original stays where it was. Everything that can refuse the move is
	// checked before the agent is stopped.
	RestartAgentOnAccount(ctx context.Context, taskID string, resources []Resource, account string) error
}

var _ AccountSwitcher = (*agentService)(nil)

// InterruptedAccountMover resumes an interrupted Claude Code agent on
// another Claude account.
type InterruptedAccountMover interface {
	ResumeInterruptedAgentOnAccount(ctx context.Context, taskID, account string) error
}

var _ InterruptedAccountMover = (*agentService)(nil)

func (a *agentService) RestartAgentOnAccount(ctx context.Context, taskID string, resources []Resource, account string) error {
	if account == "" {
		return fmt.Errorf("%w: name the Claude account to move to", ErrUnknownClaudeAccount)
	}
	_, err := a.restartAgentWith(ctx, taskID, resources, restartChange{account: account})
	return err
}

// checkRestartAccount refuses a restart that moves an agent to account
// when the agent is not Claude Code or is the Reeve.
func (a *agentService) checkRestartAccount(ctx context.Context, taskID, kind, account string) error {
	switch {
	case account == "":
		return nil
	case kind != "claude-code":
		return fmt.Errorf("%w: only a Claude Code conversation can move to another Claude account", ErrAgentNotRestartable)
	case IsReeveTask(ctx, a.store, taskID):
		return fmt.Errorf("%w: the Reeve keeps its own account", ErrAgentNotRestartable)
	}
	return nil
}

// accountMove is a resumed Claude Code conversation going from one
// account's folder to another's.
type accountMove struct {
	fromAccount, toAccount string // "" for the default account
	fromDir, toDir         string
	transcript             string // the transcript under fromDir
	sessionID              string
}

// bindResumeAccountMove binds a resume that moves its conversation to
// opt.ResumeAccount: it resolves that account as a new spawn would, finds
// the conversation's transcript in the folder it ran in, and sets the
// resume to launch on the new account. It copies nothing: the agent may
// still be writing the conversation (a restart's check runs before the
// stop), so the spawn copies it as it starts (moveConversation).
func (a *agentService) bindResumeAccountMove(ctx context.Context, opt *AgentSpawnOptions, saved *TaskResumeSession) error {
	if IsNamedSlot(opt.Slot) {
		return fmt.Errorf("%w: Legato runs the %s of this task on its own account", ErrTaskResumeConflict, opt.Slot)
	}
	name := opt.ResumeAccount
	if name != "default" && !a.hasClaudeAccount(name) {
		return fmt.Errorf("%w: Claude account %q is not configured on this instance", ErrUnknownClaudeAccount, name)
	}
	from, fromDir := "", saved.StorageDir
	if saved.AccountIdentity != nil {
		from = saved.AccountIdentity.Account
		if fromDir == "" {
			fromDir = saved.AccountIdentity.ConfigDir
		}
	}
	if fromDir == "" {
		identity, err := a.resolveClaudeAccount(ctx, AgentSpawnOptions{AgentKind: "claude-code"}, "claude-code")
		if err != nil {
			return fmt.Errorf("%w: %v", ErrTaskResumeConflict, err)
		}
		fromDir = identity.ConfigDir
	}
	target, err := a.resolveClaudeAccount(ctx, AgentSpawnOptions{Account: name, AgentKind: "claude-code", WorkingDir: saved.CWD, ExtraEnv: opt.ExtraEnv}, "claude-code")
	if err != nil {
		return fmt.Errorf("%w: %v", ErrTaskResumeConflict, err)
	}
	if root, err := resolvedAccountRoot(fromDir); err == nil && root == target.ResolvedDir {
		return fmt.Errorf("%w: the conversation is already on Claude account %s", ErrTaskResumeConflict, a.accountName(target.Account))
	}
	path, err := transcript.Reader{}.Find(transcript.ClaudeCode, fromDir, saved.CWD, saved.ID)
	if err != nil {
		return fmt.Errorf("%w: the conversation's transcript is not in %s, so there is nothing to copy", ErrTaskResumeConflict, fromDir)
	}
	opt.AccountIdentity = target
	opt.ResumeStorageDir = target.ConfigDir
	opt.accountMove = &accountMove{fromAccount: from, toAccount: target.Account, fromDir: fromDir, toDir: target.ConfigDir, transcript: path, sessionID: saved.ID}
	return nil
}

// checkResumeAccount refuses ResumeAccount on anything but a resume of a
// Claude Code conversation; kind is "" while the tool is not known yet.
func checkResumeAccount(opt AgentSpawnOptions, kind string) error {
	switch {
	case opt.ResumeAccount == "":
		return nil
	case opt.SessionPolicy != "resume":
		return fmt.Errorf("%w: only a resumed conversation can move to another Claude account", ErrTaskResumeConflict)
	case kind != "" && kind != "claude-code":
		return fmt.Errorf("%w: only a Claude Code conversation can move to another Claude account", ErrTaskResumeConflict)
	}
	return nil
}

// bindAccount binds a resumed Claude Code conversation to its account: the
// one asked for when it moves, else its own. Other tools have none.
func (a *agentService) bindAccount(ctx context.Context, opt *AgentSpawnOptions, saved *TaskResumeSession, kind string) error {
	switch {
	case kind != "claude-code":
		return nil
	case opt.ResumeAccount != "":
		return a.bindResumeAccountMove(ctx, opt, saved)
	default:
		return a.bindResumeAccount(ctx, opt, saved, kind)
	}
}

func (a *agentService) hasClaudeAccount(name string) bool {
	for _, account := range a.claudeAccounts {
		if account.Name == name {
			return true
		}
	}
	return false
}

// accountName is how an account is named to the operator and the agent:
// its label, or "default" for the implicit one.
func (a *agentService) accountName(account string) string {
	if account == "" {
		return "default"
	}
	return a.claudeAccountLabel(account)
}

// moveConversation copies a moving conversation into its new account's
// folder: the first thing a spawn does once it starts, after a restart
// has stopped the agent that wrote it.
func (s *agentSpawn) moveConversation() error {
	move := s.opt.accountMove
	if move == nil {
		return nil
	}
	report, err := claudeconv.Copy(move.fromDir, move.toDir, move.transcript, move.sessionID)
	if err != nil {
		return fmt.Errorf("%w: copying the conversation to Claude account %s: %v", ErrTaskResumeConflict, s.a.accountName(move.toAccount), err)
	}
	log.Printf("agents: moved conversation %s of %s from Claude account %s to %s: %d copied, %d already there, %d set aside",
		move.sessionID, s.taskID, s.a.accountName(move.fromAccount), s.a.accountName(move.toAccount), len(report.Copied), len(report.Skipped), len(report.SetAside))
	for _, failed := range report.Failed {
		log.Printf("agents: moving conversation %s: %s", move.sessionID, failed)
	}
	return nil
}

// withAccountMove is the first message of an agent whose conversation
// moved: what moved and where its saved files are now, then what the
// caller would have told it (its own tag dropped, since a message carries
// one).
func (a *agentService) withAccountMove(prompt string, move *accountMove) string {
	// The transcript names the files Claude Code saved for the session
	// (large tool outputs) by their place under the old folder, which a
	// sandboxed agent on the new account cannot read: say where the copies are.
	from, to := a.accountName(move.fromAccount), a.accountName(move.toAccount)
	note := fmt.Sprintf("[legato account] The operator moved this conversation from Claude account %s to %s: it goes on here from a copy, and the original stays on %s. Files Claude Code saved for this session under %s are also under %s at the same place: read them there.", from, to, from, move.fromDir, move.toDir)
	rest := strings.TrimSpace(dropLegatoTag(prompt))
	if rest == "" {
		return note + " A step that was running when it stopped may not have finished: check before you go on."
	}
	return note + " " + rest
}

// dropLegatoTag is a message without its opening [legato <kind>] tag.
func dropLegatoTag(message string) string {
	message = strings.TrimSpace(message)
	if !strings.HasPrefix(message, "[legato ") {
		return message
	}
	if end := strings.Index(message, "] "); end >= 0 {
		return message[end+2:]
	}
	return message
}
