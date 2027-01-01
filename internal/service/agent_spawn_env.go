package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/cpave3/legato/internal/engine/swarm"
)

func (s *agentSpawn) addEnv(env map[string]string) { maps.Copy(s.env, env) }

// sessionEnv is the environment that says who the agent is and which
// conversation it runs; start adds how it reaches Legato.
func (s *agentSpawn) sessionEnv() map[string]string {
	opt := s.opt
	env := map[string]string{}
	set := func(key, value string) {
		if value != "" {
			env[key] = value
		}
	}
	if opt.Ephemeral {
		env["LEGATO_TASK_EPHEMERAL"] = "1"
	}
	// For display only: inside the session, the slot comes from its
	// execution.
	if s.named {
		env["LEGATO_SLOT"] = s.slot
	}
	set("LEGATO_HOLDER", opt.Holder)
	for key, value := range opt.ExtraEnv {
		if strings.HasPrefix(key, "LEGATO_WORKFLOW_") {
			env[key] = value
		}
	}
	if s.adapter != nil {
		maps.Copy(env, s.adapter.EnvVars(s.taskID, s.a.socketPath))
	}
	switch s.agentKind {
	case "chimera":
		s.setChimeraConversation(env)
	case "claude-code":
		s.setNativeConversation(env, "CLAUDE_CONFIG_DIR")
	case "codex":
		s.setNativeConversation(env, "CODEX_HOME")
	case antigravityAgentKind:
		// agy keeps its conversations under ~/.gemini, which no variable moves.
		s.setNativeConversation(env, "")
	case piAgentKind, quaverAgentKind:
		s.setNativeConversation(env, "PI_CODING_AGENT_DIR")
	}
	set("LEGATO_AGENT_ROLE", opt.Role)
	set("LEGATO_PARENT_TASK_ID", opt.ParentTaskID)
	set("LEGATO_SUBTASK_ID", opt.SubtaskID)
	return env
}

// setChimeraConversation names the Chimera session to start or resume. An
// ephemeral agent names no session, but one restarted resumes its own.
func (s *agentSpawn) setChimeraConversation(env map[string]string) {
	opt := s.opt
	resume := opt.SessionPolicy == "resume" && opt.ResumeSessionID != ""
	if opt.Ephemeral {
		if resume {
			env["LEGATO_CHIMERA_SESSION_ID"] = opt.ResumeSessionID
			env["LEGATO_CHIMERA_SESSION_EXISTS"] = "resume"
		}
		return
	}
	policy := opt.SessionPolicy
	if policy == "" {
		policy = "new"
	}
	env["LEGATO_CHIMERA_SESSION_NAME"] = s.agentKey
	// For resume, pass the real hook-captured Chimera session ID so
	// LaunchCommand emits --session <realID>. For new sessions with no
	// prior history (first creation), pass the task ID so Chimera creates
	// a deterministic session. For new sessions with prior history, omit
	// the ID entirely so Chimera generates a random one (collision-safe).
	if resume {
		env["LEGATO_CHIMERA_SESSION_ID"] = opt.ResumeSessionID
	} else if policy == "new" && opt.ResumeSessionID == "" {
		env["LEGATO_CHIMERA_SESSION_ID"] = s.agentKey
	}
	env["LEGATO_CHIMERA_SESSION_EXISTS"] = policy
}

// setNativeConversation says which Claude Code or Codex conversation to
// resume, and the folder it is kept in.
func (s *agentSpawn) setNativeConversation(env map[string]string, storageKey string) {
	opt := s.opt
	if opt.Ephemeral && opt.SessionPolicy != "resume" {
		return
	}
	env["LEGATO_SESSION_POLICY"] = opt.SessionPolicy
	if opt.SessionPolicy != "resume" {
		return
	}
	env["LEGATO_RESUME_SESSION_ID"] = opt.ResumeSessionID
	if opt.ResumeStorageDir != "" && storageKey != "" {
		env[storageKey] = opt.ResumeStorageDir
	}
}

// connect gives the session what it reaches its credentials and Legato
// through, which wins over what the session inherits. A credential
// environment that cannot be made refuses the spawn: it also sets empty the
// host's variables that unlock Legato's secrets (HiddenEnv).
func (s *agentSpawn) connect(ctx context.Context) error {
	// Credential channels: placeholder keys, the proxy's address and the
	// session's own SSH agent.
	// A blind agent has none: nothing it does needs them (LEG-762).
	if provider := s.a.credentialEnv(); provider != nil && !s.opt.Blind {
		env, err := provider.SessionEnv(ctx, s.taskID, s.executionID)
		if err != nil {
			return fmt.Errorf("the credential environment for %s: %w", s.taskID, err)
		}
		s.addEnv(env)
	}
	// The host broker, which agent-side processes ask instead of the store.
	s.brokerMissing = ErrSandboxNoBroker
	if provider := s.a.brokerSessionEnv(); provider != nil {
		env, err := provider.SessionEnv(ctx, s.taskID, s.executionID)
		if err != nil {
			log.Printf("broker: session environment for %s: %v", s.taskID, err)
			s.brokerMissing = fmt.Errorf("%w: %v", ErrSandboxNoBroker, err)
		} else {
			s.brokerMissing = nil
		}
		s.addEnv(env)
	}
	return nil
}

// useAccount points the session at its Claude account and refuses settings
// that would sign it in as another.
func (s *agentSpawn) useAccount() error {
	if err := applyAccountEnvironment(s.env, s.account); err != nil {
		return err
	}
	args := slices.Clone(s.opt.LaunchArgs)
	if configured, ok := s.adapter.(interface{ LaunchArguments(string) []string }); ok {
		args = append(args, configured.LaunchArguments(s.opt.Tier)...)
	}
	if err := validateNamedAccountAuth(s.account, s.workDir, args); err != nil {
		return err
	}
	if s.account != nil && s.account.Account != "" && s.a.claudeManagedSettingsDir != "" {
		return validateNamedAccountManagedSettings(s.a.claudeManagedSettingsDir)
	}
	return nil
}

// giveCapabilities copies skills and managed hooks for this execution where
// its tool finds them. A managed hook's resources and required paths are
// mounted for its hook, never attached to the execution or named in the
// launch prompt.
func (s *agentSpawn) giveCapabilities(ctx context.Context) {
	opt := s.opt
	// A blind agent is given none: a skill or a hook could carry context in
	// (LEG-762).
	if opt.Blind {
		return
	}
	req := CapabilityRequest{TaskID: s.taskID, ExecutionID: s.executionID, AgentKind: s.agentKind, Role: opt.Role, Slot: s.slot, WorkDir: s.workDir,
		Repository: repositoryOfKey(s.repositoryKey), ReadOnly: opt.ReadOnlyCheckout, Reeve: s.reeve, HandoffPurpose: s.a.handoffPurpose(ctx, s.taskID, s.named, opt),
		HooksOff: slices.Clone(opt.HooksOff), ChosenHooksOff: slices.Clone(opt.ChosenHooksOff)}
	req.WorkflowRunID, req.WorkflowAttemptID, req.WorkflowStepID = spawnWorkflowStep(opt)
	s.hookMounts = s.a.giveCapabilities(ctx, req, s.adapter, s.env)
}

// writeChimeraSecret writes the bootstrap secret, which is read by the launch
// command and is never in tmux's environment.
func (s *agentSpawn) writeChimeraSecret() error {
	if s.agentKind != "chimera" {
		return nil
	}
	dir, err := swarm.AgentDir(s.agentKey)
	if err != nil {
		return fmt.Errorf("locating Chimera secret folder: %w", err)
	}
	privateDir, err := os.MkdirTemp(dir, "chimera-launch-")
	if err != nil {
		return fmt.Errorf("creating Chimera secret folder: %w", err)
	}
	random := make([]byte, 32)
	if _, err := rand.Read(random); err != nil {
		return fmt.Errorf("generating Chimera secret: %w", err)
	}
	s.chimeraSecret = hex.EncodeToString(random)
	s.chimeraSecretPath = filepath.Join(privateDir, "server-secret")
	if err := os.WriteFile(s.chimeraSecretPath, []byte(s.chimeraSecret), 0600); err != nil {
		return fmt.Errorf("writing Chimera secret: %w", err)
	}
	s.env["LEGATO_CHIMERA_SECRET_FILE"] = s.chimeraSecretPath
	return nil
}
