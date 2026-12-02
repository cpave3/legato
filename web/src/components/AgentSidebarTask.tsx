import { useState, type DragEvent, type MouseEvent } from "react";
import { Bell, ChevronDown, ChevronRight } from "lucide-react";
import type { AgentInfo } from "../lib/agentWire";
import type { TaskGroup, TaskSlot } from "../lib/agentTasks";
import { formatAgentTime, stateSeconds } from "../lib/agentList";
import { glanceSection, needsYouReason, unreadDone } from "../lib/agentStage";
import { hookGateText } from "../lib/agentManagedHooks";
import { cn } from "../lib/utils";
import { useReeveName } from "../lib/reeveName";
import { AgentActionMenu } from "./AgentActionMenu";
import { AgentKindBadge, HostNetworkBadge, UnsandboxedBadge } from "./AgentKindBadge";
import { AgentDot } from "./AgentDot";
import { FinishedReason, NeedsYouLine, ReeveWaitLine, StageLine } from "./StageTrack";
import { SubagentsLine } from "./SubagentTree";
import { WorkLine } from "./WorkLine";

// The type an agent being dragged to another group carries: the task ID of
// the agent, or of a task group's primary, which moves the whole task.
export const AGENT_DRAG_TYPE = "application/x-legato-agent";

export type AgentMenuHandler = (agent: AgentInfo, position: { x: number; y: number }) => void;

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

// What a working agent's held stop waits on while its managed stop hooks run:
// "working · checking codeeval".
export function HookGateLine({ agent }: { agent: AgentInfo }) {
  const gate = hookGateText(agent);
  if (!gate) return null;
  return <span className="truncate text-[11px] text-lw-live">working · {gate}</span>;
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

// A right click opens the agent's menu, when the list offers one.
export function contextMenuHandler(agent: AgentInfo, onAgentContextMenu?: AgentMenuHandler) {
  return onAgentContextMenu ? (event: MouseEvent<HTMLElement>) => {
    event.preventDefault();
    onAgentContextMenu(agent, { x: event.clientX, y: event.clientY });
  } : undefined;
}

// Dragging a row (or a task's header) to another group carries taskId.
export function dragHandlers(taskId: string, onDragStart?: (taskId: string) => void) {
  return {
    draggable: onDragStart ? true : undefined,
    onDragStart: onDragStart ? (event: DragEvent<HTMLElement>) => {
      event.dataTransfer?.setData(AGENT_DRAG_TYPE, taskId);
      if (event.dataTransfer) event.dataTransfer.effectAllowed = "move";
      onDragStart(taskId);
    } : undefined,
  };
}

// collapsedReason is what a collapsed task's header says of its pressing
// slot when it needs the operator: "✕ reviewer: error · 4m", "◆ main ·
// Waiting for your answer"; null when nothing presses.
export function useCollapsedReason(group: TaskGroup): { text: string; tone: string } | null {
  const reeve = useReeveName();
  const pressing = group.pressing;
  if (glanceSection(pressing) !== "needs-you") return null;
  const label = group.slots.find((slot) => slot.agent === pressing)?.label ?? "";
  if (pressing.activity === "error") {
    const time = formatAgentTime(stateSeconds(pressing));
    return { text: `✕ ${label}: error${time ? ` · ${time}` : ""}`, tone: "text-lw-error" };
  }
  return { text: `◆ ${label} · ${needsYouReason(pressing, reeve)}`, tone: "text-lw-needs" };
}

// The name a task group's header goes by: "LEG-742, 2 agents, 1 needs you".
export function taskGroupName(group: TaskGroup): string {
  const needs = group.needsYou > 0 ? `, ${group.needsYou} need${group.needsYou === 1 ? "s" : ""} you` : "";
  return `${group.displayKey}, ${group.slots.length} agents${needs}`;
}

export function SwarmChip() {
  return <span title="Swarm" className="shrink-0 rounded bg-lw-accent/20 px-1 text-[9px] font-semibold uppercase tracking-[0.5px] text-lw-link">Swarm</span>;
}

// The count of a collapsed task's slots that need the operator: red when one
// is in error.
export function NeedsPill({ group, className }: { group: TaskGroup; className?: string }) {
  if (group.needsYou <= 0) return null;
  return (
    <span
      aria-hidden="true"
      className={cn("flex h-4 min-w-4 shrink-0 items-center justify-center rounded-full px-1 text-[10px] font-semibold text-black", group.hasError ? "bg-lw-error" : "bg-lw-needs", className)}
    >
      {group.needsYou}
    </span>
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
  onAgentContextMenu,
  onDragStart,
  onDragEnd,
}: TaskGroupEntryProps) {
  const [dragged, setDragged] = useState(false);
  const reason = useCollapsedReason(group);
  const holdsSelected = group.slots.some((slot) => slot.agent.task_id === selectedId);
  const headerSelected = collapsed && holdsSelected;
  const name = group.displayKey;
  const drag = dragHandlers(group.primary.task_id, onDragStart && ((id) => { setDragged(true); onDragStart(id); }));

  let right = null;
  if (collapsed && modifierHeld && index < 9) right = <NumberBadge index={index} />;
  else if (collapsed && group.needsYou > 0) right = <NeedsPill group={group} className="ml-auto" />;
  else if (group.time) right = <span className="ml-auto shrink-0 font-lw-mono text-[11px] text-lw-text-2">{group.time}</span>;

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
          className="mt-2 flex h-5 w-4 shrink-0 items-center justify-center rounded text-lw-text-2 hover:text-lw-text"
        >
          {collapsed ? <ChevronRight size={12} aria-hidden="true" /> : <ChevronDown size={12} aria-hidden="true" />}
        </button>
        <button
          type="button"
          data-task-header={group.key}
          aria-label={`${taskGroupName(group)}: ${group.title}`}
          onClick={() => onSelect(group.openTarget.task_id)}
          className="flex min-w-0 flex-1 flex-col gap-[3px] overflow-hidden pb-1 pl-1 pr-2.5 pt-2 text-left text-lw-text"
        >
          <span className="flex min-w-0 items-center gap-1.5">
            <span className="min-w-0 truncate font-lw-mono text-xs font-medium">{name}</span>
            {group.swarm && <SwarmChip />}
            {collapsed
              ? <span className="flex shrink-0 items-center gap-1">{group.slots.map((slot) => <AgentDot key={slot.agent.task_id} agent={slot.agent} />)}</span>
              : <span className="shrink-0 text-[11px] text-lw-text-2">{group.slots.length} agents</span>}
            {right}
          </span>
          {group.title && <span className="truncate text-[13px]">{group.title}</span>}
          {collapsed && reason
            ? <span className={cn("truncate text-[11px]", reason.tone)}>{reason.text}</span>
            : <WorkLine work={group.work} />}
        </button>
      </div>
      {!collapsed && (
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
              onSelect={onSelect}
              onAgentContextMenu={onAgentContextMenu}
            />
          ))}
        </div>
      )}
    </div>
  );
}

function SlotLabel({ slot, muted }: { slot: TaskSlot; muted: boolean }) {
  if (slot.label === "conductor") {
    return <span title="Swarm conductor" className="shrink-0 rounded bg-lw-accent/20 px-1.5 text-[10px] font-medium uppercase text-lw-link">◆ conductor</span>;
  }
  return <span className={cn("min-w-0 truncate text-xs font-medium", muted && "text-lw-text-2")}>{slot.label}</span>;
}

// SlotRow is one agent of a task group: what the header says is left out.
function SlotRow({ slot, swarm, index, selected, modifierHeld, unseen, onSelect, onAgentContextMenu }: {
  slot: TaskSlot;
  swarm: boolean;
  index: number;
  selected: boolean;
  modifierHeld?: boolean;
  unseen: number;
  onSelect: (taskId: string) => void;
  onAgentContextMenu?: AgentMenuHandler;
}) {
  const agent = slot.agent;
  const section = glanceSection(agent);
  const finished = section === "finished";
  const ended = section === "ended";
  const unread = unreadDone(agent);
  const time = formatAgentTime(stateSeconds(agent));

  let right = null;
  if (modifierHeld && index < 9) right = <NumberBadge index={index} />;
  else if (ended) right = <span className="ml-auto shrink-0 text-[11px] text-lw-text-2">ended</span>;
  else if (finished) right = <span className="ml-auto shrink-0 text-[11px] text-lw-done">done</span>;
  else if (time) right = <span className="ml-auto shrink-0 font-lw-mono text-[11px] text-lw-text-2">{time}</span>;

  return (
    <div
      onContextMenu={contextMenuHandler(agent, onAgentContextMenu)}
      className={cn(
        "group relative flex min-w-0 max-w-full flex-wrap items-start overflow-hidden rounded-md transition-colors",
        selected ? "bg-lw-selected shadow-[inset_0_0_0_1px] shadow-lw-accent-ring" : "hover:bg-lw-surface",
      )}
    >
      {unread && <span aria-label="Unread: finished with a note for you" title="Finished with a note for you" className="absolute inset-y-1 left-0 w-[3px] rounded-r bg-lw-done" />}
      <button
        data-agent={agent.task_id}
        aria-label={`${slot.label}, ${agent.task_id}`}
        onClick={() => onSelect(agent.task_id)}
        className="flex min-w-0 max-w-full flex-1 flex-col gap-[3px] overflow-hidden px-2 py-1.5 text-left text-lw-text"
      >
        <span className="flex min-w-0 items-center gap-1.5">
          <AgentDot agent={agent} />
          <SlotLabel slot={slot} muted={finished || ended} />
          <span className="flex min-w-0 shrink items-center text-[11px] text-lw-text-2">
            <AgentKindBadge kind={agent.agent_kind} accountLabel={agent.account_label || agent.account} isNative={!!agent.has_chimera_endpoint} />
          </span>
          {agent.notify_enabled && <Bell size={10} aria-label="Notifications on" className="shrink-0 text-lw-link" />}
          <UnseenBadge unseen={unseen} />
          {right}
        </span>
        {!ended && (
          section === "needs-you"
            ? <NeedsYouLine agent={agent} className="text-[11px]" />
            : finished ? <FinishedReason agent={agent} unread={unread} className="text-[11px]" /> : <StageLine agent={agent} className="text-[11px]" />
        )}
        <ReeveWaitLine agent={agent} className="text-[11px]" />
        <HookGateLine agent={agent} />
        {(agent.unsandboxed || agent.docker_host_network) && (
          <span className="flex items-center gap-2">
            {agent.unsandboxed && <UnsandboxedBadge />}
            {agent.docker_host_network && <HostNetworkBadge />}
          </span>
        )}
      </button>
      {swarm && <SwarmEntryMenu agent={agent} />}
      <SubagentsLine jobs={agent.background_jobs} className="-mt-1 basis-full px-2 pb-1.5" />
    </div>
  );
}
