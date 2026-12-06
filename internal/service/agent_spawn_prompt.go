package service

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/cpave3/legato/internal/engine/swarm"
)

// isSwarm says whether the agent takes part in a swarm: a role or a parent
// task is set.
func (s *agentSpawn) isSwarm() bool { return s.opt.Role != "" || s.opt.ParentTaskID != "" }

// ownPrompt says whether the caller gave the whole launch prompt.
func (s *agentSpawn) ownPrompt() bool { return s.opt.LaunchPrompt != "" }

// takesStanding says whether the launch prompt gets the standing sections
// (reviews, stage, guidance, learning): a resumed native conversation takes
// no launch prompt, and a caller's own prompt is left as it is.
func (s *agentSpawn) takesStanding() bool { return !s.nativeResume && !s.ownPrompt() }

// resumesConversation says whether the launch resumes a conversation, which
// takes no launch prompt (Claude Code and Codex drop it, and Chimera's
// --session launch does not pass --prompt).
func (s *agentSpawn) resumesConversation() bool {
	return s.nativeResume || (s.opt.SessionPolicy == "resume" && s.agentKind == "chimera")
}

// preparePrompts composes the launch prompt, the brief and the first message,
// and writes them to per-agent files under ~/.legato/agents/<agent>/. The
// launch command receives their paths in the environment, so multi-line and
// quoted content never has to traverse shell escaping.
func (s *agentSpawn) preparePrompts(ctx context.Context) error {
	prompt, err := s.launchPrompt(ctx)
	if err != nil {
		return err
	}
	assignment := s.opt.Brief
	if s.opt.Assignment != "" {
		assignment = s.opt.Assignment
		prompt = s.withAssignment(prompt)
	}
	packet := s.engramPacket()
	missing := s.engramMissing()
	prompt = joinPromptSections(missing, packet, prompt)
	s.writePromptFiles(prompt, assignment)

	s.firstMessage = strings.TrimSpace(s.opt.Prompt)
	if s.resumesConversation() {
		// A freshly booted engram's packet is the conversation's first
		// message; one kept from before has had it.
		if s.engram.booted() && s.engram.resumed {
			packet = ""
		}
		s.firstMessage = joinPromptSections(missing, packet, s.firstMessage)
	}
	s.writeFirstMessage()
	return nil
}

// launchPrompt is the system prompt the launch injects, empty for none.
func (s *agentSpawn) launchPrompt(ctx context.Context) (string, error) {
	// A blind agent is told its caller's prompt and nothing else: no peers,
	// tools guidance, resources, repository guidance or learnings (LEG-762).
	if s.opt.Blind {
		return s.opt.LaunchPrompt, nil
	}
	prompt := s.withTools(ctx, s.withPeers(s.basePrompt()))
	if err := s.findRepository(ctx); err != nil {
		return "", err
	}
	s.findResources(ctx)
	prompt = joinPromptSections(prompt, resourcesPrompt(s.resources), s.clone.prompt(s.workDir))
	if s.nativeResume {
		prompt = ""
	}
	if !s.takesStanding() {
		return prompt, nil
	}
	prompt = joinPromptSections(prompt, s.reviewsSection())
	// An agent that launches with a prompt is asked to report its stage. A
	// reviewer slot only ever reviews, the Reeve (its own prompt) has no
	// stage, and a swarm's stages come from the swarm's own milestones.
	if prompt != "" && !s.named && !s.isSwarm() {
		prompt = joinPromptSections(prompt, stagePrompt)
	}
	prompt = joinPromptSections(prompt, s.repositorySections(ctx))
	learned, err := s.learnedSection(ctx)
	if err != nil {
		return "", err
	}
	return joinPromptSections(prompt, learned), nil
}

// basePrompt is the prompt the launch starts from. Swarm participants get the
// role system prompt with the adapter preamble; plain and ephemeral spawns
// get a general standalone prompt, so the agent doesn't mistake itself for a
// swarm worker.
func (s *agentSpawn) basePrompt() string {
	switch {
	case s.isSwarm():
		return rolePromptForAdapter(s.adapter, s.opt.Role)
	case s.ownPrompt():
		return s.opt.LaunchPrompt
	default:
		return generalPromptForAdapter(s.adapter)
	}
}

// withPeers adds the worktree's peers to a prompt. A session with no prompt
// gets them as a message instead.
func (s *agentSpawn) withPeers(prompt string) string {
	if len(s.launchPeers) == 0 || prompt == "" {
		return prompt
	}
	s.peersInPrompt = true
	return joinPromptSections(prompt, peerCoordinationContext(s.launchPeers))
}

// withTools adds the guidance about Legato's tools. It comes after the peer
// decision, so that a session whose only launch prompt is this guidance still
// gets its peers as a message. The knowledge guidance follows it.
func (s *agentSpawn) withTools(ctx context.Context, prompt string) string {
	if tp, ok := s.adapter.(BranchToolsPromptAdapter); ok && s.opt.Branches.Base != "" {
		prompt = joinPromptSections(prompt, tp.ToolsPromptFor(s.opt.Branches.Base, s.opt.Branches.Given, s.opt.Branches.Granted))
	} else if tp, ok := s.adapter.(ToolsPromptAdapter); ok {
		prompt = joinPromptSections(prompt, tp.ToolsPrompt())
	}
	return joinPromptSections(prompt, s.knowledgeSection(ctx))
}

// knowledgeSection is the knowledge guidance for an agent tool that takes
// it in the launch prompt (LEG-841), read now so a knowledge base saved
// while Legato runs reaches the next spawn. A blind spawn never comes here.
func (s *agentSpawn) knowledgeSection(ctx context.Context) string {
	kp, ok := s.adapter.(KnowledgePromptAdapter)
	if !ok || s.a.knowledgeGuidance == nil || s.opt.Blind || !kp.KnowledgeInLaunchPrompt() {
		return ""
	}
	return s.a.knowledgeGuidance(ctx)
}

// promptNeedsProject says whether the launch prompt depends on the project
// the agent works in.
func (s *agentSpawn) promptNeedsProject() bool {
	a := s.a
	return (a.learning != nil || a.guidance != nil || a.prModes != nil) && s.adapter != nil && s.takesStanding()
}

// findRepository finds the repository the agent works in, when something
// asks. A failure stops the spawn only when the prompt depends on it.
func (s *agentSpawn) findRepository(ctx context.Context) error {
	needed := s.promptNeedsProject()
	if !needed && !s.a.needsRepositoryKey() {
		return nil
	}
	key, err := s.a.spawnProjectKey(ctx, s.taskID, s.workDir, s.cloneRepo)
	if err != nil && needed {
		return err
	}
	s.repositoryKey = key
	return nil
}

// findResources settles the resources the agent is given: those chosen, then
// the repository's own (agents.repository_resources), for every kind of
// agent, worked out again at each spawn.
func (s *agentSpawn) findResources(ctx context.Context) {
	if repo, ok := strings.CutPrefix(s.repositoryKey, "repo:"); ok && s.a.repoResources != nil {
		given, err := s.a.repoResources.ResourcesForRepository(ctx, repo)
		// codeeval-ignore lost-errors/log-and-continue: the agent starts without the repository's resources, the safe side (they grant access); the next spawn reads them again
		if err != nil {
			log.Printf("reading the resources of %s: %v", repo, err)
		}
		_, s.repoResources = mergeResources(s.opt.Resources, given)
	}
	s.resources = usableResources(append(append([]Resource(nil), s.opt.Resources...), s.repoResources...))
}

// reviewsSection says how reviews stand. With reviews on, an adapter whose
// agents learn of them only from here (Claude Code, Codex) is told; swarm
// workers never review.
func (s *agentSpawn) reviewsSection() string {
	a := s.a
	if a.reviewsOff {
		return reviewsOffPrompt
	}
	rp, ok := s.adapter.(ReviewsPromptAdapter)
	if !ok || !rp.NeedsReviewsPrompt() || s.isSwarm() {
		return ""
	}
	if a.hasSkill != nil && !a.hasSkill(reviewSkill) {
		return ""
	}
	if a.briefDefault && s.opt.WorkflowRunID != "" {
		return reviewsBriefPrompt
	}
	return reviewsOnPrompt
}

// repositorySections are the repository's guidance and its pull request mode.
func (s *agentSpawn) repositorySections(ctx context.Context) string {
	repo, ok := strings.CutPrefix(s.repositoryKey, "repo:")
	if !ok || !s.promptNeedsProject() {
		return ""
	}
	guidance, mode := "", ""
	if s.a.guidance != nil {
		text, err := s.a.guidance.GuidanceFor(ctx, repo)
		// codeeval-ignore lost-errors/log-and-continue: the agent starts without the repository's guidance in its prompt; the next spawn reads it again
		if err != nil {
			log.Printf("reading the guidance for %s: %v", repo, err)
		}
		guidance = repositoryGuidancePrompt(repo, text)
	}
	if s.a.prModes != nil {
		mode = pullRequestModePrompt(repo, s.a.prModes.PullRequestMode(ctx, repo))
	}
	return joinPromptSections(guidance, mode)
}

// learnedSection is what Legato has learned that applies to this agent.
func (s *agentSpawn) learnedSection(ctx context.Context) (string, error) {
	a := s.a
	if a.learning == nil || s.adapter == nil {
		return "", nil
	}
	compiled, err := a.learning.CompileLearningPrompt(ctx, LearningPromptCompileInput{
		TaskID: s.taskID, Adapter: s.agentKind, Role: s.opt.Role, ProjectKey: s.repositoryKey,
		MaxItems: a.learningMaxItems, MaxBytes: a.learningMaxBytes,
	})
	if err != nil {
		return "", fmt.Errorf("compiling learning prompt: %w", err)
	}
	s.promptManifestID = compiled.Manifest.ID
	return compiled.Rendered, nil
}

// withAssignment keeps the assignment distinct in the brief while ensuring
// self-kickoff launches receive it in their first turn alongside standing
// context.
func (s *agentSpawn) withAssignment(prompt string) string {
	if s.selfKickoff() {
		return joinPromptSections(prompt, "## Assignment\n"+s.opt.Assignment)
	}
	if prompt == "" {
		return s.opt.Assignment
	}
	return prompt
}

// selfKickoff says whether the launch command already is the agent's first
// turn (Chimera's --prompt).
func (s *agentSpawn) selfKickoff() bool {
	k, ok := s.adapter.(LaunchSelfKickoff)
	return ok && k.LaunchIsSelfKickoff()
}

// engramPacket is the section for the packet of the engram that booted.
func (s *agentSpawn) engramPacket() string {
	if !s.engram.booted() || s.engram.Packet == "" {
		return ""
	}
	return EngramPromptSection(s.engram.name, s.engram.Packet)
}

// engramMissing is what the caller says of the engram that did not boot.
func (s *agentSpawn) engramMissing() string {
	if s.engram == nil || s.engram.booted() || s.opt.EngramMissing == nil {
		return ""
	}
	return s.opt.EngramMissing(s.engram.failed)
}

// writePromptFiles writes the launch prompt and the brief. It is not fatal
// for it to fail: the adapter's LaunchCommand sees no LEGATO_*_FILE and skips
// auto-launch.
func (s *agentSpawn) writePromptFiles(prompt, assignment string) {
	if prompt == "" && assignment == "" {
		return
	}
	rolePath, briefPath, err := writeAgentPromptFiles(s.agentKey, prompt, assignment)
	if err != nil {
		log.Printf("writing agent prompt files for %s: %v", s.taskID, err)
		return
	}
	if rolePath != "" {
		s.env["LEGATO_ROLE_PROMPT_FILE"] = rolePath
	}
	if briefPath != "" {
		s.env["LEGATO_BRIEF_FILE"] = briefPath
	}
}

// writeFirstMessage writes a first message of more than one line, which
// reaches a terminal agent as a file it is told to read; the pane takes one
// line.
func (s *agentSpawn) writeFirstMessage() {
	if !strings.ContainsAny(s.firstMessage, "\n\r\"") {
		return
	}
	dir, err := swarm.AgentDir(s.agentKey)
	if err != nil {
		log.Printf("writing the prompt of %s: %v", s.taskID, err)
		return
	}
	path := filepath.Join(dir, "prompt.md")
	if err := os.WriteFile(path, []byte(s.firstMessage+"\n"), 0o600); err != nil {
		log.Printf("writing the prompt of %s: %v", s.taskID, err)
		return
	}
	s.env["LEGATO_PROMPT_FILE"] = path
}
