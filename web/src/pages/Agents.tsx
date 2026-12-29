import { useCallback, useMemo, useRef, useState } from "react"
import { PreparingAgents } from "../components/PreparingAgents"
import { InterruptedAgents } from "../components/InterruptedAgents"
import { UsageStrip } from "../components/UsageStrip"
import { SessionHistoryLink } from "../components/SessionHistoryLink"
import { useWebSocket } from "../hooks/useWebSocket"
import type { AgentInfo, WSMessage } from "../lib/agentWire"
import { AgentSidebar } from "../components/AgentSidebar"
import { useAgentGroups } from "../components/agent-groups/useAgentGroups"
import { OtherSidePanel } from "../components/agents-page/OtherSidePanel"
import { OpenPluginModal } from "../components/agents-page/OpenPluginModal"
import type { PromptBarHandle } from "../components/PromptBar"
import { AgentPickerBar } from "../components/AgentSelect"
import { AgentSlotsProvider } from "../components/SlotTabs"
import { ReeveEntry } from "../components/ReeveEntry"
import { AgentArtifactPanel } from "../components/AgentArtifactPanel"
import { useServer } from "../hooks/useServer"
import { useAgentSelection } from "../hooks/useAgentSelection"
import { useSettings } from "../hooks/useSettings"
import { useAgentContexts } from "../hooks/useAgentContexts"
import { filterByStage } from "../lib/agentStage"
import { useStageFilter } from "../hooks/useStageFilter"
import { useTerminalMenu } from "../hooks/useTerminalMenu"
import { AgentColumn } from "../components/agents-page/AgentColumn"
import { ensembleMessage, pageSettings, streamedAgentIds } from "../components/agents-page/agentsPageParts"
import { EnsembleWithApprovals } from "../components/agents-page/EnsembleWithApprovals"
import { SpawnDialog, StartSwarmDialog } from "../components/agents-page/LaunchDialogs"
import { NoAgents } from "../components/agents-page/NoAgents"
import { PhoneListExtras } from "../components/agents-page/PhoneListExtras"
import { SidebarContextMenu } from "../components/agents-page/SidebarContextMenu"
import { SwarmEvents } from "../components/agents-page/SwarmEvents"
import { SwarmParticipant } from "../components/agents-page/SwarmParticipant"
import { useAgentActions } from "../components/agents-page/useAgentActions"
import { useAgentDialogs } from "../components/agents-page/useAgentDialogs"
import { useAgentFeed } from "../components/agents-page/useAgentFeed"
import { useAgentSwitchKeys, useEnsembleKey, useVoiceKeys } from "../components/agents-page/useAgentKeys"
import { useAgentTerminal } from "../components/agents-page/useAgentTerminal"
import { useAgentLink, useAgentsAddress } from "../components/agents-page/useAgentsAddress"
import { useDeselectEnded } from "../components/agents-page/useDeselectEnded"
import { useLaunch } from "../components/agents-page/useLaunch"
import { useMobile } from "../components/agents-page/useMobile"
import { usePanePrompt } from "../components/agents-page/usePanePrompt"
import { useSelectedControls } from "../components/agents-page/useSelectedControls"
import { useRelatedWork, useSidePanels } from "../components/agents-page/useSidePanels"
import { useStaleList } from "../components/agents-page/useStaleList"
import { useSwarmInView } from "../components/agents-page/useSwarmInView"
import { useTerminalMessages } from "../components/agents-page/useTerminalMessages"
import { useTerminalStreams } from "../components/agents-page/useTerminalStreams"

export function AgentsPage() {
  const { send, connected, lost, reconnect } = useWebSocket()
  const { baseUrl } = useServer()
  const { selectedAgentId: selectedId, setSelectedAgentId: setSelectedId } = useAgentSelection()
  const { workflowRun, graph, ensemble, graphFocus, showEnsemble, followLayout, groupFilter, setGroupFilter } = useAgentsAddress()
  const terminal = useAgentTerminal(selectedId, send)
  const promptBarRef = useRef<PromptBarHandle>(null)
  const { trigger: triggerGlitch } = terminal.glitch
  const [agentContextMenu, setAgentContextMenu] = useState<{
    agent: AgentInfo
    position: { x: number; y: number }
  } | null>(null)
  // The selected native agent's own refresh, for its entry in the context menu.
  const nativeResyncRef = useRef<(() => void) | null>(null)
  const settings = useSettings()
  const { ntfyConfigured, swarmEnabled, voiceEnabled, dockerInSandbox } = pageSettings(settings.data)

  const prompt = usePanePrompt(selectedId, send)
  const { hear: hearPrompt, hide: hidePrompt, allowDismissed: allowDismissedPrompts } = prompt
  // A message sent makes way for prompts to come, a dismissed one included.
  const messages = useTerminalMessages(selectedId, send, allowDismissedPrompts)
  const { hear: hearMessages } = messages
  const onMessage = useCallback((message: WSMessage) => {
    hearPrompt(message)
    hearMessages(message)
  }, [hearPrompt, hearMessages])
  const { agents, fetchAgents } = useAgentFeed(selectedId, onMessage)
  const contexts = useAgentContexts(agents)
  const stale = useStaleList(agents, lost, () => { reconnect(); void fetchAgents() })
  const link = useAgentLink(agents, setSelectedId)
  useVoiceKeys(Boolean(voiceEnabled && selectedId), promptBarRef)

  const actions = useAgentActions(fetchAgents, dockerInSandbox)
  const refreshAgents = useCallback(() => { void fetchAgents() }, [fetchAgents])
  const { dialogs, ...agentDialogs } = useAgentDialogs(agents, refreshAgents)

  const runningAgents = useMemo(() => agents.filter((a) => a.status === "running"), [agents])
  // The Reeve is pinned above the list, apart from its groups and numbers.
  const reeve = runningAgents.find((a) => a.reeve)
  const listedAgents = useMemo(() => runningAgents.filter((a) => !a.reeve), [runningAgents])
  const agentGroups = useAgentGroups({ agents: listedAgents, onChanged: refreshAgents })
  // The stage the list is filtered to; the number keys follow what it shows.
  const stageFilter = useStageFilter()
  const shownAgents = useMemo(() => filterByStage(listedAgents, stageFilter.stage), [listedAgents, stageFilter.stage])

  const selectedAgent = agents.find((a) => a.task_id === selectedId)
  const related = useRelatedWork(selectedId, selectedAgent)

  // Puts an agent in view, whose prompts are not those of the one before.
  const showAgent = useCallback((taskId: string) => {
    setSelectedId(taskId)
    hidePrompt()
  }, [setSelectedId, hidePrompt])
  const swarm = useSwarmInView({ selectedId, selectedAgent, runningAgents, conductorFallback: showAgent })
  const { conductor, setSingle } = swarm
  const launch = useLaunch(swarm.parentId, swarmEnabled)

  const handleSelect = useCallback((taskId: string) => {
    setSingle(false)
    showAgent(taskId)
    allowDismissedPrompts()
  }, [setSingle, showAgent, allowDismissedPrompts])

  const handleDisconnect = useCallback(() => {
    setSelectedId(null)
    hidePrompt()
    allowDismissedPrompts()
  }, [setSelectedId, hidePrompt, allowDismissedPrompts])
  useDeselectEnded(selectedId, selectedAgent, conductor, handleDisconnect)

  const handleOpenSingle = (taskId: string) => {
    setSingle(true)
    showAgent(taskId)
  }

  const streamedIds = useMemo(
    () => streamedAgentIds({ agents, selectedId, conductorId: conductor?.task_id, swarmShown: swarm.shown, ensemble }),
    [agents, conductor?.task_id, ensemble, selectedId, swarm.shown],
  )
  useTerminalStreams(streamedIds)

  const switchTo = useCallback((taskId: string) => {
    handleSelect(taskId)
    triggerGlitch()
  }, [handleSelect, triggerGlitch])
  const modifierHeld = useAgentSwitchKeys({ agents: shownAgents, slotAgents: runningAgents, listOrder: agentGroups.listOrder, selectedId, onSwitch: switchTo })

  const isMobile = useMobile()
  const side = useSidePanels({ selectedId, agent: selectedAgent, swarmInView: Boolean(swarm.parentId), related, link })
  const { artifacts, panels } = side

  const dialogsFor = { rename: agentDialogs.rename, info: agentDialogs.info, move: agentGroups.openMove }
  const controls = useSelectedControls({
    selectedId,
    agent: selectedAgent,
    actions,
    dialogs: dialogsFor,
    ntfyConfigured,
    onDisconnect: handleDisconnect,
  })
  // The More actions menu of a session driven through its terminal, in the
  // header above it.
  const terminalMenu = useTerminalMenu({
    ...controls,
    agentKind: selectedAgent?.agent_kind,
    onUpgradeChimera: controls.onUpgrade,
    onRefresh: terminal.refresh,
    onDetectPrompt: prompt.detect,
    onTogglePromptDetection: prompt.toggle,
    promptDetectionEnabled: prompt.enabled,
  })

  useEnsembleKey(runningAgents.length > 0, ensemble, showEnsemble)

  if (runningAgents.length === 0) {
    return (
      <div className="flex min-h-0 flex-1 flex-col">
        <NoAgents mobile={isMobile} onSpawn={launch.spawn} onStartSwarm={launch.startSwarm} />
        <SpawnDialog launch={launch} onSpawned={fetchAgents} />
        <StartSwarmDialog launch={launch} />
      </div>
    )
  }

  if (ensemble) {
    return (
      <div className="flex h-full flex-col overflow-hidden">
        <EnsembleWithApprovals
          agents={runningAgents}
          onOpen={(taskId) => {
            handleSelect(taskId)
            showEnsemble(false)
          }}
          onSpawn={launch.spawn}
          onShowList={() => showEnsemble(false)}
          layout={graph ? "graph" : undefined}
          onLayout={followLayout}
          groupFilter={groupFilter}
          onGroupFilter={setGroupFilter}
          graphFocus={graphFocus}
          stageFilter={stageFilter.stage}
          onStageFilter={stageFilter.setStage}
          contexts={contexts}
          onSend={(taskId, content) => send(ensembleMessage(runningAgents, taskId, content))}
        />
        <SpawnDialog launch={launch} onSpawned={fetchAgents} />
      </div>
    )
  }

  const reeveSelected = Boolean(selectedAgent?.reeve)
  const sessionSide = { panels, onOpenUIItem: artifacts.openItem, pullRequest: related.pullRequest }
  const renderParticipant = (agent: AgentInfo) => (
    <SwarmParticipant agent={agent} focused={agent.task_id === selectedId} side={sessionSide} onGlitch={triggerGlitch} promptBarRef={promptBarRef} onSelect={handleSelect} dialogs={agentDialogs} />
  )

  return (
    <AgentSlotsProvider agents={runningAgents} onSelect={handleSelect}>
    <div className="flex h-full flex-col overflow-hidden md:flex-row">
      {isMobile ? (
        <AgentPickerBar
          onMoveToGroup={agentGroups.openMove}
          agents={runningAgents}
          selectedId={selectedId}
          onSelect={handleSelect}
          grouping={agentGroups.grouping}
          // No Stage filter on a phone: its list shows every agent (LEG-770).
          reeve={<ReeveEntry baseUrl={baseUrl} compact agent={reeve} selected={reeveSelected} onSelect={handleSelect} />}
          onEnsemble={() => showEnsemble(true)}
          onSpawn={launch.spawn}
          usage={<UsageStrip compact />}
        />
      ) : (
        <AgentSidebar
          agents={runningAgents}
          selectedId={selectedId}
          onSelect={handleSelect}
          onSpawn={launch.spawn}
          onStartSwarm={launch.startSwarm}
          onShowEnsemble={() => showEnsemble(true)}
          onAgentContextMenu={(agent, position) => setAgentContextMenu({ agent, position })}
          modifierHeld={modifierHeld}
          unseenArtifacts={artifacts.unseen}
          contexts={contexts}
          grouping={agentGroups.grouping}
          bulkMove={agentGroups.bulkMove}
          stageFilter={stageFilter.stage}
          onStageFilter={stageFilter.setStage}
          stale={stale}
          preparing={<><InterruptedAgents /><PreparingAgents /><SessionHistoryLink /></>}
          reeve={<ReeveEntry baseUrl={baseUrl} compact agent={reeve} selected={reeveSelected} onSelect={handleSelect} />}
          usage={<UsageStrip line className="px-2 pb-1" />}
        />
      )}
      {isMobile && <PhoneListExtras selectedId={selectedId} />}

      <AgentColumn
        selectedId={selectedId}
        agent={selectedAgent}
        workflowRun={workflowRun}
        mobile={isMobile}
        swarm={swarm}
        center={{ agents: runningAgents, onSelect: handleSelect, onOpenSingle: handleOpenSingle, renderParticipant }}
        terminal={terminal}
        promptBarRef={promptBarRef}
        session={{ controls, side: sessionSide, resyncRef: nativeResyncRef, voiceEnabled }}
        menu={terminalMenu}
        composer={{ prompt, connected, onSubmitMessage: messages.submit }}
      />

      {selectedId && artifacts.open && (
        <AgentArtifactPanel
          agentId={selectedId}
          focus={artifacts.focus}
          onFocus={artifacts.openItem}
          onClose={artifacts.close}
          mobile={side.sheet}
        />
      )}
      <OtherSidePanel agentId={selectedId} agent={selectedAgent} related={related} side={side} onOpenAgent={handleSelect} />
      <OpenPluginModal agentId={selectedId} agent={selectedAgent} plugins={side.plugins} />

      {agentContextMenu && (
        <SidebarContextMenu
          {...agentContextMenu}
          selected={agentContextMenu.agent.task_id === selectedId}
          terminalMenu={terminalMenu.entries}
          actions={actions}
          dialogs={dialogsFor}
          ntfyConfigured={ntfyConfigured}
          resync={nativeResyncRef}
          onDisconnect={handleDisconnect}
          onClose={() => setAgentContextMenu(null)}
        />
      )}
      {dialogs}
      {actions.confirmDialog}
      {actions.accountDialog}
      {agentGroups.dialogs}

      {swarm.parentId && <SwarmEvents parentId={swarm.parentId} mobile={isMobile} />}

      <SpawnDialog launch={launch} onSpawned={fetchAgents} />
      <StartSwarmDialog launch={launch} onStarted={swarm.refresh} />
    </div>
    </AgentSlotsProvider>
  )
}
