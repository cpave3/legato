import { SidebarAgentButton } from "./agent-groups/SidebarAgentButton";
import { useState } from "react";
import { Bot, Check, ChevronDown, ChevronRight, Diamond, Layers, TriangleAlert } from "lucide-react";
import type { AgentInfo } from "../lib/agentWire";
import type { TaskGroup, TaskSlot } from "../lib/agentTasks";
import type { AgentContext } from "../hooks/useAgentContexts";
import { formatAgentTime, stateSeconds } from "../lib/agentList";
import { glanceSection } from "../lib/agentStage";
import { agentContextShare, agentRowTitle, contextMenuHandler, dragHandlers, groupNeedsWords, taskGroupName, taskGroupTitle, type AgentMenuHandler } from "../lib/agentRows";
import { mergeTimelines } from "../lib/agentActivity";
import { cn } from "../lib/utils";
import { AgentActionMenu } from "./AgentActionMenu";
import { ActivityBar } from "./AgentMeters";
import { AgentRowMarks, Mark } from "./AgentRowMarks";
import { AgentToolLogo } from "./agent-tool-mark/AgentToolMark";
import { agentKindLabel } from "../lib/agentKind";
import { useAgentToolLogos } from "../lib/appearancePreferences";

export function UnseenBadge({ unseen }: { unseen: number }) {
  if (unseen <= 0) return null;
  return (
    <span
      aria-label={`${unseen} new artifact${unseen === 1 ? "" : "s"}`}
      title="New artifacts from this agent"
      className="flex h-4 min-w-4 shrink-0 items-center justify-center rounded-full bg-lw-accent px-1 text-[10px] font-semibold text-[var(--theme-canvas,#fff)]"
    >
      {unseen}
    </span>
  );
}

// The row's number while the switch modifier is held.
export function NumberBadge({ index }: { index: number }) {
  return <span className="ml-auto flex h-5 w-5 shrink-0 items-center justify-center rounded bg-lw-accent text-[10px] font-bold text-[var(--theme-canvas,#fff)]">{index + 1}</span>;
}

// A swarm agent's menu: message, close or finish (AgentActionMenu).
export function SwarmEntryMenu({ agent }: { agent: AgentInfo }) {
  return (
    <div className="pr-1 pt-1.5">
      <AgentActionMenu
        agentTaskId={agent.task_id}
        parentTaskId={agent.parent_task_id ?? ""}
        subtaskId={agent.subtask_id ?? agent.task_id}
        role={agent.role ?? "worker"}
      />
    </div>
  );
}

interface TaskGroupEntryProps {
  group: TaskGroup;
  collapsed: boolean;
  onToggle: () => void;
  // The number of its first row (a collapsed group has one).
  index: number;
  selectedId: string | null;
  onSelect: (taskId: string) => void;
  modifierHeld?: boolean;
  unseenArtifacts?: Record<string, number>;
  contexts?: Record<string, AgentContext>;
  onAgentContextMenu?: AgentMenuHandler;
  // Makes the header draggable to another group, carrying the primary.
  onDragStart?: (taskId: string) => void;
  onDragEnd?: () => void;
}

// TaskGroupEntry is a task with several agents: a header with its key, title
// and work, then a short row for each of its agents.
export function TaskGroupEntry({
  group,
  collapsed,
  onToggle,
  index,
  selectedId,
  onSelect,
  modifierHeld,
  unseenArtifacts,
  contexts,
  onAgentContextMenu,
  onDragStart,
  onDragEnd,
}: TaskGroupEntryProps) {
  const [dragged, setDragged] = useState(false);
  const holdsSelected = group.slots.some((slot) => slot.agent.task_id === selectedId);
  const headerSelected = collapsed && holdsSelected;
  const name = group.displayKey;
  const drag = dragHandlers(group.primary.task_id, onDragStart && ((id) => { setDragged(true); onDragStart(id); }));

  return (
    <div data-task-group={group.key} className="flex min-w-0 max-w-full flex-col">
      <div
        {...drag}
        onDragEnd={() => { setDragged(false); onDragEnd?.(); }}
        onContextMenu={contextMenuHandler(group.openTarget, onAgentContextMenu)}
        className={cn(
          "flex min-w-0 items-start rounded-md transition-colors",
          headerSelected ? "bg-lw-selected shadow-[inset_0_0_0_1px] shadow-lw-accent-ring" : "hover:bg-lw-surface",
          dragged && "opacity-50 outline-dashed outline-1 outline-lw-line-strong",
        )}
      >
        <button
          type="button"
          aria-expanded={!collapsed}
          aria-label={`${collapsed ? "Expand" : "Collapse"} ${name}`}
          onClick={onToggle}
          className="mt-[7px] flex h-5 w-4 shrink-0 items-center justify-center rounded text-lw-text-2 hover:text-lw-text"
        >
          {collapsed ? <ChevronRight size={12} aria-hidden="true" /> : <ChevronDown size={12} aria-hidden="true" />}
        </button>
        <SidebarAgentButton
          agent={group.openTarget}
          type="button"
          data-task-header={group.key}
          aria-label={`${taskGroupName(group)}: ${group.title}`}
          title={taskGroupTitle(group)}
          onOpen={onSelect}
          className="flex min-w-0 flex-1 flex-col gap-0.5 overflow-hidden pb-1 pl-1 pr-2.5 pt-[7px] text-left text-lw-text"
        >
          <TaskHeaderLines group={group} collapsed={collapsed} number={collapsed && modifierHeld && index < 9 ? index : null} />
        </SidebarAgentButton>
      </div>
      {!collapsed && <TaskSlots group={group} index={index} selectedId={selectedId} onSelect={onSelect} modifierHeld={modifierHeld} unseenArtifacts={unseenArtifacts} contexts={contexts} onAgentContextMenu={onAgentContextMenu} />}
    </div>
  );
}

// An open task's agents, on a guide line under its header.
function TaskSlots({ group, index, selectedId, onSelect, modifierHeld, unseenArtifacts, contexts, onAgentContextMenu }: Pick<TaskGroupEntryProps, "group" | "index" | "selectedId" | "onSelect" | "modifierHeld" | "unseenArtifacts" | "contexts" | "onAgentContextMenu">) {
  return (
    <div className="ml-[11px] flex flex-col gap-0.5 border-l border-lw-line pl-1.5">
      {group.slots.map((slot, offset) => (
        <SlotRow
          key={slot.agent.task_id}
          slot={slot}
          swarm={group.swarm}
          index={index + offset}
          selected={slot.agent.task_id === selectedId}
          modifierHeld={modifierHeld}
          unseen={unseenArtifacts?.[slot.agent.task_id] ?? 0}
          context={contexts?.[slot.agent.task_id]}
          onSelect={onSelect}
          onAgentContextMenu={onAgentContextMenu}
        />
      ))}
    </div>
  );
}

// How many agents a task has, a swarm's with the swarm's icon.
export function AgentCount({ group }: { group: TaskGroup }) {
  const label = `${group.swarm ? "Swarm of " : ""}${group.slots.length} agents`;
  const Icon = group.swarm ? Layers : Bot;
  return (
    <Mark label={label} className="gap-[3px] text-xs text-lw-text-2">
      <Icon size={12} aria-hidden="true" /><span className="tabular-nums">{group.slots.length}</span>
    </Mark>
  );
}

// What a task needs of the operator, as a mark: red when a slot is in error.
export function GroupNeedsMark({ group }: { group: TaskGroup }) {
  const needs = groupNeedsWords(group);
  if (!needs) return null;
  return (
    <Mark label={needs} className={group.hasError ? "text-lw-error" : "text-lw-needs"}>
      {group.hasError ? <TriangleAlert size={12} aria-hidden="true" /> : <Diamond size={12} aria-hidden="true" />}
    </Mark>
  );
}

// A task header's two lines (LEG-873): key, how many agents, what needs the
// operator, and, collapsed, one strip for all of them; then the title and
// the longest time of a slot still running, or its number while the switch
// modifier is held.
function TaskHeaderLines({ group, collapsed, number }: { group: TaskGroup; collapsed: boolean; number: number | null }) {
  return (
    <>
      <span className="flex min-w-0 items-center gap-1.5">
        <span className="min-w-0 truncate font-lw-mono text-xs text-lw-text-2">{group.displayKey}</span>
        <AgentCount group={group} />
        <GroupNeedsMark group={group} />
        {collapsed && <ActivityBar quiet states={mergeTimelines(group.slots.map((slot) => slot.agent.state_timeline))} className="ml-auto" />}
      </span>
      <span className="flex min-w-0 items-baseline gap-2">
        <span className="min-w-0 flex-1 truncate">{group.title}</span>
        {number !== null
          ? <NumberBadge index={number} />
          : group.time && <span className="shrink-0 font-lw-mono text-xs tabular-nums text-lw-text-2">{group.time}</span>}
      </span>
    </>
  );
}

// What ends a slot's line: its number while the switch modifier is held,
// "ended", a check when done, else its time.
export function SlotMark({ agent, number }: { agent: AgentInfo; number: number | null }) {
  if (number !== null) return <NumberBadge index={number} />;
  const section = glanceSection(agent);
  if (section === "ended") return <span className="shrink-0 text-xs text-lw-text-2">ended</span>;
  if (section === "finished") return <Mark label="Done" className="text-lw-done"><Check size={12} aria-hidden="true" /></Mark>;
  const time = formatAgentTime(stateSeconds(agent));
  return time ? <span className="shrink-0 text-right font-lw-mono text-xs tabular-nums text-lw-text-2">{time}</span> : null;
}

export function SlotLabel({ slot, muted }: { slot: TaskSlot; muted: boolean }) {
  if (slot.label === "conductor") {
    return <span title="Swarm conductor" className="shrink-0 rounded bg-lw-accent-soft px-1.5 text-xs font-medium text-lw-accent-text">Conductor</span>;
  }
  return <span className={cn("max-w-[9rem] shrink-0 truncate text-xs font-medium", muted && "text-lw-text-2")}>{slot.label}</span>;
}

// SlotRow is one agent of a task group, in one line (LEG-873): its tool's
// logo (LEG-1049), its slot, its marks, its activity and its time. The rest
// is in its tooltip.
function SlotRow({ slot, swarm, index, selected, modifierHeld, unseen, context, onSelect, onAgentContextMenu }: {
  slot: TaskSlot;
  swarm: boolean;
  index: number;
  selected: boolean;
  modifierHeld?: boolean;
  unseen: number;
  context?: AgentContext;
  onSelect: (taskId: string) => void;
  onAgentContextMenu?: AgentMenuHandler;
}) {
  const agent = slot.agent;
  const section = glanceSection(agent);
  const share = agentContextShare(agent, context);
  const logos = useAgentToolLogos();

  return (
    <div
      onContextMenu={contextMenuHandler(agent, onAgentContextMenu)}
      className={cn(
        "group relative flex min-w-0 max-w-full items-center overflow-hidden rounded-md transition-colors",
        selected ? "bg-lw-selected shadow-[inset_0_0_0_1px] shadow-lw-accent-ring" : "hover:bg-lw-raised",
      )}
    >
      <SidebarAgentButton
        agent={agent}
        data-agent={agent.task_id}
        aria-label={`${slot.label}, ${agent.task_id}${logos ? `, ${agentKindLabel(agent.agent_kind)}` : ""}`}
        title={agentRowTitle(agent, share)}
        onOpen={onSelect}
        className="flex min-h-7 min-w-0 max-w-full flex-1 items-center gap-1.5 overflow-hidden px-2 py-1 text-left text-lw-text"
      >
        {logos && <AgentToolLogo kind={agent.agent_kind} />}
        <SlotLabel slot={slot} muted={section === "finished" || section === "ended"} />
        <AgentRowMarks agent={agent} contextShare={share} />
        <UnseenBadge unseen={unseen} />
        <ActivityBar quiet states={agent.state_timeline} className="ml-auto" />
        <SlotMark agent={agent} number={modifierHeld && index < 9 ? index : null} />
      </SidebarAgentButton>
      {swarm && <SwarmEntryMenu agent={agent} />}
    </div>
  );
}
