import type { RefObject } from "react"
import type { AgentInfo } from "../../lib/agentWire"
import { NativeAgentPanel } from "../NativeAgentPanel"
import type { PromptBarHandle } from "../PromptBar"
import { TerminalPanel } from "../TerminalPanel"
import { nativePanelFacts } from "./agentHeader"
import type { SessionSide } from "./AgentSession"

// One of the swarm's agents in the command center; the one in focus has what
// its own view has.
export function SwarmParticipant({ agent, focused, side, onGlitch, promptBarRef, onSelect, dialogs }: {
  agent: AgentInfo
  focused: boolean
  side: SessionSide
  onGlitch: () => void
  promptBarRef: RefObject<PromptBarHandle | null>
  onSelect: (taskId: string) => void
  dialogs: { rename: (agent: AgentInfo) => void; info: (agent: AgentInfo) => void }
}) {
  if (!agent.has_chimera_endpoint) {
    return (
      <TerminalPanel agentId={agent.task_id} onGlitch={onGlitch} onClickTerminal={() => {
        onSelect(agent.task_id)
        promptBarRef.current?.focus()
      }} />
    )
  }
  return (
    <NativeAgentPanel
      key={agent.task_id}
      {...nativePanelFacts(agent)}
      {...(focused ? side : {})}
      composerEnabled={focused}
      onRename={() => dialogs.rename(agent)}
      onShowInfo={() => dialogs.info(agent)}
    />
  )
}
