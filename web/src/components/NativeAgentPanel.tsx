import { ReeveStatus } from "./ReeveEntry"
import { parseReeveMessage, reeveBrief } from "../lib/reeve"
import { useState, useCallback, useMemo, memo, Fragment, type ReactNode } from "react"
import { ArrowDown, Bell, Bot, Crown, Info, ShieldAlert, Terminal } from "lucide-react"
import type { SandboxSwitch } from "../lib/agentReload"
import { useWebSocket } from "../hooks/useWebSocket"
import { useServer } from "../hooks/useServer"
import { useMacroHotkeys } from "../hooks/useMacroHotkeys"
import { useMacroPicker } from "../hooks/useMacroPicker"
import { macroMessage } from "../lib/macros"
import { dispatchAgentInput } from "../lib/agentInput"
import { useVoiceRecorder } from "../hooks/useVoiceRecorder"
import { ReviewMessageBody } from "./ReviewMessageBody"
import { ChimeraRecovery } from "./ChimeraRecovery"
import { NativeQuestionCard } from "./approvals/NativeQuestionCard"
import { NativeTerminalPrompt } from "./NativeTerminalPrompt"
import { AgentUICallCard } from "./AgentUICallCard"
import { ToolCallCard } from "./NativeToolCallCard"
import { SubagentCard } from "./NativeSubagentCard"
import { AgentChatHeader, type AgentChatState, type SidePanelsProps } from "./AgentChatHeader"
import { buildAgentMenu } from "./nativeAgentMenu"
import { agentChatState, awaitsRequest, isBangText, isChimeraKind, isRecoveryReply, terminalAsks } from "../lib/nativeAgentView"
import type { AgentStageInfo } from "./AgentStageChip"
import type { CardWork } from "../lib/card-work-types"
import type { QueuedEntry } from "./Composer"
import { currentStep } from "../lib/composer"
import { useTurnClock } from "../hooks/useTurnClock"
import { usePageInView } from "../hooks/usePageInView"
import { forOperatorCall, speakFailed, speakText } from "../lib/agentUi"
import { conversationBlocker, hookRunsByBlock, shownPageCall, shownUICall, waitsForOperator, type ConversationBlock } from "../lib/conversationBlocks"
import { fetchToolCall } from "../lib/nativeAgentApi"
import { KnowledgePageCard } from "./KnowledgePageCard"
import { SaidBubble } from "./SaidBubble"
import { usePastedImages } from "../hooks/usePastedImages"
import { nativeToolName } from "../lib/agentKind"
import { toolDisplayName } from "../lib/mcpToolName"
import { legatoEventSummary, parseLegatoMessage } from "../lib/legatoMessage"
import { plainText } from "../lib/agentGlance"
import {
  type NativeConversationItem,
  type NativePermissionItem,
  type NativeToolItem as ToolCallItem,
} from "../lib/nativeAgentSync"
import { LoadingState } from "./ui/LoadingState"
import { Button } from "./ui/Button"
import { Chip } from "./ui/Chip"
import { DisclosureIcon } from "./ui/DisclosureIcon"
import { TileDeck } from "./tiles/TileDeck"
import { SubagentLink } from "./tiles/SubagentParts"
import { shellTileForCall } from "./tiles/shellTiles"
import type { StoredBackgroundShell } from "../lib/backgroundShells"
import type { BackgroundJob, PromptState } from "../lib/agentWire"
import { FeedContext, useKeptState, type Feed } from "./feedContext"
import { useConversationRows, type ConversationRow } from "./useConversationRows"
import { useConversationScroll } from "./useConversationScroll"
import { useDraft } from "./useDraft"
import { useAgentCatalog } from "./useAgentCatalog"
import { useSlashMenu } from "./useSlashMenu"
import { useComposerKeys } from "./useComposerKeys"
import { useDropdown } from "./useDropdown"
import { useSessionSettings } from "./useSessionSettings"
import { useBangCommands } from "./useBangCommands"
import { useQueuedMessages } from "./useQueuedMessages"
import { useTerminalPrompt } from "./useTerminalPrompt"
import { useRequestAnswers } from "./useRequestAnswers"
import { useMessageSending } from "./useMessageSending"
import { useNativeSyncState, useOlderMessages, useSnapshotResync } from "./useNativeAgentSync"
import { useNativeAgentFeed } from "./useNativeAgentFeed"
import { useSubagentTiles, type FeedTiles } from "./useSubagentTiles"
import { NativeComposer } from "./NativeComposer"
import { hookRunLine, type AgentManagedHookRun } from "../lib/agentManagedHooks"
import { sentenceCase } from "../lib/sentenceCase"
import { useAgentManagedHooks } from "../hooks/useAgentManagedHooks"

function permissionFindingLabel(finding: NonNullable<NativePermissionItem["policyAnalysis"]>["findings"][number]): string {
  const label = finding.kind === "risk" ? `${finding.level} risk`
    : finding.kind === "path" ? `${finding.operation} path`
    : finding.kind === "analyzer_error" ? "analyzer error"
    : finding.kind
  return sentenceCase(label)
}

// The native panel serves Chimera sessions and, through Legato's bridges,
// Claude Code and Codex sessions. This is the name its wording uses for each.
const agentToolName = nativeToolName

type PermissionResolve = (requestId: string, decision: "allow" | "deny", feedback?: string, option?: string) => void

// PermissionFindings lists what the policy found in a request, if anything.
function PermissionFindings({ findings }: { findings: NonNullable<NativePermissionItem["policyAnalysis"]>["findings"] }) {
  if (findings.length === 0) return null
  return (
    <div className="mt-2 space-y-1" aria-label="Policy findings">
      {findings.map((finding, index) => (
        <div key={`${finding.stageId}-${finding.kind}-${index}`} className="flex min-w-0 flex-wrap gap-x-2 rounded-md border border-lw-line bg-lw-surface px-2 py-1 text-xs">
          <span className="font-medium text-lw-needs">{permissionFindingLabel(finding)}</span>
          <span className="min-w-0 break-words text-lw-text">{finding.message}</span>
          {finding.kind === "path" && <span className="w-full break-all font-lw-mono text-lw-text-2">{finding.resolvedPath || finding.path}</span>}
        </div>
      ))}
    </div>
  )
}

// PermissionVerdict is an open request's verdict bar, and the denial's
// feedback once asked for.
function PermissionVerdict({ permission, agentKind, onResolve }: { permission: NativePermissionItem; agentKind?: string; onResolve: PermissionResolve }) {
  const [feedbackOpen, setFeedbackOpen] = useState(false)
  const [feedback, setFeedback] = useState("")
  const submitting = permission.status === "submitting"
  const isPlan = Boolean(permission.plan)
  return (
    <div className="mt-3 space-y-2">
      <div className="flex flex-wrap gap-2">
        {/* The verdict bar (DESIGN.md § Components): the first way to
            allow is the primary action, a denial is danger-outline. */}
        {permission.options?.length ? permission.options.map((option, index) => (
          <Button key={option.id} size="sm" variant={index === 0 ? "primary" : "outline"} disabled={submitting} className="text-left" onClick={() => onResolve(permission.requestId, "allow", undefined, option.id)}>{option.label}</Button>
        )) : (
          <Button size="sm" disabled={submitting} onClick={() => onResolve(permission.requestId, "allow")}>Allow</Button>
        )}
        <Button size="sm" variant="danger-outline" disabled={submitting} onClick={() => onResolve(permission.requestId, "deny")}>{isPlan ? "Reject" : "Deny"}</Button>
        <Button size="sm" variant="outline" disabled={submitting} onClick={() => setFeedbackOpen(true)}>{isPlan ? "Request changes" : "Deny with feedback"}</Button>
        {submitting && <span role="status" className="self-center text-xs text-lw-text-2">Submitting…</span>}
      </div>
      {feedbackOpen && (
        <div className="space-y-2">
          <label className="block text-xs text-lw-text" htmlFor={`permission-feedback-${permission.requestId}`}>Feedback for {agentToolName(agentKind)}</label>
          <textarea id={`permission-feedback-${permission.requestId}`} value={feedback} disabled={submitting} onChange={(event) => setFeedback(event.target.value)} className="min-h-20 w-full resize-y rounded-md border border-lw-line-strong bg-lw-ground p-2 text-sm text-lw-text focus-visible:outline-2 focus-visible:outline-offset-0 focus-visible:outline-[var(--theme-focus,var(--color-lw-accent))]" />
          <div className="flex flex-wrap gap-2">
            <Button size="sm" variant="danger-outline" disabled={submitting || !feedback.trim()} onClick={() => onResolve(permission.requestId, "deny", feedback.trim())}>Send denial</Button>
            <Button size="sm" variant="ghost" disabled={submitting} onClick={() => { setFeedbackOpen(false); setFeedback("") }}>Cancel</Button>
          </div>
        </div>
      )}
    </div>
  )
}

function PermissionCard({
  permission,
  agentKind,
  onResolve,
}: {
  permission: NativePermissionItem
  agentKind?: string
  onResolve: PermissionResolve
}) {
  const pending = permission.status === "pending"
  const submitting = permission.status === "submitting"
  const isPlan = Boolean(permission.plan)
  const takenOption = permission.options?.find((option) => option.id === permission.option)?.label
  const allowedLabel = takenOption ? `Allowed · ${takenOption}` : "Allowed"
  const resolvedLabels: Partial<Record<string, string>> = { allowed: allowedLabel, denied: "Denied", expired: "Expired" }
  const resolvedLabel = resolvedLabels[permission.status] ?? null

  return (
    <section aria-label={`Permission request for ${toolDisplayName(permission.tool)}`} className="mx-4 my-2 min-w-0 rounded-lg border border-lw-needs/40 bg-lw-needs-soft/40 p-3">
      <div className="flex min-w-0 flex-wrap items-center gap-2">
        <ShieldAlert aria-hidden="true" size={16} className="shrink-0 text-lw-needs" />
        <div className="text-sm font-semibold text-lw-text">{isPlan ? "Plan approval" : !agentKind || agentKind === "chimera" ? "Host command approval" : "Tool approval"}</div>
        <span title={permission.tool}><Chip tone="needs">{toolDisplayName(permission.tool)} · {permission.target}</Chip></span>
        {resolvedLabel && <span className="ml-auto text-xs font-medium text-lw-text">{resolvedLabel}</span>}
      </div>
      {permission.reason && <p className="mt-2 text-xs text-lw-text">{permission.reason}</p>}
      {permission.plan ? (
        <div className="mt-2 max-h-96 overflow-auto rounded-md bg-lw-ground p-2 text-sm text-lw-text">
          <ReviewMessageBody body={permission.plan} />
        </div>
      ) : (
        <pre className="mt-2 max-h-48 overflow-auto whitespace-pre-wrap break-words rounded-md bg-lw-ground p-2 font-lw-mono text-xs text-lw-text">{permission.command}</pre>
      )}
      <PermissionFindings findings={permission.policyAnalysis?.findings ?? []} />
      {permission.error && <p role="alert" className="mt-2 text-xs text-lw-error">{permission.error}</p>}
      {(pending || submitting) && <PermissionVerdict permission={permission} agentKind={agentKind} onResolve={onResolve} />}
    </section>
  )
}

interface NativeAgentPanelProps {
  agentId: string
  // The state of the agent's work item and its decision, for its header.
  work?: CardWork
  // Where the agent's work stands, for its header; none for the Reeve.
  stage?: AgentStageInfo
  // The agent of this Legato itself: its status bar says so.
  reeve?: boolean
  // The agent runs in Legato's sandbox: giving it a resource reloads it.
  sandboxed?: boolean
  onClickTerminal?: () => void
  onKill?: () => void
  // Names the agent: opens the rename dialog.
  onRename?: () => void
  // Opens the dialog that puts the agent in a group.
  onMoveToGroup?: () => void
  // Opens the dialog that shows what Legato knows about the agent.
  onShowInfo?: () => void
  // Set to this panel's refresh from the snapshot, for a menu outside it.
  resyncRef?: { current: (() => void) | null }
  // Stops the agent and starts it again, resuming its conversation.
  onReload?: () => void
  // Reloads it on the other side of the sandbox, where there is one.
  switchSandbox?: SandboxSwitch
  // Reloads it with or without the host network for its containers.
  switchHostNetwork?: SandboxSwitch
  // Resumes its conversation on another Claude account.
  switchAccount?: SandboxSwitch
  onDisconnect?: () => void
  onDowngradeChimera?: () => Promise<void>
  ntfyConfigured?: boolean
  notifyEnabled?: boolean
  onToggleNotify?: () => void
  voiceEnabled?: boolean
  agentKind?: string
  // The engram the agent runs as, shown beside its tool.
  engram?: string
  // The agent's open operator items, which the operator's next message
  // closes.
  openItems?: number
  composerEnabled?: boolean
  // Open something the agent showed (an artifact, or a card at full size)
  // in the side panel.
  onOpenUIItem?: (itemId: string, revision: number) => void
  // What the column beside the chat can show, switched from the header.
  panels?: SidePanelsProps
  // The task the agent works on, what it is doing as its hooks report it
  // (error, background), and how long it has been doing it.
  title?: string
  activity?: string
  stateTime?: string
  // What a held stop waits on ("checking codeeval"), from the agent list.
  hookGate?: string
  // The pull request of the agent's task.
  pullRequest?: number
  // The workflow run the agent was opened from, for the way back to it.
  workflowRun?: string
  // The background shells Legato recorded from the agent's mod (Chimera's,
  // without output); its endpoint's own, when it reports them, win.
  backgroundShells?: StoredBackgroundShell[]
  // What the agent runs in the background, for its header's sub-agents.
  backgroundJobs?: BackgroundJob[]
}

export function NativeAgentPanel({ agentId, reeve, sandboxed, onKill, onRename, onMoveToGroup, onShowInfo, resyncRef, onReload, switchSandbox, switchHostNetwork, switchAccount, onDisconnect, onDowngradeChimera, ntfyConfigured, notifyEnabled, onToggleNotify, voiceEnabled, agentKind, engram, openItems = 0, composerEnabled = true, onOpenUIItem, panels, title, activity, stateTime, hookGate, pullRequest, workflowRun, backgroundShells, backgroundJobs, stage, work }: NativeAgentPanelProps) {
  const { send, subscribe, connected, connectionGeneration } = useWebSocket()
  // Out of view the panel stops following the agent and catches up from its
  // cursor on return, so a phone with its screen off does not keep receiving
  // the conversation.
  const inView = usePageInView()
  const following = connected && inView
  const { baseUrl } = useServer()
  const sync = useNativeSyncState()
  const { syncState, syncStateRef, replaceSyncState, failWith, modelRequestRef, workingUnconfirmedRef, loading, syncing, mode, setMode } = sync
  const scroll = useConversationScroll(loading, syncState.items)
  const { draft, setDraft, textareaRef, appendWords, insertImage, focusBox } = useDraft(agentId, composerEnabled)
  const { modes, models, macros, catalogKey, catalog, slashItems, retryCatalog, refreshCatalog } = useAgentCatalog(agentId, baseUrl)
  const { isScrolledUp, scrollToBottom, scrollToBottomAfterRender, followLatest, restartInitialScroll } = scroll
  const { items, busy, error, contextUsage, model } = syncState
  const hasOlder = Boolean(syncState.history?.before)
  const [blocksOf] = useState(conversationBlocker)
  const blocks = useMemo(() => blocksOf(items), [blocksOf, items])
  // The agent's managed hook runs that did not pass, each a row where it
  // happened among the conversation's items.
  const { view: hookView } = useAgentManagedHooks(agentId, baseUrl, subscribe, undefined, connectionGeneration)
  const runsByBlock = useMemo(() => hookRunsByBlock(items, blocks, hookView?.runs ?? [], hasOlder), [items, blocks, hookView, hasOlder])
  const subagents = useSubagentTiles(items, syncState.backgroundShells, backgroundShells, backgroundJobs)
  const { panelRef, tiles } = subagents
  const step = useMemo(() => busy ? currentStep(items) : null, [busy, items])
  const turnSeconds = useTurnClock(busy, !loading)
  // The agent has stopped on a permission prompt or a question of its own.
  const awaitingRequest = awaitsRequest(items)
  // What the agent's terminal is asking, as read off its screen, and whether
  // the panel shows it.
  const terminal = useTerminalPrompt(agentId, connected, send)
  const terminalPrompt = terminal.prompt
  const terminalAsking = terminalAsks(terminalPrompt, awaitingRequest)
  const awaitingPerson = awaitingRequest || terminalAsking
  const { open: modesOpen, ref: modesRef, toggle: toggleModes, close: closeModes } = useDropdown()
  const { open: macrosOpen, ref: macrosRef, toggle: toggleMacros, show: openMacros, close: closeMacros } = useDropdown()
  // Dictation, transcribed into the message.
  const voice = useVoiceRecorder({
    agentId, agentKind, baseUrl, transcriptionOnly: true,
    onTranscription: appendWords,
  })
  const pasted = usePastedImages(agentId, draft, insertImage)
  const slash = useSlashMenu(draft, setDraft, textareaRef, slashItems, catalogKey)
  const { handleModeChange, handleModelChange, handleEffortChange, efforts, effort } = useSessionSettings({
    agentId, baseUrl, syncState, syncStateRef, replaceSyncState, modelRequestRef, setMode, closeModes,
  })
  const handleResync = useCallback((snapshot: { model?: { modelId?: string }; mode?: string }, initialHydration: boolean) => {
    if (!initialHydration) {
      refreshCatalog({ models: true, modes: true, emptyCommands: true })
      return
    }
    refreshCatalog({
      models: Boolean(snapshot.model?.modelId),
      modes: Boolean(snapshot.mode),
      emptyCommands: false,
      onlyIfEmpty: true,
    })
  }, [refreshCatalog])
  const resync = useSnapshotResync(agentId, baseUrl, sync, scroll, resyncRef, handleResync)

  const older = useOlderMessages(agentId, baseUrl, sync, scroll.scrollRef, resync)

  const bang = useBangCommands({ agentId, baseUrl, busy, resync, failWith, scrollToBottomAfterRender, setDraft, textareaRef })
  const { runOrQueue: runOrQueueBang, runNext: runNextBang } = bang
  const isBang = isBangText(draft.trim())
  const queue = useQueuedMessages(items, busy, setDraft, focusBox)
  const { enqueue, settle, failByWords } = queue
  const { sendError, handleSend, handleInterrupt, commandRefused } = useMessageSending({
    agentId, baseUrl, send, busy, draft, setDraft, sync: { syncStateRef, replaceSyncState, workingUnconfirmedRef, failWith },
    enqueue, runOrQueueBang, scrollToBottomAfterRender,
  })
  const { heldMessages } = syncState
  // A message of the operator's that is held is listed as held alone.
  const queuedEntries: QueuedEntry[] = [...queue.entries.filter((entry) => !heldMessages.includes(entry.text)), ...bang.entries]

  const { compaction } = useNativeAgentFeed({
    agentId, agentKind, following, send, subscribe, sync, resync, refreshCatalog, restartInitialScroll, followLatest,
    onTerminalMessage: terminal.onMessage, settleMessage: settle, failByWords, commandRefused, runNextBang,
  })

  const { handlePermission, handleQuestion } = useRequestAnswers(agentId, send, { syncStateRef, replaceSyncState })
  const handleKeyDown = useComposerKeys(slash, busy, handleSend, handleInterrupt)

  const handleMacro = useCallback((keys: string) => {
    dispatchAgentInput(macroMessage(keys), {
      executeBang: runOrQueueBang,
      sendMessage: (content) => send({ type: "agent_message", agent_id: agentId, content }),
    })
    closeMacros()
  }, [agentId, runOrQueueBang, send, closeMacros])

  const macroPicker = useMacroPicker(macros, macrosOpen)
  useMacroHotkeys({ macros: macroPicker.shown, open: macrosOpen, onOpen: openMacros, onClose: closeMacros, onSelect: handleMacro })

  if (loading) {
    return (
      <LoadingState label={`Loading ${agentToolName(agentKind)} session…`} detail={agentId} />
    )
  }

  if (error && items.length === 0) {
    return <NoEndpoint agentKind={agentKind} error={error} />
  }

  const headerState: AgentChatState = agentChatState(awaitingPerson, activity, busy)
  const name = title || agentId
  const menu = buildAgentMenu({
    onRename, onMoveToGroup, onShowInfo,
    onRefresh: () => { void resync() }, refreshing: loading,
    ntfyConfigured, notifyEnabled, onToggleNotify,
    onDowngradeChimera,
    onDowngradeFailed: failWith,
    onReload, switchSandbox, switchHostNetwork, switchAccount, onDisconnect, onKill,
  })

  return (
    <div ref={panelRef} className="relative flex h-full min-w-0 w-full flex-1 flex-col overflow-hidden bg-lw-ground font-lw text-body-dense text-lw-text">
      <AgentChatHeader
        state={headerState}
        time={stateTime}
        gate={hookGate}
        title={name}
        taskId={agentId}
        agentKind={agentKind}
        engram={engram}
        native
        pullRequest={pullRequest}
        workflowRun={workflowRun}
        panels={panels}
        backgroundJobs={backgroundJobs}
        subagents={{ total: tiles.length, running: tiles.filter((tile) => tile.state === "running").length, view: subagents.view, onView: subagents.chooseView }}
        onShowRequest={scrollToBottom}
        askReeve={askReeveAbout(reeve, name, agentId, agentKind, error)}
        menu={menu}
        stage={stage}
        work={work}
        notes={<HeaderNotes reeve={reeve} baseUrl={baseUrl} mode={mode} syncing={syncing} error={error} />}
      />
      <SubagentDeck subagents={subagents} beside={false} />

      {/* The conversation and its composer; subagent tiles may sit beside them,
          in the other half and never more. */}
      <div className="flex min-h-0 flex-1">
      <div className={`flex min-h-0 min-w-0 flex-1 flex-col ${subagents.show && subagents.beside ? "border-r border-lw-line" : ""}`}>
      {/* Conversation viewport owns both scrolling and its floating action. */}
      <ConversationFeed
        key={agentId}
        scrollRef={scroll.scrollRef}
        onScroll={scroll.onScroll}
        older={older}
        baseUrl={baseUrl}
        items={items}
        blocks={blocks}
        hookRuns={runsByBlock}
        agentId={agentId}
        agentKind={agentKind}
        tiles={subagents.feed}
        onOpenUIItem={onOpenUIItem}
        onPermission={handlePermission}
        onQuestion={handleQuestion}
        terminal={terminalAsking ? <TerminalPromptCard asking={terminalAsking} prompt={terminalPrompt} agentKind={agentKind} onChoose={terminal.choose} pending={terminal.pending} notice={terminal.notice} onDowngradeChimera={onDowngradeChimera} onDowngradeFailed={failWith} /> : null}
        isScrolledUp={isScrolledUp}
        onScrollToBottom={scrollToBottom}
      />

      <NativeComposer
        agentId={agentId}
        baseUrl={baseUrl}
        sandboxed={sandboxed}
        enabled={composerEnabled}
        voiceEnabled={voiceEnabled}
        openItems={openItems}
        busy={busy}
        turnSeconds={turnSeconds}
        step={step}
        contextUsage={contextUsage}
        compaction={compaction}
        sendError={sendError}
        heldMessages={heldMessages}
        queuedEntries={queuedEntries}
        draft={draft}
        setDraft={setDraft}
        textareaRef={textareaRef}
        isBang={isBang}
        bangRunning={bang.running}
        pasted={pasted}
        voice={voice}
        slash={slash}
        catalog={{ loading: catalog.loading, errors: catalog.errors, empty: slashItems.length === 0, onRetry: retryCatalog }}
        onKeyDown={handleKeyDown}
        onSend={handleSend}
        onInterrupt={handleInterrupt}
        model={{
          agentId, baseUrl, busy, models, model, contextUsage, effort, efforts,
          onModel: handleModelChange, onEffort: handleEffortChange,
          onSaved: (settingsState) => replaceSyncState({ ...syncStateRef.current, model: settingsState.model, settingsState }),
        }}
        modes={{ modes, mode, open: modesOpen, onToggle: toggleModes, onChange: handleModeChange }}
        modesRef={modesRef}
        macros={{ open: macrosOpen, onToggle: toggleMacros, shown: macroPicker.shown, hidden: macroPicker.hidden, onShowAll: macroPicker.showAll, onPick: handleMacro }}
        macrosRef={macrosRef}
      />
      </div>
      <SubagentDeck subagents={subagents} beside />
      </div>
    </div>
  )
}


// Notes in the header: the Reeve's status in its own panel, the mode, a
// refresh running, and an error.
function HeaderNotes({ reeve, baseUrl, mode, syncing, error }: { reeve?: boolean; baseUrl: string; mode: string; syncing: boolean; error: string | null }) {
  return (
    <>
          {reeve && <ReeveStatus baseUrl={baseUrl} />}
          {mode && <span className="rounded bg-lw-raised px-1.5 font-lw-mono">{mode}</span>}
          {syncing && <span className="text-lw-link">Syncing…</span>}
          {error && <span className="truncate text-lw-error">{error}</span>}
    </>
  )
}

// A way to ask the Reeve about the agent; none in the Reeve's own panel.
function askReeveAbout(reeve: boolean | undefined, name: string, agentId: string, agentKind: string | undefined, error: string | null): string | undefined {
  if (reeve) return undefined
  return reeveBrief({ what: `the agent “${name}”, which waits for the operator`, ids: { task: agentId, "agent tool": agentKind }, error: error || undefined })
}

// The deck of subagents and shells, when it is shown: a grid beside the
// conversation on a wide panel, else a strip above it.
function SubagentDeck({ subagents, beside }: { subagents: ReturnType<typeof useSubagentTiles>; beside: boolean }) {
  if (!subagents.show || subagents.beside !== beside) return null
  if (!beside) return <TileDeck title={subagents.deckTitle} tiles={subagents.tiles} layout="strip" focused={subagents.focused} onFocus={subagents.setFocused} />
  return (
        <TileDeck
          title={subagents.deckTitle}
          tiles={subagents.tiles}
          layout="grid"
          focused={subagents.focused}
          onFocus={subagents.setFocused}
          highlighted={subagents.highlighted}
          onHighlight={subagents.setHighlighted}
        />
  )
}

// What the agent's terminal asks, when the panel shows it, at the end of the
// conversation.
function TerminalPromptCard({ asking, prompt, agentKind, onChoose, pending, notice, onDowngradeChimera, onDowngradeFailed }: {
  asking: boolean
  prompt: PromptState | null
  agentKind?: string
  onChoose: (keys: string, text?: string) => void
  pending: boolean
  notice?: string
  onDowngradeChimera?: () => Promise<void>
  onDowngradeFailed: (reason: unknown) => void
}) {
  if (!asking || !prompt) return null
  return (
            <NativeTerminalPrompt
              prompt={prompt}
              askedBy={agentToolName(agentKind)}
              onChoose={onChoose}
              pending={pending}
              notice={notice}
              onOpenTerminal={onDowngradeChimera ? () => { void onDowngradeChimera().catch(onDowngradeFailed) } : undefined}
            />
  )
}

// What every row of the conversation is given besides its item.
interface FeedRowProps {
  agentId: string
  agentKind?: string
  tiles: FeedTiles
  onOpenUIItem?: (itemId: string, revision: number) => void
  onPermission: (requestId: string, decision: "allow" | "deny", feedback?: string, option?: string) => void
  onQuestion: (requestId: string, answers?: Record<string, string[]>) => void
}

// About how high a block is drawn, until it has been.
function blockHeight(block: ConversationBlock): number {
  if (block.kind === "steps") return 14 + 29 * Math.min(block.rows.length, VISIBLE_TOOL_CALLS + 1)
  const { item } = block
  if (item.tool || item.permission || item.question) return 160
  return 38 + 20 * Math.min(40, Math.ceil(item.text.length / 100))
}

type FeedRow = ConversationRow & { block?: ConversationBlock }

// The rows of the conversation: the hook runs before every block (key ""),
// the blocks, and what the terminal asks.
function feedRows(blocks: ConversationBlock[], runsFirst: boolean, asksInTerminal: boolean): FeedRow[] {
  const rows: FeedRow[] = blocks.map((block) => ({ key: block.key, estimate: blockHeight(block), always: waitsForOperator(block), block }))
  if (runsFirst) rows.unshift({ key: "", estimate: 40 })
  if (asksInTerminal) rows.push({ key: "terminal", estimate: 160, always: true })
  return rows
}

// ConversationFeed is the conversation's viewport: the messages and steps,
// a prompt only the terminal shows, and the way back to the latest. Of a
// long conversation only the rows near the viewport are mounted, and those
// that wait for the operator.
function ConversationFeed({ scrollRef, onScroll, items, blocks, hookRuns, terminal, isScrolledUp, onScrollToBottom, older, baseUrl, ...row }: FeedRowProps & {
  scrollRef: React.RefObject<HTMLDivElement | null>
  onScroll: (event: React.UIEvent<HTMLDivElement>) => void
  items: NativeConversationItem[]
  blocks: ConversationBlock[]
  // The managed hook runs drawn after each block (by its key; "" before
  // them all).
  hookRuns: Map<string, AgentManagedHookRun[]>
  terminal: ReactNode
  isScrolledUp: boolean
  onScrollToBottom: () => void
  older: ReturnType<typeof useOlderMessages>
  baseUrl: string
}) {
  const { agentId } = row
  const [kept] = useState(() => new Map<string, unknown>())
  const feed = useMemo((): Feed => ({ kept, loadCall: (callId) => fetchToolCall(baseUrl, agentId, callId) }), [kept, baseUrl, agentId])
  // The hook runs before every block come first, and what the terminal asks
  // last.
  const asksInTerminal = terminal !== null
  const runsFirst = hookRuns.has("")
  const rows = useMemo(() => feedRows(blocks, runsFirst, asksInTerminal), [blocks, runsFirst, asksInTerminal])
  const { virtual, mounted, endGap, measure, noteScroll, holdPlace } = useConversationRows(scrollRef, rows, older.hasOlder)

  return (
      <div role="region" aria-label="Conversation" className="relative min-h-0 flex-1">
        <div
          data-conversation-scroll
          data-virtual={virtual ? "" : undefined}
          ref={scrollRef}
          className={`h-full overflow-y-auto overflow-x-hidden ${virtual ? "[overflow-anchor:none]" : ""}`}
          onScrollCapture={(event) => { if (event.target === event.currentTarget) noteScroll(event.currentTarget) }}
          onScroll={(event) => { onScroll(event); older.loadIfNear() }}
          onClickCapture={(event) => { if (event.target instanceof Element && event.target.closest("[aria-expanded]")) holdPlace() }}
        >
          {items.length === 0 && (
          <div className="flex h-full items-center justify-center">
            <p className="text-sm text-lw-text-2">
              Session ready — send a message to start
            </p>
          </div>
        )}
        <div data-conversation-column className="mx-auto w-full max-w-[820px] py-3 md:px-2">
          <FeedContext value={feed}>
            {mounted.map(({ index, gap }) => (
              <Fragment key={rows[index].key}>
                <Spacer height={gap} />
                {/* A row's margins are part of the height measured. */}
                <div data-index={index} ref={measure} className={virtual ? "flow-root" : undefined}>
                  <FeedRowContent {...row} row={rows[index]} hookRuns={hookRuns} terminal={terminal} />
                </div>
              </Fragment>
            ))}
          </FeedContext>
          <Spacer height={endGap} />
        </div>
        </div>
        <OlderMessages older={older} />

        {/* Scroll to bottom button */}
        {isScrolledUp && (
          <button
            onClick={onScrollToBottom}
            className="absolute bottom-3 right-3 z-10 rounded-full border border-lw-line-strong bg-lw-raised p-2 text-lw-text-2 shadow-lg transition-colors hover:text-lw-text"
            title="Scroll to bottom"
          >
            <ArrowDown size={18} />
          </button>
        )}
      </div>
  )
}

// OlderMessages says that messages before those shown could not be loaded.
// While they load nothing is said: they are asked for well before the
// reader reaches them.
function OlderMessages({ older }: { older: ReturnType<typeof useOlderMessages> }) {
  if (older.error === null) return null
  return (
    <div role="alert" className="absolute inset-x-4 top-2 z-10 mx-auto flex max-w-md items-center gap-2 rounded-lg border border-lw-line-strong bg-lw-raised px-3 py-2 text-xs text-lw-text shadow-lg">
      <span className="min-w-0 flex-1 break-words">Could not load earlier messages: {older.error}</span>
      <Button size="sm" variant="outline" onClick={() => { void older.load() }}>Try again</Button>
    </div>
  )
}

// The room of rows that are not mounted.
function Spacer({ height }: { height: number }) {
  return height > 0 ? <div aria-hidden="true" style={{ height }} /> : null
}

function FeedRowContent({ row, hookRuns, terminal, ...props }: FeedRowProps & { row: FeedRow; hookRuns: Map<string, AgentManagedHookRun[]>; terminal: ReactNode }) {
  if (row.key === "terminal") return terminal
  return (
    <>
      {row.block && <BlockRow {...props} block={row.block} />}
      <HookRunRows runs={hookRuns.get(row.key)} />
    </>
  )
}

// One block of the conversation: a run of steps, something said, or
// something the agent did or asks.
function BlockRow({ block, ...row }: FeedRowProps & { block: ConversationBlock }) {
  if (block.kind === "steps") return <StepsBlock block={block} agentId={row.agentId} tiles={row.tiles} />
  return messageRow({ ...row, item: block.item }) ?? actionRow({ ...row, item: block.item })
}

// A run of steps. A background shell's call stays in its group, with a way
// to its tile after it.
function StepsBlock({ block, agentId, tiles }: { block: Extract<ConversationBlock, { kind: "steps" }>; agentId: string; tiles: FeedTiles }) {
  const shellLinks = tiles.show ? block.rows.flatMap((row) => {
    const tile = row.tool ? shellTileForCall(tiles.all, tiles.shells, row.tool.key) : undefined
    return tile ? [tile] : []
  }) : []
  if (shellLinks.length === 0) return <StepGroup agentId={agentId} rows={block.rows} />
  return (
    <Fragment>
      <StepGroup agentId={agentId} rows={block.rows} />
      {shellLinks.map((tile) => (
        <SubagentLink key={tile.id} kind="shell" tile={tile} highlighted={tiles.highlighted === tile.id} onOpen={() => tiles.onFocus(tile.id)} onHighlight={tiles.onHighlight} />
      ))}
    </Fragment>
  )
}

// A message: a reply, what the operator or Legato wrote, or a recovery
// excerpt Chimera keeps.
function messageRow({ item, agentKind }: FeedRowProps & { item: NativeConversationItem }): ReactNode {
  if (isRecoveryReply(item, agentKind)) return <ChimeraRecovery text={item.text} />
  if (item.role === "user") return <UserMessage id={item.key} text={item.text} />
  if (item.role === "assistant") {
    return (
      <div className="flex justify-start px-4 py-2">
        <div className={`min-w-0 max-w-full text-body-dense text-lw-text ${item.isStreaming ? "opacity-80" : ""}`}>
          <ReviewMessageBody body={item.text} />
          {item.isStreaming && <span className="ml-0.5 animate-pulse">▋</span>}
        </div>
      </div>
    )
  }
  return null
}

// Something the agent did or asks: a tool call standing alone, a shell
// command, a permission request or a question.
function actionRow({ item, agentKind, onPermission, onQuestion, ...row }: FeedRowProps & { item: NativeConversationItem }): ReactNode {
  // Every other tool call is in a "tools" block.
  if (item.role === "tool" && item.tool) return <ToolRow tool={item.tool} {...row} />
  if (item.role === "bang" && item.bang) return <BangResult bang={item.bang} />
  if (item.permission) return <PermissionCard permission={item.permission} agentKind={agentKind} onResolve={onPermission} />
  if (item.question) return <NativeQuestionCard question={item.question} askedBy={agentToolName(agentKind)} onAnswer={onQuestion} onDismiss={onQuestion} />
  return null
}

// A user turn. Legato's own messages arrive as user turns; they are drawn
// apart from what the person typed.
function UserMessage({ id, text }: { id: string; text: string }) {
  const peerReeve = parseReeveMessage(text)
  // Another instance's Reeve wrote this: its own block, marked with the
  // Reeve's crown and the instance.
  if (peerReeve) {
    return (
      <div className="flex justify-end px-4 py-2">
        <div
          aria-label={`Message from the Reeve on ${peerReeve.instance}`}
          className="max-w-[75%] rounded-lg border border-lw-line-strong bg-lw-surface px-3 py-2 text-sm text-lw-text whitespace-pre-wrap break-words"
        >
          <div className="mb-1 flex flex-wrap items-center gap-x-2 text-xs font-medium text-lw-text-2">
            <span className="flex items-center gap-1.5"><Crown aria-hidden="true" size={12} className="shrink-0" />From the Reeve on {peerReeve.instance}</span>
            <span className="text-lw-text-2">{peerReeve.role}</span>
          </div>
          <div>{peerReeve.body}</div>
        </div>
      </div>
    )
  }
  // A message Legato wrote or carried. Its words are drawn in the Legato
  // message accent (DESIGN.md § Sanctions, LEG-870), apart from the operator's.
  const legato = parseLegatoMessage(text)
  if (legato) {
    // Something that happened (a change set ran, Legato restarted): one line
    // among the steps, not a message anyone wrote.
    if (legato.event) return <LegatoEventRow id={id} label={legato.label} body={legato.body} />
    // Another agent wrote this and Legato only carried it, so it has a look
    // of its own, labelled with who sent it.
    const { peer } = legato
    if (peer !== undefined) {
      return (
        <div className="flex justify-end px-4 py-2">
          <div
            aria-label={peer ? `Message from agent ${peer}` : "Message from another agent"}
            className="max-w-[75%] rounded-lg border border-lw-line-strong bg-lw-surface px-3 py-2 text-sm text-lw-text whitespace-pre-wrap break-words"
          >
            <div className="mb-1 flex items-center gap-1.5 text-xs font-medium text-lw-text-2">
              <Bot aria-hidden="true" size={12} className="shrink-0" />
              <span>Agent{peer && <> <span className="font-lw-mono font-normal text-lw-text">{peer}</span></>}</span>
            </div>
            <div>{legato.body}</div>
          </div>
        </div>
      )
    }
    return (
      <div className="flex justify-end px-4 py-2">
        <div
          aria-label={`Message from Legato: ${legato.label}`}
          className="max-w-[75%] rounded-lg border border-lw-notice-line bg-lw-notice-soft px-3 py-2 text-sm text-lw-text whitespace-pre-wrap break-words"
        >
          <div className="mb-1 flex items-center gap-1.5 text-xs font-medium text-lw-notice">
            <Info aria-hidden="true" size={12} className="shrink-0" />
            <span>Legato · {legato.label}</span>
          </div>
          <div>{legato.body}</div>
        </div>
      </div>
    )
  }
  return (
    <div className="flex justify-end px-4 py-2">
      <div className="max-w-[min(520px,85%)] rounded-[10px_10px_2px_10px] border border-lw-line-strong bg-lw-selected px-3 py-2 text-body-dense text-lw-text whitespace-pre-wrap break-words">
        {text}
      </div>
    </div>
  )
}

// A tool call that stands alone: something the agent showed or said, a line
// for the operator's rail, or a subagent, as its tile's link or its card.
function ToolRow({ tool, agentId, tiles, onOpenUIItem }: Omit<FeedRowProps, "onPermission" | "onQuestion"> & { tool: ToolCallItem }) {
  const uiCall = shownUICall(tool)
  if (uiCall) return <AgentUICallCard call={uiCall} agentId={agentId} onOpen={onOpenUIItem} />
  const said = speakText(tool)
  if (said !== null) return <SaidBubble text={said} status={speakFailed(tool) ? "not_spoken" : undefined} />
  const posted = forOperatorCall(tool)
  if (posted) return <ForOperatorLine kind={posted.kind} title={posted.title} />
  const page = shownPageCall(tool)
  if (page) return <KnowledgePageCard call={page} agentId={agentId} />
  const tile = tiles.show ? tiles.all.find((each) => each.id === tool.key) : undefined
  if (tile) {
    return <SubagentLink tile={tile} highlighted={tiles.highlighted === tile.id} onOpen={() => tiles.onFocus(tile.id)} onHighlight={tiles.onHighlight} />
  }

  return <SubagentCard tool={tool} nodes={tiles.nodes} />
}

// A shell command the operator ran from the message box, and what it printed.
function BangResult({ bang: b }: { bang: NonNullable<NativeConversationItem["bang"]> }) {
  const pending = b.exitCode === -1
  const success = b.exitCode === 0
  return (
    <div className={`mx-4 my-1.5 overflow-hidden rounded-lg border bg-lw-surface ${bangBorder(pending, success)}`}>
      <div className="flex items-center gap-2 px-3 py-1.5">
        <Chip icon={Terminal}>bash</Chip>
        <span className="truncate font-lw-mono text-xs text-lw-text">{b.command}</span>
        {!pending && (
          <span className={`text-xs ml-auto shrink-0 ${success ? "text-lw-text-2" : "text-lw-error"}`}>
            exit {b.exitCode}{b.timedOut ? " (timed out)" : ""}
          </span>
        )}
        {pending && <span className="ml-auto text-xs text-lw-text-2 animate-pulse">running…</span>}
      </div>
      {!pending && <BangOutput stdout={b.stdout} stderr={b.stderr} />}
    </div>
  )
}

function bangBorder(pending: boolean, success: boolean): string {
  if (pending) return "border-lw-line-strong"
  return success ? "border-lw-line" : "border-lw-error/50"
}

function BangOutput({ stdout, stderr }: { stdout: string; stderr: string }) {
  if (!stdout && !stderr) return null
  return (
    <div className="border-t border-lw-line px-3 py-2">
      {stdout && <pre className="font-lw-mono text-xs text-lw-text whitespace-pre-wrap max-h-60 overflow-y-auto">{stdout}</pre>}
      {stderr && <pre className="font-lw-mono text-xs text-lw-error whitespace-pre-wrap max-h-40 overflow-y-auto mt-1">{stderr}</pre>}
    </div>
  )
}

// Shown in place of the conversation when the panel found no session to
// speak to.
function NoEndpoint({ agentKind, error }: { agentKind?: string; error: string }) {
  return (
    <div className="flex h-full items-center justify-center">
      <div className="text-center">
        <p className="mb-2 text-lw-text-2">{isChimeraKind(agentKind) ? "No Chimera endpoint discovered" : `No ${agentToolName(agentKind)} bridge connected`}</p>
        <p className="text-xs text-lw-text-2">{error}</p>
      </div>
    </div>
  )
}

// How many calls of a long run stay in view; the ones before them fold behind a count.
const VISIBLE_TOOL_CALLS = 5

// "3 read · 2 bash": the tools some calls used, the most used first.
function toolCounts(tools: ToolCallItem[]): string {
  const counts = new Map<string, number>()
  for (const tool of tools) {
    const name = toolDisplayName(tool.toolName)
    counts.set(name, (counts.get(name) ?? 0) + 1)
  }
  return [...counts].sort((a, b) => b[1] - a[1]).map(([name, count]) => `${count} ${name}`).join(" · ")
}

const StepGroup = memo(function StepGroup({ agentId, rows }: { agentId: string; rows: NativeConversationItem[] }) {
  const [showEarlier, setShowEarlier] = useKeptState(`${rows[0].key}:earlier`, false)
  const tools = rows.flatMap((row) => row.tool ? [row.tool] : [])
  // Several rows share one border. What a tool call does when it stands alone
  // depends on the other calls only: a thought beside it changes nothing.
  const boxed = rows.length > 1
  const grouped = tools.length > 1
  // A lone read or a lone thought stays a bare line.
  const bare = !boxed && (rows[0].role === "reasoning" || rows[0].tool?.toolName === "read")
  // The count takes a line of its own, so it must stand for at least two calls.
  const earlier = tools.length > VISIBLE_TOOL_CALLS + 1 ? tools.length - VISIBLE_TOOL_CALLS : 0
  let first = 0
  if (earlier > 0 && !showEarlier) {
    // The first call that stays in view, and the thoughts that led to it.
    first = rows.indexOf(rows.filter((row) => row.tool)[earlier])
    while (first > 0 && rows[first - 1].role === "reasoning") first--
  }
  const label = tools.length === 0 ? "Thinking" : tools.length === 1 ? "1 tool call" : `${tools.length} tool calls`

  return (
    <div
      role={boxed ? "group" : undefined}
      aria-label={boxed ? label : undefined}
      className={bare ? "mx-4 my-1" : "mx-4 my-1.5 divide-y divide-lw-line overflow-hidden rounded-lg border border-lw-line bg-lw-surface"}
    >
      {earlier > 0 && (
        <button
          aria-expanded={showEarlier}
          className="flex w-full items-center gap-2 px-3 py-1 text-left text-xs text-lw-text-2 transition-colors hover:text-lw-text"
          onClick={() => setShowEarlier(!showEarlier)}
        >
          <span className="shrink-0">{earlier} earlier tool calls</span>
          <span className="min-w-0 truncate">{toolCounts(tools.slice(0, earlier))}</span>
          <DisclosureIcon open={showEarlier} className="ml-auto" />
        </button>
      )}
      {rows.slice(first).map((row) => row.tool
        ? <ToolCallCard key={row.key} agentId={agentId} tool={row.tool} grouped={grouped} />
        : <ThinkingRow key={row.key} item={row} boxed={boxed} />)}
    </div>
  )
}, (prev, next) => prev.agentId === next.agentId && prev.rows.length === next.rows.length && prev.rows.every((row, index) => row === next.rows[index]))

// What the agent thought, as one quiet line that opens to all of it. While
// the thought is still arriving the line follows it; afterwards it shows how
// the thought began.
const ThinkingRow = memo(function ThinkingRow({ item, boxed }: { item: NativeConversationItem; boxed: boolean }) {
  const [expanded, setExpanded] = useKeptState(`${item.key}:open`, false)
  const lines = plainText(item.text).split("\n")
  const line = item.isStreaming ? lines[lines.length - 1] : lines[0]

  return (
    <div>
      <button
        aria-expanded={expanded}
        className={`flex w-full items-center gap-2 text-left text-xs ${boxed ? "px-3 py-1" : "px-1 py-0.5"}`}
        onClick={() => setExpanded(!expanded)}
      >
        <Chip className="italic">Thinking</Chip>
        <span className="min-w-0 truncate italic text-lw-text-2">{line}</span>
        {item.isStreaming && <span aria-hidden="true" className="shrink-0 animate-pulse text-lw-text-2">▋</span>}
        <DisclosureIcon open={expanded} className="ml-auto" />
      </button>
      {expanded && (
        <div className={`text-xs text-lw-text-2 ${boxed ? "border-t border-lw-line px-3 py-2" : "px-1 py-1"}`}>
          <ReviewMessageBody body={item.text} />
        </div>
      )}
    </div>
  )
})

// One row of a StepGroup, which draws the border around it.
// HookRunRows are managed hook runs that did not pass, each drawn as a
// Legato event: one line, which opens to the hook's feedback.
function HookRunRows({ runs }: { runs?: AgentManagedHookRun[] }) {
  if (!runs?.length) return null
  return <>{runs.map((run, index) => (
    <LegatoEventRow key={`${run.at}-${run.hook}-${index}`} id={`${run.at}-${run.hook}-${index}`} label="hook" body={[hookRunLine(run), run.feedback && run.feedback !== hookRunLine(run) ? run.feedback : ""].filter(Boolean).join("\n\n")} />
  ))}</>
}

// LegatoEventRow is an event Legato told the agent of, drawn as a tool call
// is: one line with a summary, which opens to the whole text.
function LegatoEventRow({ id, label, body }: { id: string; label: string; body: string }) {
  const [expanded, setExpanded] = useKeptState(`${id}:open`, false)
  const summary = legatoEventSummary(label, body)
  const failed = /\b\d+ failed\b|denied|rolled back/.test(summary)
  return (
    <div className="px-4 py-1">
      <div className="rounded-md border border-lw-line bg-lw-surface">
        <button
          type="button"
          aria-expanded={expanded}
          className="flex w-full min-w-0 items-center gap-2 px-3 py-1 text-left"
          onClick={() => setExpanded(!expanded)}
        >
          <Chip tone="notice">Legato · {label}</Chip>
          <span className={`min-w-0 truncate font-lw-mono text-xs ${failed ? "text-lw-error" : "text-lw-text-2"}`}>{summary}</span>
          <DisclosureIcon open={expanded} className="ml-auto" />
        </button>
        {expanded && (
          <div className="max-h-96 overflow-auto border-t border-lw-line px-3 py-2 font-lw-mono text-xs text-lw-text whitespace-pre-wrap break-words">
            {body.trim()}
          </div>
        )}
      </div>
    </div>
  )
}

// ForOperatorLine is an agent's for_operator call, drawn as one line: what
// it put in the operator's rail.
function ForOperatorLine({ kind, title }: { kind: string; title: string }) {
  return (
    <div className="px-4 py-1.5">
      <div className="inline-flex max-w-full items-center gap-2 rounded-lg border border-lw-line bg-lw-surface px-2.5 py-1.5 text-xs text-lw-text-2">
        <Bell size={13} aria-hidden="true" className="shrink-0 text-lw-needs" />
        <span className="min-w-0 truncate"><b className="font-medium text-lw-text">for_operator</b>{kind ? ` · ${kind}` : ""} · {title}</span>
        <span className="shrink-0 text-lw-needs">→ in your rail</span>
      </div>
    </div>
  )
}
