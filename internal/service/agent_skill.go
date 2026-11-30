package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/cpave3/legato/internal/engine/chimera"
	"github.com/cpave3/legato/internal/engine/store"
)

// AgentSkillRunner runs one of the operator's managed skills on a running
// agent as the operator would: the tool's slash command, sent alone.
type AgentSkillRunner interface {
	// SkillsSupported is why agents of a tool can run no skill, nil when
	// they can.
	SkillsSupported(agentKind string) error
	// RunSkill sends the command of an agent between its turns:
	// ErrAgentWorking during one, or while it starts.
	RunSkill(ctx context.Context, agentID, skill, args string) error
}

// ErrSkillsUnsupported: Legato gives agents of this tool no skills.
var ErrSkillsUnsupported = errors.New("agents of this tool take no skills")

// SkillsSupported is why agents of a tool can run no skill.
func (a *agentService) SkillsSupported(agentKind string) error {
	_, err := a.skillsAdapter(agentKind)
	return err
}

func (a *agentService) skillsAdapter(agentKind string) (SkillsAdapter, error) {
	adapter, ok := a.resolveAdapter(agentKind).(SkillsAdapter)
	if !ok {
		name := agentKind
		if name == "" {
			name = "this tool's"
		}
		return nil, fmt.Errorf("%w: Legato gives %s agents no skills", ErrSkillsUnsupported, name)
	}
	return adapter, nil
}

// RunSkill runs a skill on an agent; see AgentSkillRunner. During a turn a
// native agent would take the command as text (Claude Code) or refuse it
// (Chimera), so it is sent only to an idle one. One that its session does
// not have is refused, since Claude Code drops such a message.
func (a *agentService) RunSkill(ctx context.Context, agentID, skill, args string) error {
	session, err := slotSession(ctx, a.store, agentID)
	if err != nil {
		return err
	}
	adapter, err := a.skillsAdapter(session.AgentKind)
	if err != nil {
		return err
	}
	command := adapter.SkillCommand(skill, args)
	native := !session.NativeOff && session.ChimeraEndpoint != nil && session.ChimeraSessionID != nil
	if !native {
		if a.bindsLater(session) || (session.Activity != "" && session.Activity != store.ActivityError) {
			return ErrAgentWorking
		}
		return a.SendMessage(ctx, agentID, command)
	}
	if err := a.readyForSkill(ctx, session, skill, command); err != nil {
		return err
	}
	err = a.SendMessage(ctx, agentID, command)
	if errors.Is(err, chimera.ErrBusy) {
		return ErrAgentWorking
	}
	return err
}

// bindsLater says whether a session's tool has yet to connect to Legato.
func (a *agentService) bindsLater(session *store.AgentSession) bool {
	binder, ok := a.resolveAdapter(session.AgentKind).(NativeBindingAdapter)
	return ok && !session.NativeOff && binder.BindsNativeEndpoint()
}

// readyForSkill says why a native session cannot run a command now: it is
// not idle (ErrAgentWorking), or it has no such command.
func (a *agentService) readyForSkill(ctx context.Context, session *store.AgentSession, skill, command string) error {
	client := chimera.NewClient(*session.ChimeraEndpoint)
	if a.chimeraAdapter != nil {
		client = a.chimeraAdapter.clientFactory(*session.ChimeraEndpoint)
	}
	snapshot, err := client.GetSession(ctx, *session.ChimeraSessionID)
	if err != nil {
		return err
	}
	if snapshot.Status != "idle" {
		return ErrAgentWorking
	}
	has, err := client.ListSkills(ctx, *session.ChimeraSessionID)
	if err != nil {
		return err
	}
	// A session that has said nothing of its commands is still starting.
	if len(has) == 0 {
		return ErrAgentWorking
	}
	name, _, _ := strings.Cut(strings.TrimPrefix(command, "/"), " ")
	if !slices.ContainsFunc(has, func(s chimera.SkillInfo) bool { return s.Name == name }) {
		return fmt.Errorf("the agent has no skill %q: agents get the skills that are on when they start, so reload it", skill)
	}
	return nil
}
