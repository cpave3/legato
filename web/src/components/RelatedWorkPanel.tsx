import { useEffect, useRef, type ReactNode } from "react"
import { Link } from "react-router-dom"
import { X } from "lucide-react"
import { cn } from "../lib/utils"
import { taskPullRequests, type CardDetail } from "../lib/board-types"
import { pullStatus } from "../lib/pullStatus"
import type { RelatedWorkItem } from "../lib/task-activity"
import { missionPath } from "../lib/mission"
import type { LegatoNavigationKind } from "../lib/navigation"
import { relatedStatusChip, relatedStatusLabel, relatedStatusNote, relatedStatusText, splitRelated } from "../lib/relatedWork"
import { PullState } from "./PullState"
import { relatedAgentLabel, relatedLoopState, type RelatedAgent } from "../lib/related-agents"
import { runForest, treesInOrder, treeUnderWay } from "../lib/relatedRuns"
import { FinishedWorkRow, WorkCard } from "./RelatedRuns"

const KIND_LABEL: Record<LegatoNavigationKind, string> = {
  plan: "Plan",
  design: "Design",
  review: "Review",
  workflow_run: "Workflow",
  task: "Task",
  approval: "Approval",
}

interface RelatedWorkPanelProps {
  items: RelatedWorkItem[]
  // The agents on the other side of this agent's review loops.
  agents?: RelatedAgent[]
  // Switches the page to another agent.
  onOpenAgent?: (agentId: string) => void
  // The task the agent works for, once its details have loaded.
  card: CardDetail | null
  cardId: string
  onClose: () => void
  // A phone, or a window too narrow for a column beside the chat, gets the
  // panel as a full-screen sheet.
  mobile: boolean
}

function Group({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div role="group" aria-label={label} className="flex flex-col gap-1.5">
      <span aria-hidden="true" className="px-1 text-[11px] font-semibold tracking-[1px] text-lw-faint uppercase">{label}</span>
      {children}
    </div>
  )
}

// What a linked item is, with a design's revision.
function KindLabel({ item }: { item: RelatedWorkItem }) {
  if (item.revision === undefined) return <span>{KIND_LABEL[item.kind]}</span>
  return <span>{KIND_LABEL[item.kind]} · <span className="font-lw-mono">r{item.revision}</span></span>
}

const row = "flex flex-col gap-0.5 border-b border-[var(--theme-border,#222228)] px-3 py-2.5 text-lw-text no-underline last:border-b-0 hover:bg-lw-raised"
const rowHead = "flex items-center justify-between gap-2 text-xs text-lw-text-2"

// A review being captured: a quiet line beside the work, which says what it
// does on hover.
function CaptureRow({ item }: { item: RelatedWorkItem }) {
  return (
    <Link to={item.href} title={relatedStatusNote(item)} className="flex items-center gap-2 rounded-lg border border-lw-line bg-lw-surface px-3 py-2.5 text-lw-text no-underline hover:bg-lw-raised">
      <span aria-hidden="true" className="size-1.5 shrink-0 rounded-full bg-lw-live" />
      <span className="min-w-0 flex-1 truncate">{item.title}</span>
      <span className="shrink-0 text-xs text-lw-text-2">Recording changes</span>
    </Link>
  )
}

// Something else still under way: a review being captured is a quiet line,
// anything else a card with its status.
function UnderWayItem({ item }: { item: RelatedWorkItem }) {
  if (item.kind === "review" && item.status === "capturing") return <CaptureRow item={item} />
  const note = relatedStatusNote(item)
  return (
    <Link to={item.href} className="flex flex-col gap-1.5 rounded-lg border border-[var(--theme-border,#2d3a33)] bg-lw-surface px-3 py-2.5 text-lw-text no-underline hover:bg-lw-raised">
      <span className="flex items-center justify-between gap-2">
        <span className="min-w-0 truncate font-medium">{item.title}</span>
        <span className={cn("shrink-0 rounded px-[7px] font-lw-mono text-[11px] uppercase", relatedStatusChip(item.status))}>
          <span aria-hidden="true">● </span>{relatedStatusLabel(item.status)}
        </span>
      </span>
      <span className="text-xs text-lw-text-2">{KIND_LABEL[item.kind]}{note && ` · ${note}`}</span>
    </Link>
  )
}

// RelatedWorkPanel is the column beside an agent's chat that lists the work
// of its task: what is still under way, then the card on the board, its pull
// request, and the plans, designs, reviews and workflow runs that came of it.
// A workflow run and the runs it started are one piece of work (LEG-793).
export function RelatedWorkPanel({ items, agents = [], onOpenAgent, card, cardId, onClose, mobile }: RelatedWorkPanelProps) {
  const { trees, rest } = runForest(items)
  const going = treesInOrder(trees.filter(treeUnderWay))
  const finished = trees.filter((tree) => !treeUnderWay(tree))
  const { inProgress, linked } = splitRelated(rest)
  const prs = card ? taskPullRequests(card) : []
  const container = useRef<HTMLElement>(null)

  // A sheet that covers the page takes the keyboard with it.
  useEffect(() => {
    if (mobile) container.current?.focus()
  }, [mobile])

  const body = (
    <>
      <div className="flex shrink-0 items-center justify-between border-b border-[var(--theme-border,#222228)] py-2.5 pl-4 pr-2.5">
        <h2 className="m-0 text-[13px] font-semibold">Related work</h2>
        <button type="button" onClick={onClose} aria-label="Close related work" className="flex size-7 items-center justify-center rounded-md text-lw-text-2 hover:bg-lw-raised hover:text-lw-text">
          <X size={16} />
        </button>
      </div>
      <div className="flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto p-3">
        {(going.length > 0 || inProgress.length > 0) && (
          <Group label="In progress">
            {going.map((tree) => <WorkCard key={tree.run.id} root={tree} mobile={mobile} />)}
            {inProgress.map((item) => <UnderWayItem key={`${item.kind}:${item.id}`} item={item} />)}
          </Group>
        )}
        {agents.length > 0 && (
          <Group label="Agents">
            <div className="flex flex-col overflow-hidden rounded-lg border border-lw-line bg-lw-surface">
              {agents.map((agent) => {
                const head = (
                  <>
                    <span className={rowHead}>
                      <span>{relatedAgentLabel(agent)}{agent.role === "linked_task" && <> · <span className="font-lw-mono">{agent.task_id}</span></>}</span>
                      <span className="text-lw-text-2">{relatedLoopState(agent)}</span>
                    </span>
                    <span className="truncate">{agent.title || agent.task_id}</span>
                    {agent.status !== "none" && (
                      <span className={cn("text-xs", agent.status === "running" ? "text-lw-live" : "text-lw-faint")}>
                        {agent.status === "running" ? agent.activity || "running" : "ended"}
                      </span>
                    )}
                  </>
                )
                const key = `${agent.role}:${agent.agent_id ?? agent.task_id}:${agent.loop.task_id}`
                // Only a running agent can be selected: the agents page
                // lists running sessions, and an ended one has no chat or
                // terminal to show. The rest link to their loop.
                if (agent.agent_id && agent.status === "running" && onOpenAgent) {
                  const id = agent.agent_id
                  return (
                    <button key={key} type="button" onClick={() => onOpenAgent(id)} className={cn(row, "w-full cursor-pointer bg-transparent text-left")}>
                      {head}
                    </button>
                  )
                }
                return (
                  <Link key={key} to={agent.role === "linked_task" ? `/board?highlight_task=${encodeURIComponent(agent.task_id)}` : agent.loop.link} className={row}>
                    {head}
                  </Link>
                )
              })}
            </div>
          </Group>
        )}
        <Group label="Linked">
          <div className="flex flex-col overflow-hidden rounded-lg border border-lw-line bg-lw-surface">
            <Link to={`/board?highlight_task=${encodeURIComponent(cardId)}`} className={row} title="Show this task on the board">
              <span className={rowHead}>
                <span>Card · <span className="font-lw-mono">{cardId}</span></span>
                {card?.status && <span className="text-lw-link">{card.status}</span>}
              </span>
              {card && <span className="truncate">{card.title}</span>}
            </Link>
            <Link to={missionPath(cardId)} className={row}>
              <span className={rowHead}><span>Mission Control</span></span>
              <span className="truncate">Where this work stands</span>
            </Link>
            {prs.map(pr => (
              <a key={`${pr.repo}#${pr.pr_number}`} href={pr.pr_url} target="_blank" rel="noreferrer" className={row}>
                <span className={rowHead}>
                  <span>Pull request · <span className="font-lw-mono">#{pr.pr_number}</span></span>
                </span>
                <span className="truncate font-lw-mono text-xs">{pr.branch || pr.repo}</span>
                <span className="flex flex-wrap items-center gap-x-1.5 text-xs text-lw-text-2">
                  <PullState status={pullStatus(pr)} />
                  {pr.comment_count > 0 && <><span aria-hidden="true" className="text-lw-faint">·</span><span>{pr.comment_count} {pr.comment_count === 1 ? "comment" : "comments"}</span></>}
                </span>
              </a>
            ))}
            {linked.map((item) => (
              <Link key={`${item.kind}:${item.id}`} to={item.href} className={row}>
                <span className={rowHead}>
                  <KindLabel item={item} />
                  <span className={relatedStatusText(item.status)}>{relatedStatusLabel(item.status)}</span>
                </span>
                <span className="truncate">{item.title}</span>
              </Link>
            ))}
            {finished.map((tree) => <FinishedWorkRow key={tree.run.id} root={tree} mobile={mobile} className={row} />)}
          </div>
        </Group>
        <span className="px-1 text-xs text-lw-faint">Plans, designs, reviews and PRs this agent creates appear here.</span>
      </div>
    </>
  )

  if (mobile) {
    return (
      <section
        ref={container}
        role="dialog"
        aria-label="Related work"
        tabIndex={-1}
        onKeyDown={(event) => { if (event.key === "Escape") onClose() }}
        className="fixed inset-0 z-50 flex flex-col bg-lw-ground font-lw text-[13px] text-lw-text outline-none"
        // A sheet spans the screen, so it sets aside index.css's margin for
        // dialogs on a phone.
        style={{ maxWidth: "none", maxHeight: "none", paddingTop: "env(safe-area-inset-top)", paddingBottom: "env(safe-area-inset-bottom)" }}
      >
        {body}
      </section>
    )
  }

  return (
    <aside ref={container} aria-label="Related work" className="flex w-80 shrink-0 flex-col border-l border-[var(--theme-border,#222228)] bg-[var(--theme-surface,#141417)] font-lw text-[13px] text-lw-text">
      {body}
    </aside>
  )
}
