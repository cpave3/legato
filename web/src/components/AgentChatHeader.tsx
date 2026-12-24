import { createPortal } from "react-dom"
import { useMenuLayer } from "./ui/useMenuLayer"
import { useRef, useState, type ReactNode } from "react"
import { ArrowLeft, Crown, FileDiff, LayoutGrid, List, Mic, MoreHorizontal, PanelRight, Puzzle, Sparkles } from "lucide-react"
import { Link, useInRouterContext } from "react-router-dom"
import { cn } from "../lib/utils"
import { PluginsButton } from "./PluginsButton"
import { entriesOf, shownBadge, type AgentPlugin } from "../lib/plugins"
import { AgentKindBadge } from "./AgentKindBadge"
import { AgentStageChip, type AgentStageInfo } from "./AgentStageChip"
import { SubagentsLine } from "./SubagentTree"
import { AskReeve, type AskReeveHandle } from "./AskReeve"
import { useMediaQuery } from "../hooks/useMediaQuery"
import { useReeveName } from "../lib/reeveName"
import type { BackgroundJob } from "../lib/agentWire"
import type { AgentMenuEntry } from "../lib/agentMenu"
import { totalsInWords, type ChangesTotals } from "../lib/agentChanges"
import { SlotTabs } from "./SlotTabs"
import { ShellButton } from "./ShellButton"
import { DecisionLink, WorkLine } from "./WorkLine"
import type { CardWork } from "../lib/card-work-types"

// shell: your own shell beside the card's agents (LEG-1112), which is never
// idle, working or waiting for you.
export type AgentChatState = "needs-you" | "running" | "background" | "error" | "idle" | "shell"

interface AgentChatHeaderProps {
  state: AgentChatState
  // How long the agent has been in that state.
  time?: string
  // What a held stop waits on while its managed stop hooks run ("checking
  // codeeval"), said beside Running.
  gate?: string
  title: string
  taskId: string
  agentKind?: string
  // The engram the agent runs as, shown beside its tool.
  engram?: string
  native?: boolean
  // Small things worth saying beside the title: a mode, a sync, an error.
  notes?: ReactNode
  // The pull request of the agent's task, when it has one.
  pullRequest?: number
  panels?: SidePanelsProps
  // How the agent's subagents are shown, when it has any.
  subagents?: SubagentSwitchProps
  // What the agent runs in the background: its subagents, at any depth,
  // are counted beside the title and open as a tree.
  backgroundJobs?: BackgroundJob[]
  // Brings what the agent waits on into view.
  onShowRequest?: () => void
  // The brief to ask the Reeve about the agent with, offered while it needs
  // the person; none for the Reeve itself.
  askReeve?: string
  // The workflow run the agent was opened from: a way back to it.
  workflowRun?: string
  menu: AgentMenuEntry[]
  // Where the agent's work stands; none for an agent with no stage (the
  // Reeve). It adds Set stage to the menu.
  stage?: AgentStageInfo
  // The state of the work item the agent is tied to and its decision, which
  // the agent lists leave out (LEG-873); none for none.
  work?: CardWork
}

const chips: Record<AgentChatState, { glyph: string; label: string; tone: string }> = {
  "needs-you": { glyph: "◆", label: "Needs you", tone: "bg-lw-needs-soft text-lw-needs" },
  running: { glyph: "●", label: "Running", tone: "bg-lw-live-soft text-lw-live" },
  background: { glyph: "◌", label: "Background", tone: "bg-lw-live-soft text-lw-live" },
  error: { glyph: "✕", label: "Error", tone: "bg-lw-error-soft text-lw-error" },
  idle: { glyph: "○", label: "Idle", tone: "bg-lw-idle-soft text-lw-text-2" },
  shell: { glyph: "", label: "Your shell", tone: "bg-lw-idle-soft text-lw-text-2" },
}

// What can be opened in the column beside an agent's chat.
export type SidePanel = "related" | "artifacts" | "changes"

export interface SidePanelsProps {
  // The panel open now, if any.
  open: SidePanel | null
  // live: something related is still in progress, such as a review being captured.
  related: { count: number; live: boolean }
  // fresh: artifacts the person has not looked at yet.
  artifacts: { count: number; fresh: number }
  // What the agent's work has changed; null while that is not known, or
  // cannot be read.
  changes?: ChangesTotals | null
  // Opens a panel, or closes it when it is the one open.
  onSelect: (panel: SidePanel) => void
  // A studio the agent opened for the person to record in.
  studio?: { onOpen: () => void }
  // The plugins that add entries to the agent's Plugins menu.
  plugins?: { items: AgentPlugin[]; onOpen: (name: string, entry: number) => void }
}

// The way into the studio, where the person records. A studio is a tool, not
// something the agent made to be read, so it is offered by itself and is not
// counted with the artifacts.
function StudioButton({ onOpen }: { onOpen: () => void }) {
  return (
    <button
      type="button"
      onClick={onOpen}
      aria-label="Studio"
      title="The studio, where you record"
      className="flex h-[30px] shrink-0 items-center gap-1.5 rounded-md border border-lw-line-strong bg-lw-raised px-3 text-xs text-lw-text transition-colors hover:border-[var(--theme-border,#4a4955)]"
    >
      <Mic size={12} />
      <span className="hidden sm:inline">Studio</span>
    </button>
  )
}

export interface SubagentSwitchProps {
  total: number
  running: number
  view: "inline" | "tiles"
  onView: (view: "inline" | "tiles") => void
}

// SubagentSwitch chooses whether subagents are drawn in the conversation or
// as tiles beside it.
export function SubagentSwitch({ total, running, view, onView }: SubagentSwitchProps) {
  const look = (option: "inline" | "tiles") => cn(segment, view === option ? "bg-lw-selected text-lw-text" : "text-lw-text-2 hover:text-lw-text")
  return (
    <div role="group" aria-label="Sub-agents" className="flex shrink-0 rounded-md border border-lw-line bg-lw-surface p-0.5">
      <button type="button" aria-pressed={view === "inline"} aria-label="Inline" title="Sub-agents in the conversation" onClick={() => onView("inline")} className={look("inline")}>
        <List size={12} aria-hidden="true" /><span className="hidden lg:inline">Inline</span>
      </button>
      <button
        type="button"
        aria-pressed={view === "tiles"}
        aria-label={`Tiles (${total})${running > 0 ? `, ${running} running` : ""}`}
        title="Sub-agents as tiles beside the conversation"
        onClick={() => onView("tiles")}
        className={look("tiles")}
      >
        <LayoutGrid size={12} aria-hidden="true" /><span className="hidden lg:inline">Tiles</span>
        <span className="font-lw-mono text-lw-text-2">{total}</span>
        {running > 0 && <span aria-hidden="true" className="size-1.5 rounded-full bg-lw-live" />}
      </button>
    </div>
  )
}

const segment = "flex h-[26px] items-center gap-1.5 rounded px-2.5 text-xs transition-colors disabled:cursor-default disabled:opacity-50"

const relatedLabel = ({ count, live }: SidePanelsProps["related"]) => `Related work (${count})${live ? ", in progress" : ""}`
const artifactsLabel = ({ count, fresh }: SidePanelsProps["artifacts"]) => `Artifacts (${count})${fresh > 0 ? `, ${fresh} new` : ""}`

const changesLabel = (changes: ChangesTotals | null | undefined) => changes ? `Changes (${totalsInWords(changes)})` : "Changes"

// SidePanelSwitch chooses what the column beside the chat shows: the work
// related to the agent's task, what the agent has shown, or what its work has
// changed.
export function SidePanelSwitch({ open, related, artifacts, changes, onSelect, studio, plugins }: SidePanelsProps) {
  const look = (panel: SidePanel) => cn(segment, open === panel ? "bg-lw-selected text-lw-text" : "text-lw-text-2 enabled:hover:text-lw-text")
  return (
    <>
      {studio && <StudioButton onOpen={studio.onOpen} />}
      {plugins && <PluginsButton {...plugins} />}
      <div role="group" aria-label="Side panel" className="flex shrink-0 rounded-md border border-lw-line bg-lw-surface p-0.5">
        <button
          type="button"
          aria-pressed={open === "related"}
          aria-label={relatedLabel(related)}
          title="Plans, reviews and pull requests of this agent's task"
          onClick={() => onSelect("related")}
          className={look("related")}
        >
          Related <span className="font-lw-mono text-lw-text-2">{related.count}</span>
          {related.live && <span aria-hidden="true" className="size-1.5 rounded-full bg-lw-live" />}
        </button>
        <button
          type="button"
          aria-pressed={open === "artifacts"}
          aria-label={artifactsLabel(artifacts)}
          title={artifacts.count > 0 ? "What this agent has shown" : "This agent has shown nothing yet"}
          disabled={artifacts.count === 0}
          onClick={() => onSelect("artifacts")}
          className={look("artifacts")}
        >
          Artifacts <span className="font-lw-mono">{artifacts.count}</span>
          {artifacts.fresh > 0 && <span aria-hidden="true" className="size-1.5 rounded-full bg-lw-link" />}
        </button>
        <button
          type="button"
          aria-pressed={open === "changes"}
          aria-label={changesLabel(changes)}
          title="What this agent's work has changed"
          onClick={() => onSelect("changes")}
          className={look("changes")}
        >
          Changes
          {changes && changes.files > 0 && <span className="font-lw-mono"><span className="text-lw-done">+{changes.added}</span> <span className="text-lw-needs">−{changes.removed}</span></span>}
        </button>
      </div>
    </>
  )
}

// The line an agent's chat opens with, whether Legato drives the agent
// natively or through its terminal: what it is doing, the task, and what can
// be done with it. On a phone, where the conversation needs the height, it is
// one line of what the agent is doing and the More actions menu, which holds
// the rest; a way back to a workflow run takes a line above it, with Needs you.
export function AgentChatHeader({ state, time, gate, title, taskId, agentKind, engram, native = false, notes, pullRequest, panels, subagents, backgroundJobs, onShowRequest, askReeve, workflowRun, menu, stage, work }: AgentChatHeaderProps) {
  const chip = chips[state]
  const phone = useMediaQuery(phoneQuery)
  const routed = useInRouterContext()
  const reeve = useReeveName()
  const [asker, setAsker] = useState<AskReeveHandle | null>(null)
  const [stageOpen, setStageOpen] = useState(false)
  const asking = state === "needs-you" && askReeve !== undefined
  const entries: AgentMenuEntry[] = [
    ...(phone ? phoneEntries({ asking: asking && routed, reeve: reeve.mid, ask: () => asker?.ask(), panels, subagents }) : []),
    ...(stage ? [{ label: "Set stage", onSelect: () => setStageOpen(true) }] : []),
    ...menu,
  ]
  const fresh = phone ? panels?.artifacts.fresh ?? 0 : 0
  // On a phone the agent picker above says how long; the time is left out.
  const gateText = state === "running" && gate ? ` · ${gate}` : ""
  const chipText = <>{chip.glyph && <span aria-hidden="true">{chip.glyph} </span>}{chip.label}{gateText}{time && <span className="max-sm:hidden"> {time}</span>}</>
  const chipClass = cn("shrink-0 rounded-sm px-2 text-xs font-medium tabular-nums", chip.tone)
  const request = state === "needs-you" && onShowRequest
    ? <button type="button" onClick={onShowRequest} aria-label="Needs you" className={cn(chipClass, "max-sm:h-11")}>{chipText}</button>
    : null

  return (
    <>
      {workflowRun && !phone && <BackToWorkflow runId={workflowRun} line />}
      <header className="flex shrink-0 flex-wrap items-center justify-between gap-2 border-b border-[var(--theme-border,#222228)] bg-lw-ground px-3 py-1 font-lw text-[13px] text-lw-text max-sm:gap-y-0 sm:gap-3 sm:px-4 sm:py-2.5 md:px-6">
        {workflowRun && phone && (
          <div className="flex w-full items-center justify-between gap-2">
            <BackToWorkflow runId={workflowRun} />
            {request}
          </div>
        )}
        {/* Wider, the controls move to a line of their own only when they
            would leave this less than 20rem. */}
        <div className="flex min-w-0 flex-1 items-center gap-2 sm:flex-[1_1_20rem] sm:gap-3">
          {/* The picker says what the agent is doing on a phone; a request to
              bring into view stays. */}
          {request
            ? !(workflowRun && phone) && request
            : <span className={cn(chipClass, "max-sm:hidden")}>{chipText}</span>}
          {stage && <AgentStageChip info={stage} open={stageOpen} onOpenChange={setStageOpen} />}
          {/* On a phone the agent picker above names the agent. On a crowded
              wider screen the title gives way first; the stage, the ID, the
              tool and the sub-agents only once it has gone, and never over
              what is beside them. */}
          <h2 title={title} className="m-0 min-w-0 shrink-[1000] truncate text-[15px] font-semibold max-sm:sr-only">{title}</h2>
          <span className="hidden min-w-0 shrink truncate font-lw-mono text-xs text-lw-faint sm:inline">{taskId}{pullRequest ? ` · PR #${pullRequest}` : ""}</span>
          {agentKind !== undefined && <AgentKindBadge kind={agentKind} engram={engram} isNative={native} className="hidden min-w-0 shrink overflow-hidden md:inline-flex" />}
          <SubagentsLine jobs={backgroundJobs} className="max-w-full shrink" touch />
          <HeaderWork work={work} routed={routed} />
          {notes && <span className="flex min-w-0 items-center gap-2 truncate text-xs text-lw-text-2">{notes}</span>}
          {/* On a phone More actions asks; this keeps the dialog and any error. */}
          {asking && phone && <AskReeve brief={askReeve} hidden ref={setAsker} />}
        </div>
        <div className="flex max-w-full shrink-0 flex-wrap items-center justify-end gap-2 sm:ml-auto">
          {!phone && asking && <AskReeve brief={askReeve} />}
          {!phone && subagents && subagents.total > 0 && <SubagentSwitch {...subagents} />}
          {!phone && panels && <SidePanelSwitch {...panels} />}
          <ShellButton agentId={taskId} />
          <AgentMoreMenu entries={entries} touch label={fresh > 0 ? `More actions, ${fresh} new artifact${fresh === 1 ? "" : "s"}` : undefined} marked={fresh > 0} />
        </div>
        {/* The other agents of its task; on a phone they are under the picker. */}
        {!phone && <SlotTabs taskId={taskId} className="basis-full" />}
      </header>
    </>
  )
}

// HeaderWork is the state of the agent's work item and its decision, which
// the agent lists leave out (LEG-873). The state shows on the widest screens
// only, and gives way before the title; the decision stays at every size,
// where a router can follow it.
function HeaderWork({ work, routed }: { work?: CardWork; routed: boolean }) {
  return <>
    <WorkLine work={work} className="hidden min-w-0 max-w-[22rem] shrink-[4000] 2xl:flex" />
    {routed && work?.decision && (
      <DecisionLink work={work} className="inline-flex h-[26px] shrink-0 items-center rounded-md border border-lw-line-strong bg-lw-raised px-2.5 text-xs font-medium text-lw-text transition-colors hover:bg-lw-selected max-sm:h-8" />
    )}
  </>
}

// Tailwind's max-sm: narrower than its sm breakpoint, 640px.
const phoneQuery = "(max-width: 639px)"

// What More actions holds on a phone beyond the agent's menu: what a wider
// header shows as buttons.
function phoneEntries({ asking, reeve, ask, panels, subagents }: {
  asking: boolean
  reeve: string
  ask: () => void
  panels?: SidePanelsProps
  subagents?: SubagentSwitchProps
}): AgentMenuEntry[] {
  const entries: AgentMenuEntry[] = []
  if (asking) entries.push({ label: `Ask ${reeve}`, icon: <Crown size={12} aria-hidden="true" />, onSelect: ask })
  if (panels) {
    entries.push({ label: relatedLabel(panels.related), icon: <PanelRight size={12} aria-hidden="true" />, onSelect: () => panels.onSelect("related") })
    entries.push({ label: artifactsLabel(panels.artifacts), icon: <Sparkles size={12} aria-hidden="true" />, disabled: panels.artifacts.count === 0, onSelect: () => panels.onSelect("artifacts") })
    entries.push({ label: changesLabel(panels.changes), icon: <FileDiff size={12} aria-hidden="true" />, onSelect: () => panels.onSelect("changes") })
    for (const plugin of panels.plugins?.items ?? []) {
      entriesOf(plugin).forEach((entry, index) => {
        const badge = shownBadge(entry.badge)
        entries.push({ label: badge ? `${entry.label} (${badge})` : entry.label, icon: <Puzzle size={12} aria-hidden="true" />, onSelect: () => panels.plugins?.onOpen(plugin.name, index) })
      })
    }
    if (panels.studio) entries.push({ label: "Studio", icon: <Mic size={12} aria-hidden="true" />, onSelect: panels.studio.onOpen })
  }
  if (subagents && subagents.total > 0) entries.push(subagentViewEntry(subagents))
  return entries
}

// The sub-agent switch as one entry of the ⋯ menu: the other view.
function subagentViewEntry({ total, view, onView }: SubagentSwitchProps): AgentMenuEntry {
  return view === "inline"
    ? { label: `Sub-agents as tiles (${total})`, icon: <LayoutGrid size={12} aria-hidden="true" />, onSelect: () => onView("tiles") }
    : { label: "Sub-agents in the conversation", icon: <List size={12} aria-hidden="true" />, onSelect: () => onView("inline") }
}

// The way back to the workflow run an agent was opened from. line: a line of
// its own above the header, so it never covers the controls.
export function BackToWorkflow({ runId, line = false }: { runId: string; line?: boolean }) {
  return (
    <Link
      to={`/workflows/runs/${encodeURIComponent(runId)}`}
      className={cn(
        "flex min-h-11 shrink-0 items-center gap-1.5 text-xs text-lw-link hover:underline",
        line && "border-b border-[var(--theme-border,#222228)] bg-lw-ground px-3 sm:min-h-8 sm:px-4 md:px-6",
      )}
    >
      <ArrowLeft size={12} aria-hidden="true" />Back to workflow
    </Link>
  )
}

// The ⋯ button and the menu of an agent's other actions, or of another
// row's, named by label.
// touch: a full-size target on a phone. marked: a dot for something new inside.
export function AgentMoreMenu({ entries, label = "More actions", touch, marked }: { entries: AgentMenuEntry[]; label?: string; touch?: boolean; marked?: boolean }) {
  const [open, setOpen] = useState(false)
  const box = useRef<HTMLDivElement>(null)
  const trigger = useRef<HTMLButtonElement>(null)
  useMenuLayer({ open, onOpen: () => setOpen(true), onClose: () => setOpen(false), containerRef: box, triggerRef: trigger, align: "right" })
  const plain = entries.filter((entry) => !entry.danger)
  const danger = entries.filter((entry) => entry.danger)

  if (entries.length === 0) return null

  const item = (entry: AgentMenuEntry) => (
    <button
      key={entry.label}
      type="button"
      role="menuitem"
      disabled={entry.disabled}
      onClick={() => { setOpen(false); trigger.current?.focus(); entry.onSelect() }}
      className={cn(
        "flex w-full items-center gap-2 px-3 py-1.5 text-left text-xs transition-colors disabled:opacity-50",
        entry.danger ? "text-lw-error hover:bg-lw-error-soft" : "text-lw-text hover:bg-lw-raised",
      )}
    >
      {entry.icon}
      {entry.label}
    </button>
  )

  return (
    <div className="relative">
      <button
        type="button"
        ref={trigger}
        aria-label={label}
        title={label}
        aria-haspopup="menu"
        aria-expanded={open}
        onClick={() => setOpen((value) => !value)}
        className={cn("relative flex h-[30px] w-[30px] items-center justify-center rounded-md border border-lw-line-strong text-lw-text hover:border-[var(--theme-border,#4a4955)]", touch && "max-sm:size-11", open ? "bg-lw-selected" : "bg-lw-raised")}
      >
        <MoreHorizontal size={14} />
        {marked && <span aria-hidden="true" className="absolute right-1 top-1 size-1.5 rounded-full bg-lw-link" />}
      </button>
      {open && createPortal(
        <div ref={box} role="menu" className="absolute right-0 top-full z-30 mt-1 max-h-[60vh] min-w-[200px] max-w-[calc(100vw-2rem)] overflow-y-auto rounded-md border border-lw-line-strong bg-lw-surface py-1 shadow-xl">
          {plain.map(item)}
          {danger.length > 0 && plain.length > 0 && <div className="my-1 border-t border-lw-line" />}
          {danger.map(item)}
        </div>, document.body
      )}
    </div>
  )
}
