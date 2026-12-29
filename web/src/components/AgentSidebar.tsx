import { useEffect, useRef, useState, type DragEvent, type ReactNode } from "react";
import type { AgentInfo } from "../lib/agentWire";
import { SidebarAgentButton } from "./agent-groups/SidebarAgentButton";
import { SidebarSelection, useSidebarSelection, type BulkMove } from "./agent-groups/SidebarSelection";
import type { AgentGrouping } from "./agent-groups/useAgentGroups";
import type { AgentContext } from "../hooks/useAgentContexts";
import { cn } from "../lib/utils";
import { Plus, Layers, LayoutGrid, ChevronRight, MoreHorizontal, Folders, Activity, Diamond, MessageSquare, Circle, Check, CircleStop, type LucideIcon } from "lucide-react";
import { ActivityBar } from "./AgentMeters";
import { AgentRowMarks } from "./AgentRowMarks";
import { AgentToolLogo } from "./agent-tool-mark/AgentToolMark";
import { useAgentToolLogos } from "../lib/appearancePreferences";
import { formatAgentTime, sectionLabels, stateSeconds } from "../lib/agentList";
import { taskSections, type TaskEntry, type TaskSection } from "../lib/agentTasks";
import { agentGroupLayout, type AgentGroupBlock } from "../lib/agentGroups";
import { filterByStage, glanceSection, needsYouOutside, stageLabel, type GlanceSection, type WorkStage } from "../lib/agentStage";
import { StageMenu } from "./StageMenu";
import { useTaskCollapse, type TaskCollapse } from "./agent-groups/useTaskCollapse";
import { useStatusFold, type StatusFold } from "./agent-groups/useStatusFold";
import { NumberBadge, SwarmEntryMenu, TaskGroupEntry, UnseenBadge } from "./AgentSidebarTask";
import { AGENT_DRAG_TYPE, agentContextShare, agentRowTitle, contextMenuHandler, dragHandlers, type AgentMenuHandler } from "../lib/agentRows";

interface AgentSidebarProps {
  agents: AgentInfo[];
  selectedId: string | null;
  onSelect: (taskId: string) => void;
  onSpawn: () => void;
  onStartSwarm?: () => void;
  // Shows every agent at once, in place of the list and one agent.
  onShowEnsemble?: () => void;
  onAgentContextMenu?: (agent: AgentInfo, position: { x: number; y: number }) => void;
  modifierHeld?: boolean;
  // Artifacts each agent showed while it was not in view, by task ID.
  unseenArtifacts?: Record<string, number>;
  // How full each native agent's context window is, by task ID.
  contexts?: Record<string, AgentContext>;
  // Shown above the agents: those still being started (PreparingAgents).
  preparing?: ReactNode;
  // Pinned first, above the groups: the Reeve (ReeveEntry).
  reeve?: ReactNode;
  // Shown under the header, before anything else: the subscriptions' usage.
  usage?: ReactNode;
  // Lists the agents by group (useAgentGroups); without it, by status.
  grouping?: AgentGrouping;
  bulkMove?: BulkMove;
  // The stage the list is filtered to (null for all), and how it changes;
  // without onStageFilter the list has no Stage menu.
  stageFilter?: WorkStage | null;
  onStageFilter?: (stage: WorkStage | null) => void;
  // The server is lost: the list is kept, faded, as of asOf, and onRetry
  // tries again.
  stale?: { asOf: Date | null; onRetry: () => void };
}

const sectionTone: Record<GlanceSection, string> = {
  "needs-you": "text-lw-needs",
  "your-turn": "text-lw-needs",
  working: "text-lw-live",
  finished: "text-lw-done",
  ended: "text-lw-text-2",
};

const sectionIcon: Record<GlanceSection, LucideIcon> = {
  "needs-you": Diamond,
  "your-turn": MessageSquare,
  working: Circle,
  finished: Check,
  ended: CircleStop,
};

export function AgentSidebar({
  agents,
  selectedId,
  onSelect,
  onSpawn,
  onStartSwarm,
  onShowEnsemble,
  onAgentContextMenu,
  modifierHeld,
  unseenArtifacts,
  contexts,
  preparing,
  reeve,
  usage,
  grouping,
  bulkMove,
  stageFilter = null,
  onStageFilter,
  stale,
}: AgentSidebarProps) {
  // The Reeve's agent is pinned on its own, above the groups, and has no
  // stage.
  const all = reeve ? agents.filter((a) => !a.reeve) : agents;
  // Every count leaves the Reeve out, listed or not.
  const counted = agents.filter((a) => !a.reeve);
  const filter = onStageFilter ? stageFilter : null;
  const listed = filterByStage(all, filter);
  const outside = needsYouOutside(all, filter);
  const shownCount = filterByStage(counted, filter).length;
  const grouped = grouping?.mode === "group";
  // The agent being dragged to another group.
  const [dragging, setDragging] = useState<string | null>(null);
  const ownTasks = useTaskCollapse(counted);
  // Held with the grouping when there is one, so the number keys skip what
  // is folded too.
  const ownFold = useStatusFold();
  const statusFold = grouping ? { isFolded: grouping.isStatusFolded, fold: grouping.foldStatus } : ownFold;
  const tasks = grouping?.tasks ?? ownTasks;

  const { selection, contextMenu, menu } = useSidebarSelection(listed, bulkMove, onAgentContextMenu);
  const entry = entryRenderer({
    tasks, selectedId, onSelect, modifierHeld, unseenArtifacts, contexts, onAgentContextMenu: contextMenu,
    ...(grouping && { onDragStart: setDragging, onDragEnd: () => setDragging(null) }),
  });

  return (
    <div aria-label="Agent sessions" className="flex w-[264px] max-w-full shrink-0 flex-col overflow-x-hidden overflow-y-auto border-r border-[var(--theme-border,#222228)] bg-[var(--theme-surface,#141417)] font-lw text-[13px] leading-5 text-lw-text">
      <div className="flex items-center justify-between px-3.5 pb-2.5 pt-3.5">
        <span data-testid="agent-count" className="font-semibold">
          Agents <span className="font-normal text-lw-faint">{filter ? `${shownCount} of ${counted.length}` : counted.length}</span>
        </span>
        <div className="flex items-center gap-1">
          {onStageFilter && <StageMenu agents={counted} filter={filter} onFilter={onStageFilter} className="mr-0.5" />}
          {grouping && (
            <button
              onClick={() => grouping.setMode(grouped ? "status" : "group")}
              aria-label={grouped ? "List by status" : "List by group"}
              className="flex h-7 w-7 items-center justify-center rounded-md text-lw-text-2 hover:bg-lw-raised hover:text-lw-text"
              title={grouped ? "List by status" : "List by group"}
            >
              {grouped ? <Activity size={14} /> : <Folders size={14} />}
            </button>
          )}
          {onShowEnsemble && (
            <button
              onClick={onShowEnsemble}
              aria-label="Ensemble"
              className="flex h-7 w-7 items-center justify-center rounded-md text-lw-text-2 hover:bg-lw-raised hover:text-lw-text"
              title="Ensemble: every agent at once (e)"
            >
              <LayoutGrid size={14} />
            </button>
          )}
          {onStartSwarm && (
            <button
              onClick={onStartSwarm}
              aria-label="Start swarm"
              className="flex h-7 w-7 items-center justify-center rounded-md text-lw-text-2 hover:bg-lw-raised hover:text-lw-text"
              title="Start swarm"
            >
              <Layers size={14} />
            </button>
          )}
          <button
            onClick={onSpawn}
            aria-label="Spawn agent"
            className="flex h-7 w-7 items-center justify-center rounded-md border border-lw-line-strong bg-lw-raised text-lw-text hover:border-[var(--theme-border,#4a4955)]"
            title="Spawn new agent"
          >
            <Plus size={14} />
          </button>
        </div>
      </div>

      {usage}

      {outside > 0 && (
        <div role="status" className="mx-3 mb-2 flex items-center justify-between gap-2 rounded-md border border-lw-line bg-lw-raised px-2.5 py-1.5 text-xs text-lw-needs">
          <span>◆ {outside} need{outside === 1 ? "s" : ""} you outside this filter</span>
          <button type="button" onClick={() => onStageFilter?.(null)} className="shrink-0 font-medium text-lw-link hover:underline">Show</button>
        </div>
      )}

      {stale && <StaleBanner asOf={stale.asOf} onRetry={stale.onRetry} />}

      <div className={cn("flex flex-col gap-0.5 px-2 pb-3", stale && "opacity-55")}>
        {reeve}
        {preparing}
        {!filter && counted.length === 0 && <NoAgentsRunning onSpawn={onSpawn} />}
        {filter && listed.length === 0 && (
          <p className="m-0 px-2 py-4 text-xs text-lw-text-2">
            No agents are {stageLabel(filter).toLowerCase()}.{" "}
            <button type="button" onClick={() => onStageFilter?.(null)} className="text-lw-link hover:underline">Show all</button>
          </p>
        )}
        <SidebarSelection.Provider value={selection}>
        {menu}
        {grouped && grouping ? (
          <>
            {agentGroupLayout(listed, grouping.known, { withUngrouped: dragging !== null }).map((block) => (
              <AgentGroupSection
                key={block.name ?? ""}
                block={block}
                grouping={grouping}
                dragging={dragging}
                onDropped={() => setDragging(null)}
                renderEntry={entry}
              />
            ))}
            <button
              type="button"
              onClick={grouping.newGroup}
              className="mt-2 flex items-center gap-1.5 self-start rounded px-2 py-1 text-xs text-lw-text-2 hover:bg-lw-raised hover:text-lw-text"
            >
              <Plus size={12} aria-hidden="true" />New group
            </button>
          </>
        ) : (
          <StatusList sections={taskSections(listed)} renderEntry={entry} fold={statusFold} />
        )}
        </SidebarSelection.Provider>
      </div>
    </div>
  );
}

interface EntryOptions {
  tasks: TaskCollapse;
  selectedId: string | null;
  onSelect: (taskId: string) => void;
  modifierHeld?: boolean;
  unseenArtifacts?: Record<string, number>;
  contexts?: Record<string, AgentContext>;
  onAgentContextMenu?: AgentMenuHandler;
  onDragStart?: (taskId: string) => void;
  onDragEnd?: () => void;
}

// entryRenderer draws a task: one agent as its row, several under the task's
// header. Rows are numbered in the order they are drawn, as listOrder has
// them, so one renderer serves one render of the list.
function entryRenderer({ tasks, unseenArtifacts, contexts, ...options }: EntryOptions) {
  let position = 0;
  return (item: TaskEntry) => {
    const index = position;
    if (item.kind === "single") {
      position += 1;
      const id = item.agent.task_id;
      return <AgentEntry key={id} {...options} agent={item.agent} index={index} selected={options.selectedId === id} unseen={unseenArtifacts?.[id] ?? 0} context={contexts?.[id]} />;
    }
    const collapsed = tasks.isCollapsed(item.key);
    position += collapsed ? 1 : item.slots.length;
    return <TaskGroupEntry key={`task:${item.key}`} {...options} group={item} collapsed={collapsed} onToggle={() => tasks.toggle(item.key)} index={index} unseenArtifacts={unseenArtifacts} contexts={contexts} />;
  };
}

// While the server is lost: when the list was last current, and Retry.
function StaleBanner({ asOf, onRetry }: { asOf: Date | null; onRetry: () => void }) {
  return (
    <div role="status" className="mx-3 mb-2 flex items-center justify-between gap-2 rounded-md border border-lw-line bg-lw-raised px-2.5 py-1.5 text-xs text-lw-error">
      <span>{asOf ? `As of ${clockTime(asOf)} · reconnecting` : "Reconnecting"}</span>
      <button type="button" onClick={onRetry} className="shrink-0 font-medium text-lw-link hover:underline">Retry</button>
    </div>
  );
}

// With nothing running but the Reeve: a way to start an agent.
function NoAgentsRunning({ onSpawn }: { onSpawn: () => void }) {
  return (
    <div className="flex flex-col items-start gap-2 px-2 py-4">
      <p className="m-0 text-xs text-lw-text-2">No agents are running.</p>
      <button
        type="button"
        onClick={onSpawn}
        className="flex items-center gap-1.5 rounded-md bg-lw-accent px-2.5 py-1 text-xs font-medium text-[var(--theme-canvas,#fff)] hover:brightness-110"
      >
        <Plus size={12} aria-hidden="true" />Spawn agent
      </button>
    </div>
  );
}

// HH:MM in the operator's locale.
function clockTime(date: Date): string {
  return date.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
}

// StatusList is the status groups in order, each of which folds away. The
// fold is held above the list, so a fold draws the whole list again and its
// rows are numbered afresh.
function StatusList({ sections, renderEntry, fold }: { sections: TaskSection[]; renderEntry: (entry: TaskEntry) => ReactNode; fold: StatusFold }) {
  return sections.map((section) => (
    <StatusSection key={section.section} section={section} renderEntry={renderEntry} folded={fold.isFolded(section.section)} onFold={() => fold.fold(section.section)} />
  ));
}

// StatusSection is the tasks whose most pressing agent is in one glance
// group, under its heading, which counts the agents in that state and folds
// the group away.
function StatusSection({ section: { section, entries, count }, renderEntry, folded, onFold }: {
  section: TaskSection;
  renderEntry: (entry: TaskEntry) => ReactNode;
  folded: boolean;
  onFold: () => void;
}) {
  const Icon = sectionIcon[section];
  return (
    <section aria-label={sectionLabels[section]} className="flex flex-col gap-0.5">
      <h2 className="m-0" aria-label={`${sectionLabels[section]}, ${count}`}>
        <button
          type="button"
          aria-expanded={!folded}
          aria-label={`${sectionLabels[section]}, ${count}`}
          onClick={onFold}
          className={cn("flex w-full items-center gap-1.5 rounded px-2 pb-1 pt-3 text-left text-xs font-semibold hover:bg-lw-raised", sectionTone[section])}
        >
          <ChevronRight size={12} aria-hidden="true" className={cn("shrink-0 text-lw-text-2 transition-transform", !folded && "rotate-90")} />
          <Icon size={12} aria-hidden="true" className="shrink-0" />
          <span>{sectionLabels[section]}</span>
          <span className="sr-only">, </span>
          <span className="font-normal tabular-nums text-lw-text-2">{count}</span>
        </button>
      </h2>
      {!folded && entries.map(renderEntry)}
    </section>
  );
}

// AgentGroupSection is one group: a header that collapses it and takes
// agents dropped on it, then its tasks, those that need the operator first.
function AgentGroupSection({ block, grouping, dragging, onDropped, renderEntry }: {
  block: AgentGroupBlock;
  grouping: AgentGrouping;
  dragging: string | null;
  onDropped: () => void;
  renderEntry: (entry: TaskEntry) => ReactNode;
}) {
  const label = block.name ?? "Ungrouped";
  const collapsed = grouping.isCollapsed(block.name);
  const count = block.agents.length;
  const [over, setOver] = useState(false);

  const draggedId = (event: DragEvent) => event.dataTransfer?.getData(AGENT_DRAG_TYPE) || dragging;
  const onDragOver = (event: DragEvent) => {
    if (!dragging && !event.dataTransfer?.types?.includes(AGENT_DRAG_TYPE)) return;
    event.preventDefault();
    if (event.dataTransfer) event.dataTransfer.dropEffect = "move";
    setOver(true);
  };
  const onDrop = (event: DragEvent) => {
    event.preventDefault();
    setOver(false);
    const id = draggedId(event);
    onDropped();
    if (!id || block.agents.some((agent) => agent.task_id === id)) return;
    grouping.move(id, block.name);
  };

  return (
    <section
      aria-label={label}
      data-drop-target={over ? "true" : undefined}
      onDragOver={onDragOver}
      onDragLeave={(event) => { if (!event.currentTarget.contains(event.relatedTarget as Node | null)) setOver(false); }}
      onDrop={onDrop}
      className={cn("flex flex-col gap-0.5 rounded-md", over && "bg-lw-accent/10 shadow-[inset_0_0_0_1px] shadow-lw-accent-ring")}
    >
      <div className="group/header flex items-center pt-2">
        <h2 className="m-0 min-w-0 flex-1">
          <button
            type="button"
            aria-expanded={!collapsed}
            aria-label={`${label}, ${count}${collapsed && block.needsYou > 0 ? `, ${block.needsYou} need you` : ""}`}
            onClick={() => grouping.toggle(block.name)}
            className="flex w-full min-w-0 items-center gap-1.5 rounded px-1.5 py-1 text-left text-xs font-semibold text-lw-text hover:bg-lw-raised"
          >
            <ChevronRight size={12} aria-hidden="true" className={cn("shrink-0 text-lw-text-2 transition-transform", !collapsed && "rotate-90")} />
            <span className={cn("min-w-0 truncate", !block.name && "text-lw-text-2")}>{label}</span>
            <span className="shrink-0 font-normal text-lw-faint">{count}</span>
            {collapsed && block.needsYou > 0 && (
              <span
                aria-label={`${block.needsYou} need you`}
                title={`${block.needsYou} need you`}
                className="ml-auto flex h-4 min-w-4 shrink-0 items-center justify-center rounded-full bg-lw-needs px-1 text-[10px] font-semibold text-black"
              >
                {block.needsYou}
              </span>
            )}
          </button>
        </h2>
        <GroupMenu name={block.name} label={label} grouping={grouping} />
      </div>
      {!collapsed && block.entries.map(renderEntry)}
      {!collapsed && count === 0 && dragging && (
        <div className="mx-2 mb-1 rounded border border-dashed border-lw-line-strong px-2 py-2 text-center text-[11px] text-lw-text-2">Drop here</div>
      )}
    </section>
  );
}

// GroupMenu is a group's actions, beside its header.
function GroupMenu({ name, label, grouping }: { name: string | null; label: string; grouping: AgentGrouping }) {
  const [open, setOpen] = useState(false);
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!open) return;
    const close = (event: Event) => {
      if (event instanceof KeyboardEvent ? event.key === "Escape" : !ref.current?.contains(event.target as Node)) setOpen(false);
    };
    document.addEventListener("mousedown", close);
    document.addEventListener("keydown", close);
    return () => {
      document.removeEventListener("mousedown", close);
      document.removeEventListener("keydown", close);
    };
  }, [open]);

  const item = (text: string, action: () => void, danger = false) => (
    <button
      type="button"
      role="menuitem"
      onClick={() => { setOpen(false); action(); }}
      className={cn("flex w-full items-center px-3 py-1.5 text-left text-xs hover:bg-zinc-800 focus:bg-zinc-800 focus:outline-none", danger ? "text-red-300" : "text-zinc-200")}
    >
      {text}
    </button>
  );

  return (
    <div ref={ref} className="relative shrink-0">
      <button
        type="button"
        aria-label={`${label} group actions`}
        aria-haspopup="menu"
        aria-expanded={open}
        onClick={() => setOpen((value) => !value)}
        className={cn("flex h-6 w-6 items-center justify-center rounded text-lw-text-2 hover:bg-lw-raised hover:text-lw-text focus:opacity-100 group-hover/header:opacity-100", open ? "opacity-100" : "opacity-0")}
      >
        <MoreHorizontal size={14} />
      </button>
      {open && (
        <div role="menu" aria-label={`${label} group`} className="absolute right-0 top-full z-20 mt-1 min-w-44 rounded-md border border-zinc-700 bg-zinc-900 py-1 shadow-xl">
          {name !== null && item("Rename group", () => grouping.renameGroup(name))}
          {item("Collapse all others", () => grouping.collapseOthers(name))}
          {name !== null && item("Delete group", () => grouping.deleteGroup(name), true)}
        </div>
      )}
    </div>
  );
}

// The row's first line (LEG-873): the agent tool's logo unless Settings ›
// Appearance turns it off (LEG-1049), a swarm role, the key, the row's marks
// and new artifacts, then its recent activity.
function EntryKeyLine({ agent, unseen, contextShare }: { agent: AgentInfo; unseen: number; contextShare?: number }) {
  const isConductor = agent.role === "conductor";
  const isWorker = Boolean(agent.parent_task_id) && !isConductor;
  const logos = useAgentToolLogos();
  return (
    <span className="flex min-w-0 items-center gap-1.5">
      {logos && <AgentToolLogo kind={agent.agent_kind} />}
      {isConductor && <span className="shrink-0 rounded bg-lw-accent-soft px-1.5 text-xs font-medium text-lw-accent-text">Conductor</span>}
      {isWorker && agent.role && <span className="shrink-0 rounded bg-lw-raised px-1.5 text-xs font-medium text-lw-text-2">{agent.role}</span>}
      <span className="min-w-0 truncate font-lw-mono text-xs text-lw-text-2">{agent.task_id}</span>
      <AgentRowMarks agent={agent} contextShare={contextShare} />
      <UnseenBadge unseen={unseen} />
      <ActivityBar quiet states={agent.state_timeline} className="ml-auto" />
    </span>
  );
}

// The row's second line: the title, then its number while the modifier is
// held, else how long the agent has been in its state.
function EntryTitleLine({ agent, index, modifierHeld, ink }: { agent: AgentInfo; index: number; modifierHeld?: boolean; ink: string }) {
  const time = formatAgentTime(stateSeconds(agent));
  const title = agent.task_title || agent.run_card?.title || "";
  return (
    <span className="flex min-w-0 items-baseline gap-2">
      <span className={cn("min-w-0 flex-1 truncate", ink)}>{title}</span>
      {modifierHeld && index < 9
        ? <NumberBadge index={index} />
        : time && <span className="shrink-0 font-lw-mono text-xs tabular-nums text-lw-text-2">{time}</span>}
    </span>
  );
}

// The row's own handlers: dragging it to another group, and its menu on a
// right click, each only when the list offers it.
function entryHandlers(agent: AgentInfo, onDragStart?: (taskId: string) => void, onAgentContextMenu?: AgentMenuHandler) {
  return { ...dragHandlers(agent.task_id, onDragStart), onContextMenu: contextMenuHandler(agent, onAgentContextMenu) };
}

// The row's ink: full for the selected, the finished and an agent at work,
// muted for one with nothing going on.
function entryInk(agent: AgentInfo, selected: boolean, finished: boolean): string {
  if (selected || finished || agent.activity) return "text-lw-text";
  return "text-[var(--theme-muted,#b4b3bd)]";
}

function AgentEntry({
  agent,
  index,
  selected,
  modifierHeld,
  unseen,
  context,
  onSelect,
  onAgentContextMenu,
  onDragStart,
  onDragEnd,
}: {
  agent: AgentInfo;
  index: number;
  selected: boolean;
  modifierHeld?: boolean;
  unseen: number;
  context?: AgentContext;
  onSelect: (taskId: string) => void;
  onAgentContextMenu?: AgentMenuHandler;
  // Makes the entry draggable to another group.
  onDragStart?: (taskId: string) => void;
  onDragEnd?: () => void;
}) {
  const isSwarm = Boolean(agent.parent_task_id);
  const finished = glanceSection(agent) === "finished";
  const share = agentContextShare(agent, context);

  // Two lines (LEG-873): the stage, the work, the tool and the context are
  // in the tooltip and the conversation's header, not the row.
  return (
    <div
      {...entryHandlers(agent, onDragStart, onAgentContextMenu)}
      onDragEnd={onDragEnd}
      className={cn(
        "group relative flex min-w-0 max-w-full items-start overflow-hidden rounded-md transition-colors",
        selected ? "bg-lw-selected shadow-[inset_0_0_0_1px] shadow-lw-accent-ring" : "hover:bg-lw-raised",
      )}
    >
      <SidebarAgentButton
        agent={agent}
        data-agent={agent.task_id}
        title={agentRowTitle(agent, share)}
        onOpen={onSelect}
        className="flex min-w-0 max-w-full flex-1 flex-col gap-0.5 overflow-hidden px-2.5 py-[7px] text-left"
      >
        <EntryKeyLine agent={agent} unseen={unseen} contextShare={share} />
        <EntryTitleLine agent={agent} index={index} modifierHeld={modifierHeld} ink={entryInk(agent, selected, finished)} />
      </SidebarAgentButton>
      {isSwarm && <SwarmEntryMenu agent={agent} />}
    </div>
  );
}
