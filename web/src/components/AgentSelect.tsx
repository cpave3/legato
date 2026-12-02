import { useCallback, useState, useRef, useEffect, type KeyboardEvent, type ReactNode, type RefObject } from "react"
import type { AgentInfo } from "../lib/agentWire"
import { cn } from "../lib/utils"
import { ChevronDown, ChevronRight, LayoutGrid, Plus } from "lucide-react"
import { AgentKindBadge, HostNetworkBadge, UnsandboxedBadge } from "./AgentKindBadge"
import { agentToolLabel, isAgentToolInForeground } from "../lib/agentKind"
import { formatAgentTime, stateSeconds } from "../lib/agentList"
import { taskEntries, taskGroupOf, taskSections, type TaskEntry, type TaskGroup, type TaskSlot } from "../lib/agentTasks"
import { AgentDot } from "./AgentDot"
import { NeedsPill, SwarmChip } from "./AgentSidebarTask"
import { taskGroupName, useCollapsedReason } from "../lib/agentRows"
import { useTaskCollapse, type TaskCollapse } from "./agent-groups/useTaskCollapse"
import { filterByStage, glanceLabels, glanceSection, needsYouOutside, stageLabel, unreadDone, type GlanceSection, type WorkStage } from "../lib/agentStage"
import { FinishedReason, NeedsYouLine, ReeveWaitLine, StageLine, StageTrack } from "./StageTrack"
import { StageMenu } from "./StageMenu"
import { WorkLine } from "./WorkLine"
import { subagentsLabel } from "../lib/agentGlance"
import { reeveWash } from "./ReeveEntry"
import { agentGroupLayout } from "../lib/agentGroups"
import type { AgentGrouping } from "./agent-groups/useAgentGroups"

function ActivityDot({ activity }: { activity: string }) {
  switch (activity) {
    case "working":
      return <span className="inline-flex size-2 shrink-0 rounded-full bg-lw-live" title="Working" />
    case "waiting":
      return <span className="inline-flex size-2 shrink-0 rounded-full bg-lw-needs" title="Waiting" />
    case "background":
      // Its turn ended with a shell or subagent of its own still running.
      return <span className="inline-flex size-2 shrink-0 rounded-full bg-lw-live" title="Background work running" />
    case "error":
      return <span className="inline-flex size-2 shrink-0 rounded-full bg-lw-error" title="Error" />
    default:
      return <span className="inline-flex size-2 shrink-0 rounded-full bg-[var(--theme-border,#4a4955)]" title="Idle" />
  }
}

const groupTone: Record<GlanceSection, string> = {
  "needs-you": "text-lw-needs",
  "your-turn": "text-lw-needs",
  working: "text-lw-live",
  finished: "text-lw-done",
  ended: "text-lw-text-2",
}

interface PickerState {
  group: string
  tone: string
  stage: string
  time: string
}

// The agent's group, its stage and its time, as the trigger's second line
// reads them: "◆ Needs you · Implementing · 42m".
function pickerState(agent: AgentInfo): PickerState {
  const section = glanceSection(agent)
  const [group, tone] = agent.activity === "error" ? ["Error", "text-lw-error"] : [glanceLabels[section], groupTone[section]]
  return { group, tone, stage: stageLabel(agent.stage), time: formatAgentTime(stateSeconds(agent)) }
}

// The trigger's name for the agent in view: its title, then its state, and
// in a task with several agents its slot and how many there are.
function pickerLabel(agent: AgentInfo | undefined, group?: TaskGroup): string {
  if (!agent) return "Choose an agent"
  const state = pickerState(agent)
  const label = `Agent: ${agentTitle(agent)}, ${[state.group, state.stage, state.time].filter(Boolean).join(", ").toLowerCase()}`
  const slot = group?.slots.find((item) => item.agent.task_id === agent.task_id)
  return slot ? `${label}, ${slot.label} slot, ${group!.slots.length} agents on this task` : label
}

function agentTitle(agent: AgentInfo): string {
  return agent.task_title || agent.command || agent.task_id
}

interface AgentSelectProps {
  agents: AgentInfo[]
  selectedId: string | null
  onSelect: (taskId: string) => void
  // Leads the list: the Reeve (ReeveEntry), whether or not it runs.
  reeve?: ReactNode
  // Lists the agents by group (useAgentGroups) when its mode is group.
  grouping?: AgentGrouping
  // The stage the list is filtered to (null for all) and how it changes;
  // without onStageFilter the list has no Stage menu.
  stageFilter?: WorkStage | null
  onStageFilter?: (stage: WorkStage | null) => void
}

// The badges before a row's ID: a conductor, or a worker's role.
function RoleBadge({ agent }: { agent: AgentInfo }) {
  if (agent.role === "conductor") {
    return (
      <span className="inline-flex items-center rounded bg-lw-accent/20 px-1.5 py-0.5 text-[10px] font-medium uppercase text-lw-link">
        Conductor
      </span>
    )
  }
  if (!agent.parent_task_id || !agent.role) return null
  return (
    <span className="inline-flex items-center rounded bg-lw-raised px-1.5 py-0.5 text-[10px] font-medium uppercase text-lw-text-2">
      {agent.role}
    </span>
  )
}

// A row's last line: the tool, the sandbox, a command other than the
// tool's, and the time in its state.
function AgentRowFoot({ agent }: { agent: AgentInfo }) {
  const time = formatAgentTime(stateSeconds(agent))
  return (
    <span className="flex min-w-0 items-center gap-1.5 pl-4">
      <AgentKindBadge kind={agent.agent_kind} engram={agent.engram} isNative={!!agent.has_chimera_endpoint} />
      {agent.unsandboxed && <UnsandboxedBadge />}
      {agent.docker_host_network && <HostNetworkBadge />}
      {!isAgentToolInForeground(agent.agent_kind, agent.command) && (
        <span className="min-w-0 truncate font-mono text-xs text-lw-text-2">{agent.command}</span>
      )}
      {time && <span className="ml-auto shrink-0 font-lw-mono text-xs text-lw-text-2">{time}</span>}
    </span>
  )
}

// The props every row of the tree takes: its place in the roving focus.
interface ItemProps {
  itemId: string
  active: string | null
}

// A tree row's own attributes: one row takes the tab stop at a time.
function itemAttrs({ itemId, active }: ItemProps) {
  return {
    role: "treeitem",
    "data-item": itemId,
    tabIndex: itemId === active ? 0 : -1,
  } as const
}

const focusRing = "outline-none focus-visible:outline-solid focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-[var(--theme-focus,var(--color-lw-link))]"

// The selected row's accent bar on its left inside edge. An element, not a
// shadow: the named themes give raised surfaces a shadow of their own.
function SelectedBar() {
  return <span aria-hidden="true" className="pointer-events-none absolute inset-y-0 left-0 w-[3px] bg-lw-accent" />
}

function AgentRow({ agent, selected, onSelect, ...item }: { agent: AgentInfo; selected: boolean; onSelect: (taskId: string) => void } & ItemProps) {
  const finished = glanceSection(agent) === "finished"
  const unread = unreadDone(agent)
  const subagents = subagentsLabel(agent.background_jobs)
  return (
    <div
      {...itemAttrs(item)}
      data-open={agent.task_id}
      data-search={`${agent.task_id} ${agent.task_title}`.toLowerCase()}
      aria-current={selected ? "true" : undefined}
      onClick={() => onSelect(agent.task_id)}
      className={cn(
        "relative flex w-full cursor-pointer flex-col gap-1 border-b border-lw-line px-3 py-2.5 text-left transition-colors last:border-b-0",
        focusRing,
        selected ? "bg-lw-raised text-lw-text" : "text-lw-text-2 hover:bg-zinc-800/60 hover:text-lw-text",
        agent.reeve && reeveWash,
      )}
    >
      {unread && <span aria-label="Unread: finished with a note for you" title="Finished with a note for you" className="absolute inset-y-1 left-0 w-[3px] rounded-r bg-lw-done" />}
      <div className="flex items-center gap-2">
        <ActivityDot activity={agent.activity} />
        <RoleBadge agent={agent} />
        <span className="text-sm font-mono truncate">{agent.task_id}</span>
      </div>

      {agent.task_title && (
        <span className="truncate pl-4 text-sm text-lw-text">{agent.task_title}</span>
      )}
      {/* Under Finished the group names the stage: a row gives only why. */}
      {finished ? <FinishedReason agent={agent} unread={unread} className="pl-4" /> : <StageLine agent={agent} className="pl-4" />}
      <WorkLine work={agent.work} className="pl-4" />
      <NeedsYouLine agent={agent} className="pl-4" />
      <ReeveWaitLine agent={agent} className="pl-4" />
      {subagents && (
        // The row is a tree item: the tree opens in the agent's header.
        <span className="truncate pl-4 text-[11px] text-lw-live">◌ {subagents}</span>
      )}
      <AgentRowFoot agent={agent} />
    </div>
  )
}

// A task with several agents: a header (its left 44px collapses it, the rest
// opens what needs the operator, else the primary), then its agents.
function TaskGroupRows({ group, collapsed, onToggle, selectedId, onSelect, active }: {
  group: TaskGroup
  collapsed: boolean
  onToggle: () => void
  selectedId: string | null
  onSelect: (taskId: string) => void
  active: string | null
}) {
  const reason = useCollapsedReason(group)
  const holdsSelected = group.slots.some((slot) => slot.agent.task_id === selectedId)
  return (
    <div className="border-b border-lw-line last:border-b-0">
      <div
        {...itemAttrs({ itemId: `task:${group.key}`, active })}
        data-open={group.openTarget.task_id}
        data-task={group.key}
        data-search={`${group.displayKey} ${group.title}`.toLowerCase()}
        aria-expanded={!collapsed}
        aria-label={`${taskGroupName(group)}: ${group.title}`}
        aria-current={collapsed && holdsSelected ? "true" : undefined}
        onClick={() => onSelect(group.openTarget.task_id)}
        className={cn(
          "relative flex min-h-11 w-full cursor-pointer items-stretch border-t border-lw-line text-left first:border-t-0",
          focusRing,
          collapsed && holdsSelected ? "bg-lw-raised" : "bg-lw-ground/60",
        )}
      >
        {collapsed && holdsSelected && <SelectedBar />}
        <span
          data-testid="task-chevron"
          aria-hidden="true"
          onClick={(event) => { event.stopPropagation(); onToggle() }}
          className="flex w-11 shrink-0 items-center justify-center text-lw-text-2"
        >
          <ChevronRight size={14} className={cn("transition-transform", !collapsed && "rotate-90")} />
        </span>
        <span className="flex min-w-0 flex-1 flex-col justify-center py-1.5 pr-3">
          <span className="flex min-w-0 items-center gap-1.5">
            <span className="min-w-0 truncate font-lw-mono text-xs font-medium text-lw-text">{group.displayKey}</span>
            {group.swarm && <SwarmChip />}
            {collapsed
              ? <span className="flex shrink-0 items-center gap-1">{group.slots.map((slot) => <AgentDot key={slot.agent.task_id} agent={slot.agent} />)}</span>
              : <span className="shrink-0 text-xs text-lw-text-2">{group.slots.length} agents</span>}
            {collapsed && <NeedsPill group={group} className="ml-auto h-5 min-w-5 text-[11px]" />}
          </span>
          {group.title && <span className="truncate text-[13px] text-lw-text">{group.title}</span>}
          {collapsed && reason && <span className={cn("truncate text-xs", reason.tone)}>{reason.text}</span>}
        </span>
      </div>
      {!collapsed && (
        <div role="group">
          {group.slots.map((slot) => (
            <SlotRow key={slot.agent.task_id} slot={slot} taskKey={group.key} selected={slot.agent.task_id === selectedId} onSelect={onSelect} active={active} />
          ))}
        </div>
      )}
    </div>
  )
}

// One agent of a task group: its slot, tool and time, then its state.
function SlotRow({ slot, taskKey, selected, onSelect, active }: { slot: TaskSlot; taskKey: string; selected: boolean; onSelect: (taskId: string) => void; active: string | null }) {
  const agent = slot.agent
  const section = glanceSection(agent)
  const finished = section === "finished"
  const time = formatAgentTime(stateSeconds(agent))
  return (
    <div
      {...itemAttrs({ itemId: `agent:${agent.task_id}`, active })}
      data-open={agent.task_id}
      data-parent={taskKey}
      data-search={`${slot.label} ${agent.task_id}`.toLowerCase()}
      aria-label={`${slot.label}, ${agent.task_id}`}
      aria-current={selected ? "true" : undefined}
      onClick={() => onSelect(agent.task_id)}
      className={cn(
        "relative flex min-h-11 w-full cursor-pointer flex-col justify-center gap-0.5 border-t border-lw-line/60 py-1.5 pl-[34px] pr-3 text-left",
        focusRing,
        selected ? "bg-lw-raised" : "hover:bg-zinc-800/60",
      )}
    >
      {selected && <SelectedBar />}
      <span className="flex min-w-0 items-center gap-2">
        <AgentDot agent={agent} />
        <span className={cn("min-w-0 truncate text-[13px] font-medium", finished || section === "ended" ? "text-lw-text-2" : "text-lw-text")}>{slot.label}</span>
        <span className="shrink-0 text-xs text-lw-text-2">{agentToolLabel(agent.agent_kind, agent.engram)}</span>
        {agent.unsandboxed && <UnsandboxedBadge />}
        {agent.docker_host_network && <HostNetworkBadge />}
        {time && <span className="ml-auto shrink-0 font-lw-mono text-xs text-lw-text-2">{time}</span>}
      </span>
      {section === "needs-you"
        ? <NeedsYouLine agent={agent} className="pl-4" />
        : finished ? <FinishedReason agent={agent} unread={unreadDone(agent)} className="pl-4" /> : <StageLine agent={agent} className="pl-4" />}
    </div>
  )
}

// The trigger's second line. What the agent is doing always shows. Its ID
// and its tool follow where there is room for them whole, the tool first
// to go: a fragment of either says nothing.
function PickerStateLine({ agent, slot, taskKey }: { agent: AgentInfo; slot?: string; taskKey?: string }) {
  const state = pickerState(agent)
  const tool = agentToolLabel(agent.agent_kind, agent.engram)
  return (
    <span className="flex min-w-0 items-center gap-1.5 overflow-hidden whitespace-nowrap text-xs leading-4 text-lw-text-2">
      <ActivityDot activity={agent.activity} />
      <span className={cn("shrink-0", state.tone)}>{state.group}</span>
      {slot && (
        <span className="shrink-0">
          <span aria-hidden="true" className="text-lw-faint">· </span>
          <span className="font-medium text-lw-text">{slot}</span>
        </span>
      )}
      {state.stage && (
        <span className="flex shrink-0 items-center gap-1">
          <span aria-hidden="true" className="text-lw-faint">·</span>
          <StageTrack stage={agent.stage} size="xs" label="" />
          <span>{state.stage}</span>
        </span>
      )}
      {state.time && (
        <span className="shrink-0">
          <span aria-hidden="true" className="text-lw-faint">· </span>
          <span>{state.time}</span>
        </span>
      )}
      <span className="hidden shrink-0 @min-[12.5rem]:inline">
        <span aria-hidden="true" className="text-lw-faint">· </span>
        <span className="font-lw-mono">{taskKey ?? agent.task_id}</span>
      </span>
      <span title={`${tool}, ${agent.has_chimera_endpoint ? "native" : "terminal"} session`} className="hidden shrink-0 @min-[18rem]:inline">
        <span aria-hidden="true" className="text-lw-faint">· </span>
        <span>{tool}</span>
      </span>
    </span>
  )
}

function PickerTrigger({ agent, group, open, onToggle, onKeyOpen, triggerRef }: {
  agent: AgentInfo | undefined
  group?: TaskGroup
  open: boolean
  onToggle: () => void
  // Opens the list from the keyboard, with focus on the agent in view.
  onKeyOpen: () => void
  triggerRef: RefObject<HTMLButtonElement | null>
}) {
  const slot = agent && group?.slots.find((item) => item.agent.task_id === agent.task_id)?.label
  return (
    <button
      ref={triggerRef}
      type="button"
      onClick={onToggle}
      onKeyDown={(event) => {
        if (open || !["Enter", " ", "ArrowDown"].includes(event.key)) return
        event.preventDefault()
        onKeyOpen()
      }}
      aria-label={pickerLabel(agent, group)}
      aria-expanded={open}
      className={cn(
        "flex min-h-11 w-full min-w-0 items-center gap-2 rounded-lg border bg-lw-surface py-1.5 pl-3 pr-2 text-left font-lw transition-colors",
        open ? "border-lw-accent" : "border-lw-line hover:border-lw-line-strong",
      )}
    >
      {agent ? (
        <span className="@container flex min-w-0 flex-1 flex-col">
          <span className="truncate text-sm font-semibold leading-5 text-lw-text">{agentTitle(agent)}</span>
          <PickerStateLine agent={agent} slot={slot} taskKey={slot ? group?.displayKey : undefined} />
        </span>
      ) : (
        <span className="flex-1 truncate text-sm text-lw-text-2">Choose an agent</span>
      )}
      <ChevronDown size={16} aria-hidden="true" className={cn("shrink-0 text-lw-text-2 transition-transform", open && "rotate-180")} />
    </button>
  )
}

// A list that is open closes on a click anywhere outside it.
function useClickOutside(open: boolean, containerRef: RefObject<HTMLDivElement | null>, close: () => void) {
  useEffect(() => {
    if (!open) return
    const onClick = (e: MouseEvent) => {
      if (containerRef.current && !containerRef.current.contains(e.target as Node)) close()
    }
    document.addEventListener("click", onClick, true)
    return () => document.removeEventListener("click", onClick, true)
  }, [open, containerRef, close])
}

interface ListProps {
  // The agents listed, after the stage filter, and all but the Reeve.
  agents: AgentInfo[]
  others: AgentInfo[]
  filter: WorkStage | null
  selectedId: string | null
  onSelect: (taskId: string) => void
  onStageFilter?: (stage: WorkStage | null) => void
}

// The top of the open list: the Reeve with the Stage menu beside it, how
// many agents there are, and those that need the person outside the filter.
function ListHead({ reeve, others, agents, filter, onStageFilter, onClose }: ListProps & { reeve?: ReactNode; onClose: () => void }) {
  const tasks = taskEntries(agents).length
  const staging = Boolean(onStageFilter) && others.length > 0
  return (
    <>
      {(reeve || staging) && (
        // The top row: the Reeve, and the Stage menu beside it.
        <div className="flex items-center gap-1.5 border-b border-lw-line p-1">
          <div className="min-w-0 flex-1" onClick={onClose}>{reeve}</div>
          {staging && onStageFilter && <StageMenu agents={others} filter={filter} onFilter={onStageFilter} touch />}
        </div>
      )}
      {others.length > 0 && (
        <p className="m-0 px-3 pt-2 text-xs text-lw-text-2">
          {filter ? `${agents.length} of ${others.length}` : others.length} agent{others.length === 1 ? "" : "s"}
          {tasks < agents.length && ` on ${tasks} task${tasks === 1 ? "" : "s"}`}
        </p>
      )}
      <OutsideFilter count={needsYouOutside(others, filter)} onStageFilter={onStageFilter} />
    </>
  )
}

// The agents that need the person but the stage filter hides.
function OutsideFilter({ count, onStageFilter }: { count: number; onStageFilter?: (stage: WorkStage | null) => void }) {
  if (count === 0) return null
  return (
    <div role="status" className="mx-3 my-2 flex items-center justify-between gap-2 rounded-lg border border-lw-line bg-lw-raised px-3 py-2 text-[13px] text-lw-needs">
      <span>◆ {count} need{count === 1 ? "s" : ""} you outside this filter</span>
      <button type="button" onClick={() => onStageFilter?.(null)} className="min-h-8 shrink-0 font-medium text-lw-link">Show</button>
    </div>
  )
}

function EmptyList({ filter, onStageFilter }: { filter: WorkStage | null; onStageFilter?: (stage: WorkStage | null) => void }) {
  return (
    <div className="px-3 py-4 text-center text-sm text-lw-text-2">
      {filter ? <>No agents are {stageLabel(filter).toLowerCase()}. <button type="button" onClick={() => onStageFilter?.(null)} className="text-lw-link">Show all</button></> : "No active agents"}
    </div>
  )
}

// The rows an entry draws: one agent as its row, several under their task.
function EntryRows({ entry, tasks, selectedId, onSelect, active }: { entry: TaskEntry; tasks: TaskCollapse; selectedId: string | null; onSelect: (taskId: string) => void; active: string | null }) {
  if (entry.kind === "single") {
    return <AgentRow agent={entry.agent} selected={selectedId === entry.agent.task_id} onSelect={onSelect} itemId={`agent:${entry.agent.task_id}`} active={active} />
  }
  return <TaskGroupRows group={entry} collapsed={tasks.isCollapsed(entry.key)} onToggle={() => tasks.toggle(entry.key)} selectedId={selectedId} onSelect={onSelect} active={active} />
}

interface TreeProps {
  agents: AgentInfo[]
  tasks: TaskCollapse
  selectedId: string | null
  onSelect: (taskId: string) => void
  active: string | null
}

// The agents by group: each a header that collapses it, with a count of
// those that need the operator while it is collapsed, then its tasks.
function GroupedAgents({ agents, grouping, tasks, selectedId, onSelect, active }: TreeProps & { grouping: AgentGrouping }) {
  return agentGroupLayout(agents, grouping.known).map((group) => {
    const label = group.name ?? "Ungrouped"
    const collapsed = grouping.isCollapsed(group.name)
    const hidden = collapsed && group.needsYou > 0
    return (
      <div key={label} className="border-b border-lw-line last:border-b-0">
        <div
          {...itemAttrs({ itemId: `group:${label}`, active })}
          data-group={group.name ?? ""}
          data-search={label.toLowerCase()}
          aria-expanded={!collapsed}
          aria-label={`${label}, ${group.agents.length}${hidden ? `, ${group.needsYou} need you` : ""}`}
          onClick={() => grouping.toggle(group.name)}
          className={cn("flex min-h-11 w-full cursor-pointer items-center gap-2 bg-lw-ground/60 px-3 text-left text-xs font-semibold text-lw-text", focusRing)}
        >
          <ChevronRight size={14} aria-hidden="true" className={cn("shrink-0 text-lw-text-2 transition-transform", !collapsed && "rotate-90")} />
          <span className={cn("min-w-0 truncate", !group.name && "text-lw-text-2")}>{label}</span>
          <span className="font-normal text-lw-faint">{group.agents.length}</span>
          {hidden && (
            <span aria-hidden="true" className="ml-auto flex h-5 min-w-5 items-center justify-center rounded-full bg-lw-needs px-1.5 text-[11px] font-semibold text-black">{group.needsYou}</span>
          )}
        </div>
        {!collapsed && (
          <div role="group" aria-label={label}>
            {group.entries.map((entry) => (
              <EntryRows key={entry.kind === "single" ? entry.agent.task_id : `task:${entry.key}`} entry={entry} tasks={tasks} selectedId={selectedId} onSelect={onSelect} active={active} />
            ))}
          </div>
        )}
      </div>
    )
  })
}

// The tasks under what their most pressing agent is doing, with the Reeve's
// agent first when it has no entry of its own.
function SectionedAgents({ agents, reeveAgent, tasks, selectedId, onSelect, active }: TreeProps & { reeveAgent?: AgentInfo }) {
  return <>
    {reeveAgent && <AgentRow agent={reeveAgent} selected={selectedId === reeveAgent.task_id} onSelect={onSelect} itemId={`agent:${reeveAgent.task_id}`} active={active} />}
    {taskSections(agents).map(({ section, entries, count }) => (
      <div role="group" key={section} aria-label={glanceLabels[section]}>
        <h3 className={cn("m-0 px-3 pb-1 pt-2.5 text-[11px] font-semibold uppercase tracking-[1px]", groupTone[section], section === "your-turn" && "pl-6 opacity-80")}>
          {glanceLabels[section]} · {count}
        </h3>
        {entries.map((entry) => (
          <EntryRows key={entry.kind === "single" ? entry.agent.task_id : `task:${entry.key}`} entry={entry} tasks={tasks} selectedId={selectedId} onSelect={onSelect} active={active} />
        ))}
      </div>
    ))}
  </>
}

// How long typed letters add up to one search of the tree.
const TYPEAHEAD_MS = 500

// useTreeKeys moves focus through the open tree's rows, as a tree does:
// arrows, Home and End, opening and closing a task or a group, Enter to
// choose, Esc to close, and typing to jump to a row.
function useTreeKeys({ treeRef, setActive, onChoose, onClose, tasks, grouping }: {
  treeRef: RefObject<HTMLDivElement | null>
  setActive: (itemId: string) => void
  onChoose: (taskId: string) => void
  onClose: () => void
  tasks: TaskCollapse
  grouping?: AgentGrouping
}) {
  const typed = useRef({ text: "", at: 0 })
  return (event: KeyboardEvent<HTMLDivElement>) => {
    const tree = treeRef.current
    if (!tree) return
    const items = [...tree.querySelectorAll<HTMLElement>('[role="treeitem"]')]
    const current = (event.target as HTMLElement).closest<HTMLElement>('[role="treeitem"]')
    const index = current ? items.indexOf(current) : -1
    const focus = (item: HTMLElement | undefined) => {
      if (!item) return
      setActive(item.dataset.item ?? "")
      item.focus()
    }
    // Opens or closes the row's task or group, keeping focus on it.
    const toggle = (item: HTMLElement) => {
      if (item.dataset.task) tasks.toggle(item.dataset.task)
      else if (item.dataset.group !== undefined) grouping?.toggle(item.dataset.group || null)
    }
    const expandable = current?.hasAttribute("aria-expanded")
    const expanded = current?.getAttribute("aria-expanded") === "true"
    switch (event.key) {
      case "ArrowDown":
        focus(items[Math.min(index + 1, items.length - 1)])
        break
      case "ArrowUp":
        focus(items[Math.max(index - 1, 0)])
        break
      case "Home":
        focus(items[0])
        break
      case "End":
        focus(items[items.length - 1])
        break
      case "ArrowRight":
        if (current && expandable && !expanded) toggle(current)
        else if (current && expanded) focus(items[index + 1])
        break
      case "ArrowLeft":
        if (current?.dataset.parent) focus(items.find((item) => item.dataset.task === current.dataset.parent))
        else if (current && expanded) toggle(current)
        break
      case "Enter":
      case " ":
        if (!current) return
        if (current.dataset.open) onChoose(current.dataset.open)
        else toggle(current)
        break
      case "Escape":
        onClose()
        break
      default: {
        if (event.key.length !== 1 || event.ctrlKey || event.metaKey || event.altKey || !/[\p{L}\p{N}]/u.test(event.key)) return
        const now = Date.now()
        const text = (now - typed.current.at > TYPEAHEAD_MS ? "" : typed.current.text) + event.key.toLowerCase()
        typed.current = { text, at: now }
        const matches = (item: HTMLElement) => (item.dataset.search ?? "").split(" ").some((word) => word.startsWith(text)) || (item.dataset.search ?? "").startsWith(text)
        // The next match after the row in focus, from the top again; a row
        // that still matches a longer search keeps the focus.
        const order = [...items.slice(index + (text.length > 1 ? 0 : 1)), ...items.slice(0, index + (text.length > 1 ? 0 : 1))]
        focus(order.find(matches))
      }
    }
    event.preventDefault()
  }
}

export function AgentSelect({ agents: all, selectedId, onSelect, reeve, grouping, stageFilter = null, onStageFilter }: AgentSelectProps) {
  // The Reeve leads the list; with its own entry it is not listed again. It
  // has no stage, so a filter leaves it out.
  const others = all.filter((a) => !a.reeve)
  const filter = onStageFilter ? stageFilter : null
  const agents = filterByStage(others, filter)
  // Without an entry of its own, the Reeve's agent leads the list.
  const reeveAgent = reeve || filter ? undefined : all.find((a) => a.reeve)
  const ownTasks = useTaskCollapse(others)
  const tasks = grouping?.tasks ?? ownTasks
  const [open, setOpen] = useState(false)
  // The row that takes the tab stop, and whether the list was opened from
  // the keyboard and should put focus on it.
  const [active, setActive] = useState<string | null>(null)
  const [focusOnOpen, setFocusOnOpen] = useState(false)
  const containerRef = useRef<HTMLDivElement>(null)
  const treeRef = useRef<HTMLDivElement>(null)
  const triggerRef = useRef<HTMLButtonElement>(null)
  const close = useCallback(() => setOpen(false), [])
  useClickOutside(open, containerRef, close)

  const selected = all.find((a) => a.task_id === selectedId)
  const selectedGroup = taskGroupOf(others, selectedId)
  // The row of the agent in view: its task's header when the task is collapsed.
  const selectedItem = selectedId
    ? (selectedGroup && tasks.isCollapsed(selectedGroup.key) ? `task:${selectedGroup.key}` : `agent:${selectedId}`)
    : null

  const openList = (withFocus: boolean) => {
    setActive(selectedItem)
    setFocusOnOpen(withFocus)
    setOpen(true)
  }

  useEffect(() => {
    if (!open || !focusOnOpen) return
    const tree = treeRef.current
    const items = [...(tree?.querySelectorAll<HTMLElement>('[role="treeitem"]') ?? [])]
    const item = items.find((candidate) => candidate.dataset.item === selectedItem) ?? items[0]
    if (item) {
      setActive(item.dataset.item ?? null)
      item.focus()
    }
    setFocusOnOpen(false)
  }, [open, focusOnOpen, selectedItem])

  const handleSelect = (taskId: string) => {
    onSelect(taskId)
    setOpen(false)
  }
  const closeToTrigger = () => {
    setOpen(false)
    triggerRef.current?.focus()
  }
  const onTreeKey = useTreeKeys({ treeRef, setActive, onChoose: (taskId) => { handleSelect(taskId); triggerRef.current?.focus() }, onClose: closeToTrigger, tasks, grouping })
  const list = { agents, others, filter, selectedId, onSelect: handleSelect, onStageFilter }
  // Without a row that holds the tab stop, the first takes it.
  const tree = { agents, tasks, selectedId, onSelect: handleSelect, active: active ?? selectedItem }

  return (
    // min-w-0: a flex item is never narrower than its content otherwise, and
    // a long title would push the buttons beside it off a phone's screen.
    <div ref={containerRef} className="relative min-w-0 flex-1">
      <PickerTrigger
        agent={selected}
        group={selectedGroup}
        open={open}
        onToggle={() => (open ? setOpen(false) : openList(false))}
        onKeyOpen={() => openList(true)}
        triggerRef={triggerRef}
      />

      {open && (
        <div role="group" aria-label="Running agents" className="absolute left-0 right-0 top-full z-50 mt-1 max-h-[60vh] overflow-y-auto rounded-lg border border-lw-line-strong bg-lw-surface font-lw shadow-xl">
          <ListHead {...list} reeve={reeve} onClose={close} />
          {agents.length === 0 && !reeve && !reeveAgent && <EmptyList filter={filter} onStageFilter={onStageFilter} />}
          <div ref={treeRef} role="tree" aria-label="Agents" onKeyDown={onTreeKey}>
            {grouping?.mode === "group"
              ? <GroupedAgents {...tree} grouping={grouping} />
              : <SectionedAgents {...tree} reeveAgent={reeveAgent} />}
          </div>
        </div>
      )}
    </div>
  )
}
interface AgentPickerBarProps extends AgentSelectProps {
  onEnsemble: () => void
  onSpawn: () => void
  usage?: ReactNode
}

// AgentPickerBar is the top of the agents page on a phone, where there is no
// room for the list: the agent in view, which opens the others, then usage,
// the ensemble and a new agent.
export function AgentPickerBar({ onEnsemble, onSpawn, usage, ...picker }: AgentPickerBarProps) {
  const square = "flex size-11 shrink-0 items-center justify-center rounded-lg transition-colors"
  return (
    <div className="flex shrink-0 items-center gap-1.5 border-b border-[var(--theme-border,#222228)] bg-lw-ground p-2">
      <AgentSelect {...picker} />
      {usage}
      <button type="button" onClick={onEnsemble} aria-label="Ensemble" title="Ensemble: every agent at once" className={cn(square, "text-[var(--theme-text,#c9c8d0)] hover:bg-lw-raised hover:text-lw-text")}>
        <LayoutGrid size={18} aria-hidden="true" />
      </button>
      <button type="button" onClick={onSpawn} aria-label="Spawn agent" title="Spawn agent" className={cn(square, "bg-lw-accent text-[var(--theme-canvas,#fff)] hover:brightness-110")}>
        <Plus size={18} aria-hidden="true" />
      </button>
    </div>
  )
}
