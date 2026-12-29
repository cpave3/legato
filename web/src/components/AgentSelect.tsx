import { useCallback, useState, useRef, useEffect, type KeyboardEvent, type ReactNode, type RefObject } from "react"
import type { AgentInfo } from "../lib/agentWire"
import { cn } from "../lib/utils"
import { ChevronDown, ChevronRight, LayoutGrid, Plus, Search } from "lucide-react"
import { useCommandPalette } from "../hooks/useCommandPalette"
import { agentToolLabel } from "../lib/agentKind"
import { formatAgentTime, stateSeconds } from "../lib/agentList"
import { taskEntries, taskGroupOf, taskSections, type TaskEntry, type TaskGroup, type TaskSlot } from "../lib/agentTasks"
import { AgentCount, GroupNeedsMark, SlotLabel, SlotMark } from "./AgentSidebarTask"
import { AgentRowMarks } from "./AgentRowMarks"
import { ActivityBar } from "./AgentMeters"
import { agentContextShare, agentRowTitle, taskGroupName, taskGroupTitle } from "../lib/agentRows"
import { mergeTimelines } from "../lib/agentActivity"
import { useTaskCollapse, type TaskCollapse } from "./agent-groups/useTaskCollapse"
import { isTypeAhead, treeMove, typeAheadTarget, type TreeNav } from "../lib/treeNav"
import { filterByStage, glanceLabels, glanceSection, needsYouOutside, stageLabel, type GlanceSection, type WorkStage } from "../lib/agentStage"
import { StageTrack } from "./StageTrack"
import { StageMenu } from "./StageMenu"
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
  onMoveToGroup?: (agent: AgentInfo) => void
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
      <span className="inline-flex shrink-0 items-center rounded bg-lw-accent-soft px-1.5 text-xs font-medium text-lw-accent-text">
        Conductor
      </span>
    )
  }
  if (!agent.parent_task_id || !agent.role) return null
  return (
    <span className="inline-flex shrink-0 items-center rounded bg-lw-raised px-1.5 text-xs font-medium text-lw-text-2">
      {agent.role}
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

// AgentRow is an agent in two lines (LEG-873): a swarm role, its key, its
// marks and its recent activity; then its title and time. The stage, the
// work and the tool are in its tooltip and the conversation's header.
function AgentRow({ agent, selected, onSelect, ...item }: { agent: AgentInfo; selected: boolean; onSelect: (taskId: string) => void } & ItemProps) {
  const time = formatAgentTime(stateSeconds(agent))
  const share = agentContextShare(agent)
  return (
    <div
      {...itemAttrs(item)}
      data-open={agent.task_id}
      data-search={`${agent.task_id} ${agent.task_title}`.toLowerCase()}
      aria-current={selected ? "true" : undefined}
      title={agentRowTitle(agent, share)}
      onClick={() => onSelect(agent.task_id)}
      className={cn(
        "relative flex min-h-11 w-full cursor-pointer flex-col justify-center gap-0.5 border-b border-lw-line px-3 py-2 text-left transition-colors last:border-b-0",
        focusRing,
        selected ? "bg-lw-raised text-lw-text" : "text-lw-text hover:bg-lw-raised",
        agent.reeve && reeveWash,
      )}
    >
      {selected && <SelectedBar />}
      <span className="flex min-w-0 items-center gap-1.5">
        <RoleBadge agent={agent} />
        <span className="min-w-0 truncate font-lw-mono text-xs text-lw-text-2">{agent.task_id}</span>
        <AgentRowMarks agent={agent} contextShare={share} />
        <ActivityBar quiet states={agent.state_timeline} className="ml-auto" />
      </span>
      <span className="flex min-w-0 items-baseline gap-2">
        <span className="min-w-0 flex-1 truncate text-sm">{agent.task_title}</span>
        {time && <span className="shrink-0 font-lw-mono text-xs tabular-nums text-lw-text-2">{time}</span>}
      </span>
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
  const marked = collapsed && group.slots.some((slot) => slot.agent.task_id === selectedId)
  return (
    <div className="border-b border-lw-line last:border-b-0">
      <div
        {...itemAttrs({ itemId: `task:${group.key}`, active })}
        data-open={group.openTarget.task_id}
        data-task={group.key}
        data-search={`${group.displayKey} ${group.title}`.toLowerCase()}
        aria-expanded={!collapsed}
        aria-label={`${taskGroupName(group)}: ${group.title}`}
        aria-current={marked ? "true" : undefined}
        title={taskGroupTitle(group)}
        onClick={() => onSelect(group.openTarget.task_id)}
        className={cn(
          "relative flex min-h-11 w-full cursor-pointer items-stretch border-t border-lw-line text-left first:border-t-0",
          focusRing,
          marked ? "bg-lw-raised" : "bg-lw-ground/60",
        )}
      >
        {marked && <SelectedBar />}
        <span
          data-testid="task-chevron"
          aria-hidden="true"
          onClick={(event) => { event.stopPropagation(); onToggle() }}
          className="flex w-11 shrink-0 items-center justify-center text-lw-text-2"
        >
          <ChevronRight size={14} className={cn("transition-transform", !collapsed && "rotate-90")} />
        </span>
        <PickerTaskLines group={group} collapsed={collapsed} />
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

// A task header's lines in the picker (LEG-873): key, how many agents, what
// needs the operator and, collapsed, one strip for all of them; then the
// title and the longest time.
function PickerTaskLines({ group, collapsed }: { group: TaskGroup; collapsed: boolean }) {
  return (
    <span className="flex min-w-0 flex-1 flex-col justify-center gap-0.5 py-2 pr-3">
      <span className="flex min-w-0 items-center gap-1.5">
        <span className="min-w-0 truncate font-lw-mono text-xs text-lw-text-2">{group.displayKey}</span>
        <AgentCount group={group} />
        <GroupNeedsMark group={group} />
        {collapsed && <ActivityBar quiet states={mergeTimelines(group.slots.map((slot) => slot.agent.state_timeline))} className="ml-auto" />}
      </span>
      <span className="flex min-w-0 items-baseline gap-2">
        <span className="min-w-0 flex-1 truncate text-sm text-lw-text">{group.title}</span>
        {group.time && <span className="shrink-0 font-lw-mono text-xs tabular-nums text-lw-text-2">{group.time}</span>}
      </span>
    </span>
  )
}

// One agent of a task group, in one line: its slot, its marks, its
// activity and its time, or a check when done.
function SlotRow({ slot, taskKey, selected, onSelect, active }: { slot: TaskSlot; taskKey: string; selected: boolean; onSelect: (taskId: string) => void; active: string | null }) {
  const agent = slot.agent
  const section = glanceSection(agent)
  const share = agentContextShare(agent)
  return (
    <div
      {...itemAttrs({ itemId: `agent:${agent.task_id}`, active })}
      data-open={agent.task_id}
      data-parent={taskKey}
      data-search={`${slot.label} ${agent.task_id}`.toLowerCase()}
      aria-label={`${slot.label}, ${agent.task_id}`}
      aria-current={selected ? "true" : undefined}
      title={agentRowTitle(agent, share)}
      onClick={() => onSelect(agent.task_id)}
      className={cn(
        "relative flex min-h-11 w-full cursor-pointer items-center gap-1.5 border-t border-lw-line/60 py-1.5 pl-[44px] pr-3 text-left",
        focusRing,
        selected ? "bg-lw-raised" : "hover:bg-lw-raised",
      )}
    >
      {selected && <SelectedBar />}
      <SlotLabel slot={slot} muted={section === "finished" || section === "ended"} />
      <AgentRowMarks agent={agent} contextShare={share} />
      <ActivityBar quiet states={agent.state_timeline} className="ml-auto" />
      <SlotMark agent={agent} number={null} />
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
        <h3 aria-label={`${glanceLabels[section]}, ${count}`} className={cn("m-0 flex items-center gap-1.5 px-3 pb-1 pt-3 text-xs font-semibold", groupTone[section])}>
          <span>{glanceLabels[section]}</span>
          <span className="sr-only">, </span>
          <span className="font-normal tabular-nums text-lw-text-2">{count}</span>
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

// useTreeKeys moves focus through the open tree's rows (treeNav): arrows,
// Home and End, opening and closing a task or a group, Enter to choose, Esc
// to close, and typing to jump to a row.
function useTreeKeys({ treeRef, setActive, onChoose, onClose, tasks, grouping }: {
  treeRef: RefObject<HTMLDivElement | null>
  setActive: (itemId: string) => void
  onChoose: (taskId: string) => void
  onClose: () => void
  tasks: TaskCollapse
  grouping?: AgentGrouping
}) {
  const typed = useRef({ text: "", at: 0 })
  const typeAhead = (key: string) => {
    const now = Date.now()
    const text = (now - typed.current.at > TYPEAHEAD_MS ? "" : typed.current.text) + key.toLowerCase()
    typed.current = { text, at: now }
    return text
  }
  return (event: KeyboardEvent<HTMLDivElement>) => {
    const items = [...(treeRef.current?.querySelectorAll<HTMLElement>('[role="treeitem"]') ?? [])]
    const current = (event.target as HTMLElement).closest<HTMLElement>('[role="treeitem"]')
    const nav: TreeNav = {
      items,
      current,
      index: current ? items.indexOf(current) : -1,
      focus: (item) => {
        if (!item) return
        setActive(item.dataset.item ?? "")
        item.focus()
      },
      toggle: (item) => {
        if (item.dataset.task) tasks.toggle(item.dataset.task)
        else if (item.dataset.group !== undefined) grouping?.toggle(item.dataset.group || null)
      },
      choose: onChoose,
      close: onClose,
    }
    const move = treeMove(event.key)
    if (move) move(nav)
    else if (isTypeAhead(event)) nav.focus(typeAheadTarget(items, nav.index, typeAhead(event.key)))
    else return
    event.preventDefault()
  }
}

// The tree row of the agent in view: its task's header when the task is
// collapsed.
function selectedItemOf(selectedId: string | null, group: TaskGroup | undefined, tasks: TaskCollapse): string | null {
  if (!selectedId) return null
  return group && tasks.isCollapsed(group.key) ? `task:${group.key}` : `agent:${selectedId}`
}

// usePickerOpen keeps whether the list is open, the row that takes the tab
// stop, and puts focus on the agent in view when the keyboard opened it.
function usePickerOpen(treeRef: RefObject<HTMLDivElement | null>, selectedItem: string | null) {
  const [open, setOpen] = useState(false)
  const [active, setActive] = useState<string | null>(null)
  const [focusOnOpen, setFocusOnOpen] = useState(false)

  useEffect(() => {
    if (!open || !focusOnOpen) return
    const items = [...(treeRef.current?.querySelectorAll<HTMLElement>('[role="treeitem"]') ?? [])]
    const item = items.find((candidate) => candidate.dataset.item === selectedItem) ?? items[0]
    if (item) {
      setActive(item.dataset.item ?? null)
      item.focus()
    }
    setFocusOnOpen(false)
  }, [open, focusOnOpen, selectedItem, treeRef])

  const openList = (withFocus: boolean) => {
    setActive(selectedItem)
    setFocusOnOpen(withFocus)
    setOpen(true)
  }
  // Without a row that holds the tab stop, the agent in view takes it.
  return { open, setOpen, openList, active: active ?? selectedItem, setActive }
}

// Some touch browsers never send a contextmenu event for a tree item.
// Scrolling cancels the pointer, and a quick release still opens the agent.
// Handle the resulting click before the row opens. Showing the dialog
// while the finger is down would send that click to the dialog instead.
function useGroupPress(agents: AgentInfo[], close: () => void, move?: (agent: AgentInfo) => void) {
  const touch = useRef<{ id: string; start: number } | null>(null)
  const targetAgent = (target: EventTarget) => {
    if (!(target instanceof Element) || !move) return
    const id = target.closest<HTMLElement>("[data-open]")?.dataset.open
    return agents.find((item) => item.task_id === id)
  }
  const show = (agent: AgentInfo) => {
    touch.current = null
    close()
    move?.(agent)
  }
  return {
    onPointerDown(event: React.PointerEvent) {
      const agent = event.pointerType === "touch" && targetAgent(event.target)
      touch.current = agent ? { id: agent.task_id, start: Date.now() } : null
    },
    onPointerCancel() { touch.current = null },
    onClickCapture(event: React.MouseEvent) {
      const press = touch.current
      touch.current = null
      if (!press || Date.now() - press.start < 550) return
      const agent = targetAgent(event.target)
      if (agent?.task_id !== press.id) return
      event.stopPropagation()
      show(agent)
    },
    onContextMenu(event: React.MouseEvent) {
      const agent = targetAgent(event.target)
      if (!agent) return
      event.preventDefault()
      show(agent)
    },
  }
}

export function AgentSelect({ agents: all, selectedId, onSelect, onMoveToGroup, reeve, grouping, stageFilter = null, onStageFilter }: AgentSelectProps) {
  // The Reeve leads the list; with its own entry it is not listed again. It
  // has no stage, so a filter leaves it out.
  const others = all.filter((a) => !a.reeve)
  const filter = onStageFilter ? stageFilter : null
  const agents = filterByStage(others, filter)
  // Without an entry of its own, the Reeve's agent leads the list.
  const reeveAgent = reeve || filter ? undefined : all.find((a) => a.reeve)
  const ownTasks = useTaskCollapse(others)
  const tasks = grouping?.tasks ?? ownTasks
  const containerRef = useRef<HTMLDivElement>(null)
  const treeRef = useRef<HTMLDivElement>(null)
  const triggerRef = useRef<HTMLButtonElement>(null)
  const selectedGroup = taskGroupOf(others, selectedId)
  const { open, setOpen, openList, active, setActive } = usePickerOpen(treeRef, selectedItemOf(selectedId, selectedGroup, tasks))
  const close = useCallback(() => setOpen(false), [setOpen])
  useClickOutside(open, containerRef, close)

  const handleSelect = (taskId: string) => {
    onSelect(taskId)
    setOpen(false)
  }
  const closeToTrigger = () => {
    setOpen(false)
    triggerRef.current?.focus()
  }
  const groupPress = useGroupPress(agents, closeToTrigger, onMoveToGroup)
  const onTreeKey = useTreeKeys({ treeRef, setActive, onChoose: (taskId) => { handleSelect(taskId); triggerRef.current?.focus() }, onClose: closeToTrigger, tasks, grouping })
  const list = { agents, others, filter, selectedId, onSelect: handleSelect, onStageFilter }
  const tree = { agents, tasks, selectedId, onSelect: handleSelect, active }
  const empty = agents.length === 0 && !reeve && !reeveAgent

  return (
    // min-w-0: a flex item is never narrower than its content otherwise, and
    // a long title would push the buttons beside it off a phone's screen.
    // Not positioned: the open list hangs from the picker bar around it.
    <div ref={containerRef} className="min-w-0 flex-1">
      <PickerTrigger
        agent={all.find((a) => a.task_id === selectedId)}
        group={selectedGroup}
        open={open}
        onToggle={() => (open ? setOpen(false) : openList(false))}
        onKeyOpen={() => openList(true)}
        triggerRef={triggerRef}
      />

      {open && (
        // As wide as the bar, inside its padding (inset-x-2 is its p-2), and
        // 4px under the trigger: the bar's bottom less its padding and gap.
        <div role="group" aria-label="Running agents" className="absolute inset-x-2 top-[calc(100%-4px)] z-50 max-h-[60vh] overflow-y-auto rounded-lg border border-lw-line-strong bg-lw-surface font-lw shadow-xl">
          <ListHead {...list} reeve={reeve} onClose={close} />
          {empty && <EmptyList filter={filter} onStageFilter={onStageFilter} />}
          <div ref={treeRef} role="tree" aria-label="Agents" onKeyDown={onTreeKey} {...groupPress}>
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
// the ensemble and a new agent. The open list spans the bar, so it is as
// wide as the screen less the bar's padding.
export function AgentPickerBar({ onEnsemble, onSpawn, usage, ...picker }: AgentPickerBarProps) {
  const palette = useCommandPalette()
  const square = "flex size-11 shrink-0 items-center justify-center rounded-lg transition-colors"
  return (
    <div className="relative flex shrink-0 items-center gap-1.5 border-b border-[var(--theme-border,#222228)] bg-lw-ground p-2">
      <AgentSelect {...picker} />
      {usage}
      {palette && (
        <button
          type="button"
          onClick={palette.openPalette}
          aria-label="Open command palette"
          title="Search agents"
          className={cn(square, "border border-lw-line-strong bg-lw-raised text-lw-text shadow-[var(--shadow-lw-control)] hover:bg-lw-selected")}
        >
          <Search size={18} aria-hidden="true" />
        </button>
      )}
      <button type="button" onClick={onEnsemble} aria-label="Ensemble" title="Ensemble: every agent at once" className={cn(square, "text-[var(--theme-text,#c9c8d0)] hover:bg-lw-raised hover:text-lw-text")}>
        <LayoutGrid size={18} aria-hidden="true" />
      </button>
      <button type="button" onClick={onSpawn} aria-label="Spawn agent" title="Spawn agent" className={cn(square, "bg-lw-accent text-[var(--theme-canvas,#fff)] hover:brightness-110")}>
        <Plus size={18} aria-hidden="true" />
      </button>
    </div>
  )
}
