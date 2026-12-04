import type { ReactNode, RefObject } from "react"
import { useServer } from "../../hooks/useServer"
import type { AgentInfo } from "../../lib/agentWire"
import type { AgentMenuEntry } from "../../lib/agentMenu"
import type { PromptBarHandle } from "../PromptBar"
import { BackToWorkflow } from "../AgentChatHeader"
import { SwarmCommandCenter } from "../SwarmCommandCenter"
import { AgentSession, type SessionSide } from "./AgentSession"
import { TerminalComposer, TerminalHeader } from "./TerminalSession"
import type { AgentTerminal } from "./useAgentTerminal"
import type { usePanePrompt } from "./usePanePrompt"
import type { SelectedControls } from "./useSelectedControls"
import type { useSwarmInView } from "./useSwarmInView"

const columnClass = "relative flex min-h-0 min-w-0 flex-1 flex-col"

export interface AgentColumnProps {
  selectedId: string | null
  agent: AgentInfo | undefined
  workflowRun?: string
  mobile: boolean
  swarm: ReturnType<typeof useSwarmInView>
  // What the swarm's command center draws, and where its clicks go.
  center: { agents: AgentInfo[]; onSelect: (taskId: string) => void; onOpenSingle: (taskId: string) => void; renderParticipant: (agent: AgentInfo) => ReactNode }
  terminal: AgentTerminal
  promptBarRef: RefObject<PromptBarHandle | null>
  session: { controls: SelectedControls; side: SessionSide; resyncRef: RefObject<(() => void) | null>; voiceEnabled: boolean }
  menu: { entries: AgentMenuEntry[]; upgradeError: string }
  composer: { prompt: ReturnType<typeof usePanePrompt>; connected: boolean; onSubmitMessage: (content: string) => boolean }
}

// The middle of the Agents page: the selected agent's session, or its swarm's
// command center, with a terminal's header above and message box below when
// the agent is driven through its terminal.
export function AgentColumn({ selectedId, agent, workflowRun, mobile, swarm, center, terminal, promptBarRef, session, menu, composer }: AgentColumnProps) {
  const { baseUrl } = useServer()
  // An agent's header holds the way back to the run; a swarm has none.
  const back = workflowRun && (swarm.shown || !agent) && <BackToWorkflow runId={workflowRun} line />
  if (!selectedId) {
    return (
      <div className={columnClass}>
        {back}
        <div className="flex flex-1 items-center justify-center">
          <p className="text-lw-text-2">Select an agent to view output</p>
        </div>
      </div>
    )
  }
  const native = Boolean(agent?.has_chimera_endpoint)
  const swarmParent = swarm.shown ? swarm.parentId : null
  return (
    <div className={columnClass}>
      {back}
      {!swarm.shown && agent && !native && (
        <TerminalHeader
          agent={agent}
          baseUrl={baseUrl}
          pullRequest={session.side.pullRequest}
          panels={session.side.panels}
          menu={menu.entries}
          upgradeError={menu.upgradeError}
          workflowRun={workflowRun}
        />
      )}
      <div className="relative flex min-h-0 min-w-0 flex-1 overflow-hidden">
        {swarmParent ? (
          <SwarmCommandCenter
            parentId={swarmParent}
            agents={center.agents}
            status={swarm.status}
            focusedId={selectedId}
            mobile={mobile}
            onFocus={center.onSelect}
            onOpenSingle={center.onOpenSingle}
            renderParticipant={center.renderParticipant}
          />
        ) : (
          <AgentSession
            selectedId={selectedId}
            agent={agent}
            controls={session.controls}
            side={session.side}
            resyncRef={session.resyncRef}
            voiceEnabled={session.voiceEnabled}
            workflowRun={workflowRun}
            terminalAttach={terminal.attach}
          />
        )}
        {terminal.glitch.glitching && !native && (
          <div className="terminal-glitch-overlay" aria-hidden="true" />
        )}
      </div>
      {!native && (
        <TerminalComposer
          ref={promptBarRef}
          selectedId={selectedId}
          agent={agent}
          mobile={mobile}
          swarm={swarm.shown}
          controls={session.controls}
          prompt={composer.prompt}
          panels={session.side.panels}
          connected={composer.connected}
          voiceEnabled={session.voiceEnabled}
          onSendKeys={terminal.sendKeys}
          onSubmitMessage={composer.onSubmitMessage}
          onRefresh={terminal.refresh}
        />
      )}
    </div>
  )
}
