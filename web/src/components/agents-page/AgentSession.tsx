import type { ReactNode, RefObject } from "react"
import type { AgentInfo } from "../../lib/agentWire"
import { LiveTerminal } from "../LiveTerminal"
import { NativeAgentPanel } from "../NativeAgentPanel"
import type { SidePanelsProps } from "../AgentChatHeader"
import { nativePanelFacts } from "./agentHeader"
import type { SelectedControls } from "./useSelectedControls"

// What a native panel shows beside its conversation.
export type SessionSide = { panels: SidePanelsProps; onOpenUIItem: (itemId: string, revision: number) => void; pullRequest?: number }

// The selected agent on its own: its native panel, or its terminal.
export function AgentSession({ selectedId, agent, controls, side, resyncRef, voiceEnabled, workflowRun, terminalAttach }: {
  selectedId: string
  agent: AgentInfo | undefined
  controls: SelectedControls
  side: SessionSide
  resyncRef: RefObject<(() => void) | null>
  voiceEnabled: boolean
  workflowRun?: string
  // Counts the terminal's reconnects.
  terminalAttach: number
}): ReactNode {
  if (!agent?.has_chimera_endpoint) return <LiveTerminal key={`${selectedId}:${terminalAttach}`} agentId={selectedId} />
  return (
    <NativeAgentPanel
      key={selectedId}
      {...nativePanelFacts(agent)}
      {...side}
      onKill={controls.onKill}
      onRename={controls.onRename}
      onShowInfo={controls.onShowInfo}
      onMoveToGroup={controls.onMoveToGroup}
      resyncRef={resyncRef}
      onReload={controls.onReload}
      switchSandbox={controls.switchSandbox}
      switchHostNetwork={controls.switchHostNetwork}
      switchAccount={controls.switchAccount}
      onDisconnect={controls.onDisconnect}
      onDowngradeChimera={controls.onDowngrade}
      ntfyConfigured={controls.ntfyConfigured}
      notifyEnabled={controls.notifyEnabled}
      onToggleNotify={controls.onToggleNotify}
      voiceEnabled={voiceEnabled}
      workflowRun={workflowRun}
    />
  )
}
