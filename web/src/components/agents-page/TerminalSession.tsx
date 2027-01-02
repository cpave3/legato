import type { Ref } from "react"
import type { AgentInfo } from "../../lib/agentWire"
import type { AgentMenuEntry } from "../../lib/agentMenu"
import { AgentChatHeader, type SidePanelsProps } from "../AgentChatHeader"
import { PromptBar, type PromptBarHandle } from "../PromptBar"
import { ReeveStatus } from "../ReeveEntry"
import { TerminalKeys } from "../TerminalKeys"
import { isOperatorShell } from "../../lib/operatorShell"
import { askReeveAbout, stageInfo, stateTime, terminalHeaderState } from "./agentHeader"
import type { SelectedControls } from "./useSelectedControls"
import type { usePanePrompt } from "./usePanePrompt"

// The header above a session driven through its terminal, which holds its
// side panels and its More actions menu.
export function TerminalHeader({ agent, baseUrl, pullRequest, panels, menu, upgradeError, workflowRun }: {
  agent: AgentInfo
  baseUrl: string
  pullRequest?: number
  panels: SidePanelsProps
  menu: AgentMenuEntry[]
  upgradeError: string
  workflowRun?: string
}) {
  // Your own shell is not an agent: no state, stage, panels or agent actions,
  // only Close shell (ShellButton).
  if (isOperatorShell(agent)) {
    return (
      <AgentChatHeader
        state="shell"
        title={agent.task_title || agent.task_id}
        taskId={agent.task_id}
        agentKind={agent.agent_kind}
        menu={[]}
        notes={agent.working_dir && <span className="truncate font-lw-mono" title={agent.working_dir}>{agent.working_dir}</span>}
      />
    )
  }
  return (
    <AgentChatHeader
      state={terminalHeaderState(agent.activity)}
      time={stateTime(agent)}
      gate={agent.hook_gate}
      title={agent.task_title || agent.task_id}
      taskId={agent.task_id}
      agentKind={agent.agent_kind}
      engram={agent.engram}
      pullRequest={pullRequest}
      panels={panels}
      menu={menu}
      stage={stageInfo(agent)}
      work={agent.work}
      backgroundJobs={agent.background_jobs}
      askReeve={askReeveAbout(agent)}
      workflowRun={workflowRun}
      notes={<>
        {agent.reeve && <ReeveStatus baseUrl={baseUrl} />}
        {upgradeError && <span role="alert" className="text-lw-error">{upgradeError}</span>}
      </>}
    />
  )
}

// Where a person types to a terminal session. On a desktop the terminal is
// the one place to type; the menu is in the header. A phone keeps the box,
// with the keys its keyboard lacks, and a swarm keeps it because it holds the
// menu there.
export function TerminalComposer({ ref, selectedId, agent, mobile, swarm, controls, prompt, panels, connected, voiceEnabled, onSendKeys, onSubmitMessage, onRefresh }: {
  ref: Ref<PromptBarHandle>
  selectedId: string
  agent: AgentInfo | undefined
  mobile: boolean
  swarm: boolean
  controls: SelectedControls
  prompt: ReturnType<typeof usePanePrompt>
  panels: SidePanelsProps
  connected: boolean
  voiceEnabled: boolean
  onSendKeys: (keys: string) => void
  onSubmitMessage: (content: string) => boolean
  onRefresh: () => void
}) {
  return (
    <>
      {mobile && <TerminalKeys onSendKeys={onSendKeys} />}
      {(mobile || swarm) && (
        <PromptBar
          ref={ref}
          promptState={prompt.shown}
          onSendKeys={onSendKeys}
          onSubmitMessage={onSubmitMessage}
          onDismissPrompt={prompt.dismiss}
          onDetectPrompt={prompt.detect}
          onDisconnect={controls.onDisconnect}
          onKill={controls.onKill}
          onReload={controls.onReload}
          switchSandbox={controls.switchSandbox}
          switchHostNetwork={controls.switchHostNetwork}
          switchAccount={controls.switchAccount}
          onShowInfo={controls.onShowInfo}
          onRefresh={onRefresh}
          onTogglePromptDetection={prompt.toggle}
          promptDetectionEnabled={prompt.enabled}
          agentId={selectedId}
          agentTitle={agent?.task_title}
          agentActivity={agent?.activity}
          agentCommand={agent?.command}
          agentKind={agent?.agent_kind}
          engram={agent?.engram}
          connected={connected}
          ntfyConfigured={controls.ntfyConfigured}
          notifyEnabled={controls.notifyEnabled}
          onToggleNotify={controls.onToggleNotify}
          voiceEnabled={voiceEnabled}
          onUpgradeChimera={controls.onUpgrade}
          panels={panels}
          menuInHeader={!swarm}
        />
      )}
    </>
  )
}
