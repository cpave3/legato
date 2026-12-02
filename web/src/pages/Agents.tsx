import { useState, useEffect, useCallback, useRef, useMemo } from "react"
import { PreparingAgents } from "../components/PreparingAgents"
import { InterruptedAgents } from "../components/InterruptedAgents"
import { UsageStrip } from "../components/UsageStrip"
import { SessionHistoryLink } from "../components/SessionHistoryLink"
import { useWebSocket } from "../hooks/useWebSocket"
import type { AgentInfo, WSMessage } from "../lib/agentWire"
import { AgentSidebar } from "../components/AgentSidebar"
import { useAgentGroups } from "../components/agent-groups/useAgentGroups"
import { TerminalPanel } from "../components/TerminalPanel"
import { NativeAgentPanel } from "../components/NativeAgentPanel"
import { OtherSidePanel } from "../components/agents-page/OtherSidePanel"
import { OpenPluginModal } from "../components/agents-page/OpenPluginModal"
import type { PromptBarHandle } from "../components/PromptBar"
import { StartSwarmModal } from "../components/StartSwarmModal"
import { SpawnEphemeralModal } from "../components/SpawnEphemeralModal"
import { SwarmCommandCenter } from "../components/SwarmCommandCenter"
import { AgentPickerBar } from "../components/AgentSelect"
import { AgentSlotsProvider, SlotTabs } from "../components/SlotTabs"
import { ReeveEntry } from "../components/ReeveEntry"
import { AgentArtifactPanel } from "../components/AgentArtifactPanel"
import { useServer } from "../hooks/useServer"
import { useAgentSelection } from "../hooks/useAgentSelection"
import { useSettings } from "../hooks/useSettings"
import { useAgentContexts } from "../hooks/useAgentContexts"
import { filterByStage } from "../lib/agentStage"
import { useStageFilter } from "../hooks/useStageFilter"
import { BackToWorkflow } from "../components/AgentChatHeader"
import { useTerminalMenu } from "../hooks/useTerminalMenu"
import { AgentSession } from "../components/agents-page/AgentSession"
import { nativePanelFacts } from "../components/agents-page/agentHeader"
import { EnsembleWithApprovals } from "../components/agents-page/EnsembleWithApprovals"
import { NoAgents } from "../components/agents-page/NoAgents"
import { SidebarContextMenu } from "../components/agents-page/SidebarContextMenu"
import { SwarmEvents } from "../components/agents-page/SwarmEvents"
import { TerminalComposer, TerminalHeader } from "../components/agents-page/TerminalSession"
import { useAgentActions } from "../components/agents-page/useAgentActions"
import { useAgentDialogs } from "../components/agents-page/useAgentDialogs"
import { useAgentFeed } from "../components/agents-page/useAgentFeed"
import { useAgentSwitchKeys, useEnsembleKey, useVoiceKeys } from "../components/agents-page/useAgentKeys"
import { useAgentLink, useAgentsAddress } from "../components/agents-page/useAgentsAddress"
import { useGlitch } from "../components/agents-page/useGlitch"
import { usePanePrompt } from "../components/agents-page/usePanePrompt"
import { useSelectedControls } from "../components/agents-page/useSelectedControls"
import { useRelatedWork, useSidePanels } from "../components/agents-page/useSidePanels"
import { useSwarmInView } from "../components/agents-page/useSwarmInView"
import { useTerminalMessages } from "../components/agents-page/useTerminalMessages"
import { useTerminalStreams } from "../components/agents-page/useTerminalStreams"

// Whether the window is a phone's width. Read at once, so a phone's first
// paint is already the phone's layout.
function useMobile(): boolean {
  const [mobile, setMobile] = useState(() => typeof window !== "undefined" && window.innerWidth <= 768)
  useEffect(() => {
    const check = () => setMobile(window.innerWidth <= 768)
    check()
    window.addEventListener("resize", check)
    return () => window.removeEventListener("resize", check)
  }, [])
  return mobile
}

// What the list says while the server is lost: when it was last current,
// and how to try again; undefined while connected.
function useStaleList(agents: AgentInfo[], lost: boolean, onRetry: () => void) {
  const [asOf, setAsOf] = useState<Date | null>(null)
  useEffect(() => {
    if (!lost) setAsOf(new Date())
  }, [agents, lost])
  return lost ? { asOf, onRetry } : undefined
}

export function AgentsPage() {
  const { send, connected, lost, reconnect } = useWebSocket()
  const { baseUrl } = useServer()
  const { selectedAgentId: selectedId, setSelectedAgentId: setSelectedId } = useAgentSelection()
  const { workflowRun, graph, ensemble, graphFocus, showEnsemble, followLayout } = useAgentsAddress()
  // Counts the terminal's reconnects: a new one attaches a new tmux client,
  // which redraws the whole screen.
  const [terminalAttach, setTerminalAttach] = useState(0)
  const glitch = useGlitch()
  const { trigger: triggerGlitch } = glitch
  const promptBarRef = useRef<PromptBarHandle>(null)
  const [showSpawn, setShowSpawn] = useState(false)
  const [showStartSwarm, setShowStartSwarm] = useState(false)
  const [startSwarmPreselect, setStartSwarmPreselect] = useState<string | undefined>(undefined)
  const [agentContextMenu, setAgentContextMenu] = useState<{
    agent: AgentInfo
    position: { x: number; y: number }
  } | null>(null)
  // The selected native agent's own refresh, for its entry in the context menu.
  const nativeResyncRef = useRef<(() => void) | null>(null)
  const settings = useSettings()
  const ntfyConfigured = Boolean(settings.data?.ntfy_configured)
  const swarmEnabled = Boolean(settings.data?.swarm_enabled)
  const voiceEnabled = Boolean(settings.data?.voice_enabled)
  const dockerInSandbox = Boolean(settings.data?.sandbox_enabled && settings.data?.sandbox_docker_enabled)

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
  const native = Boolean(selectedAgent?.has_chimera_endpoint)
  const related = useRelatedWork(selectedId, selectedAgent)

  // Puts an agent in view, whose prompts are not those of the one before.
  const showAgent = useCallback((taskId: string) => {
    setSelectedId(taskId)
    hidePrompt()
  }, [setSelectedId, hidePrompt])
  const swarm = useSwarmInView({ selectedId, selectedAgent, runningAgents, conductorFallback: showAgent })
  const { conductor, setSingle } = swarm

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

  const handleOpenSingle = (taskId: string) => {
    setSingle(true)
    showAgent(taskId)
  }

  const streamedIds = useMemo(() => {
    // The ensemble shows no terminal, so none is streamed for it.
    if (!selectedId || ensemble) return []
    const ids = swarm.shown ? [conductor?.task_id, selectedId] : [selectedId]
    return Array.from(new Set(ids.filter((id): id is string => Boolean(id))))
      .filter((id) => !agents.find((agent) => agent.task_id === id)?.has_chimera_endpoint)
  }, [agents, conductor?.task_id, ensemble, selectedId, swarm.shown])
  useTerminalStreams(streamedIds)

  const switchTo = useCallback((taskId: string) => {
    handleSelect(taskId)
    triggerGlitch()
  }, [handleSelect, triggerGlitch])
  const modifierHeld = useAgentSwitchKeys({ agents: shownAgents, slotAgents: runningAgents, listOrder: agentGroups.listOrder, selectedId, onSwitch: switchTo })

  const isMobile = useMobile()
  const side = useSidePanels({ selectedId, agent: selectedAgent, swarmInView: Boolean(swarm.parentId), related, link })
  const { artifacts, panels } = side

  const handleSendKeys = useCallback((keys: string) => {
    if (selectedId) send({ type: "send_keys", agent_id: selectedId, keys })
  }, [selectedId, send])

  const handleRefresh = useCallback(() => {
    if (!selectedId) return
    send({ type: "refresh_pane", agent_id: selectedId })
    setTerminalAttach((n) => n + 1)
  }, [selectedId, send])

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
    onRefresh: handleRefresh,
    onDetectPrompt: prompt.detect,
    onTogglePromptDetection: prompt.toggle,
    promptDetectionEnabled: prompt.enabled,
  })

  // If the selected agent died, deselect it.
  useEffect(() => {
    if (selectedId && selectedAgent && selectedAgent.status !== "running" && !conductor) {
      handleDisconnect()
    }
  }, [selectedId, selectedAgent, conductor, handleDisconnect])

  const handleSpawn = useCallback(() => setShowSpawn(true), [])
  const handleOpenStartSwarm = useCallback(() => {
    setStartSwarmPreselect(swarm.parentId ?? undefined)
    setShowStartSwarm(true)
  }, [swarm.parentId])
  const startSwarm = swarmEnabled ? handleOpenStartSwarm : undefined

  useEnsembleKey(runningAgents.length > 0, ensemble, showEnsemble)

  const spawnModal = (
    <SpawnEphemeralModal
      open={showSpawn}
      onClose={() => setShowSpawn(false)}
      onSpawned={fetchAgents}
    />
  )

  if (runningAgents.length === 0) {
    return (
      <div className="flex flex-1 flex-col items-center justify-center gap-4">
        <NoAgents mobile={isMobile} onSpawn={handleSpawn} onStartSwarm={startSwarm} />
        {spawnModal}
        <StartSwarmModal
          open={showStartSwarm}
          onClose={() => setShowStartSwarm(false)}
          preSelectedParentId={startSwarmPreselect}
        />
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
          onSpawn={handleSpawn}
          onShowList={() => showEnsemble(false)}
          layout={graph ? "graph" : undefined}
          onLayout={followLayout}
          graphFocus={graphFocus}
          stageFilter={stageFilter.stage}
          onStageFilter={stageFilter.setStage}
          contexts={contexts}
          onSend={(taskId, content) => {
            // As the agent's own message box does: a native agent at work
            // reads a queued message at its next step.
            const agent = runningAgents.find((candidate) => candidate.task_id === taskId)
            const queue = Boolean(agent?.has_chimera_endpoint) && agent?.activity === "working"
            send({ type: "agent_message", agent_id: taskId, content, ...(queue ? { queue: true } : {}) })
          }}
        />
        {spawnModal}
      </div>
    )
  }

  const reeveSelected = Boolean(selectedAgent?.reeve)
  const sessionSide = { panels, onOpenUIItem: artifacts.openItem, pullRequest: related.pullRequest }

  // One of the swarm's agents, the one in focus with what its own view has.
  const renderParticipant = (agent: AgentInfo) => {
    if (!agent.has_chimera_endpoint) {
      return (
        <TerminalPanel agentId={agent.task_id} onGlitch={triggerGlitch} onClickTerminal={() => {
          handleSelect(agent.task_id)
          promptBarRef.current?.focus()
        }} />
      )
    }
    const focused = agent.task_id === selectedId
    return (
      <NativeAgentPanel
        key={agent.task_id}
        {...nativePanelFacts(agent)}
        {...(focused ? sessionSide : {})}
        composerEnabled={focused}
        onRename={() => agentDialogs.rename(agent)}
        onShowInfo={() => agentDialogs.info(agent)}
      />
    )
  }

  return (
    <AgentSlotsProvider agents={runningAgents} onSelect={handleSelect}>
    <div className="flex h-full flex-col overflow-hidden md:flex-row">
      {isMobile ? (
        <AgentPickerBar
          agents={runningAgents}
          selectedId={selectedId}
          onSelect={handleSelect}
          grouping={agentGroups.grouping}
          stageFilter={stageFilter.stage}
          onStageFilter={stageFilter.setStage}
          reeve={<ReeveEntry baseUrl={baseUrl} compact agent={reeve} selected={reeveSelected} onSelect={handleSelect} />}
          onEnsemble={() => showEnsemble(true)}
          onSpawn={handleSpawn}
          usage={<UsageStrip compact />}
        />
      ) : (
        <AgentSidebar
          agents={runningAgents}
          selectedId={selectedId}
          onSelect={handleSelect}
          onSpawn={handleSpawn}
          onStartSwarm={startSwarm}
          onShowEnsemble={() => showEnsemble(true)}
          onAgentContextMenu={(agent, position) => setAgentContextMenu({ agent, position })}
          modifierHeld={modifierHeld}
          unseenArtifacts={artifacts.unseen}
          contexts={contexts}
          grouping={agentGroups.grouping}
          stageFilter={stageFilter.stage}
          onStageFilter={stageFilter.setStage}
          stale={stale}
          preparing={<><InterruptedAgents /><PreparingAgents /><SessionHistoryLink /></>}
          reeve={<ReeveEntry baseUrl={baseUrl} agent={reeve} selected={reeveSelected} onSelect={handleSelect} />}
          usage={<UsageStrip className="px-2 pb-2" />}
        />
      )}
      {isMobile && selectedId && <SlotTabs taskId={selectedId} phone />}
      {isMobile && <InterruptedAgents className="border-b border-lw-line px-2 pb-2" />}
      {isMobile && <PreparingAgents className="border-b border-lw-line px-2 pb-2" />}
      {isMobile && <SessionHistoryLink className="border-b border-lw-line" />}

      <div className="relative flex min-h-0 min-w-0 flex-1 flex-col">
        {/* An agent's header holds the way back to the run; a swarm has none. */}
        {workflowRun && (swarm.shown || !selectedAgent) && <BackToWorkflow runId={workflowRun} line />}
        {selectedId ? (
          <>
            {!swarm.shown && selectedAgent && !native && (
              <TerminalHeader
                agent={selectedAgent}
                baseUrl={baseUrl}
                pullRequest={related.pullRequest}
                panels={panels}
                menu={terminalMenu.entries}
                upgradeError={terminalMenu.upgradeError}
                workflowRun={workflowRun}
              />
            )}
            <div className="relative flex min-h-0 min-w-0 flex-1 overflow-hidden">
              {swarm.shown && swarm.parentId ? (
                <SwarmCommandCenter
                  parentId={swarm.parentId}
                  agents={runningAgents}
                  status={swarm.status}
                  focusedId={selectedId}
                  mobile={isMobile}
                  onFocus={handleSelect}
                  onOpenSingle={handleOpenSingle}
                  renderParticipant={renderParticipant}
                />
              ) : (
                <AgentSession
                  selectedId={selectedId}
                  agent={selectedAgent}
                  controls={controls}
                  side={sessionSide}
                  resyncRef={nativeResyncRef}
                  voiceEnabled={voiceEnabled}
                  workflowRun={workflowRun}
                  terminalAttach={terminalAttach}
                />
              )}
              {glitch.glitching && !native && (
                <div className="terminal-glitch-overlay" aria-hidden="true" />
              )}
            </div>
            {!native && (
              <TerminalComposer
                ref={promptBarRef}
                selectedId={selectedId}
                agent={selectedAgent}
                mobile={isMobile}
                swarm={swarm.shown}
                controls={controls}
                prompt={prompt}
                panels={panels}
                connected={connected}
                voiceEnabled={voiceEnabled}
                onSendKeys={handleSendKeys}
                onSubmitMessage={messages.submit}
                onRefresh={handleRefresh}
              />
            )}
          </>
        ) : (
          <div className="flex flex-1 items-center justify-center">
            <p className="text-lw-text-2">Select an agent to view output</p>
          </div>
        )}
      </div>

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

      {spawnModal}
      <StartSwarmModal
        open={showStartSwarm}
        onClose={() => setShowStartSwarm(false)}
        preSelectedParentId={startSwarmPreselect}
        onStarted={() => {
          if (startSwarmPreselect) swarm.refresh(startSwarmPreselect)
        }}
      />
    </div>
    </AgentSlotsProvider>
  )
}
