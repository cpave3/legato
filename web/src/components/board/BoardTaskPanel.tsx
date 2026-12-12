import type { ReactNode } from "react"
import { Link } from "react-router-dom"
import { X } from "lucide-react"
import type { BoardCard, CardDetail, PRMetaView } from "../../lib/board-types"
import { missionPath } from "../../lib/mission"
import { pullStatus } from "../../lib/pullStatus"
import { PullState } from "../PullState"
import { MarkdownBody } from "../MarkdownBody"
import { agentStripLook, formatDuration, priorityTone } from "../../lib/boardCard"
import { TaskAgentAction } from "./TaskAgentAction"
import { providerLabel } from "../../lib/providers"
import { cardSource } from "../../lib/boardCard"
import { WorkStrip } from "../WorkLine"
import { awayLook, awayTime, kindLabel, purposeLabel, workerHistoryURL } from "../../lib/away"
import { AwayPullRequests } from "./AwayPullRequests"
import { cn } from "../../lib/utils"
import { accountLabel, agentKindLabel } from "../../lib/agentKind"
import { useReeveName } from "../../lib/reeveName"
import { Button } from "../ui/Button"
import { SectionLabel } from "../ui/SectionLabel"

interface BoardTaskPanelProps {
  card: BoardCard
  column: string
  // The task's full record, once it has been read; null until then.
  detail: CardDetail | null
  onClose: () => void
  onOpenDetails: () => void
  onMove: () => void
  onOpenURL: (url: string) => void
  // Hand the task off to a worker; absent when no worker is paired.
  onHandOff?: () => void
  // An away task's Return and Recall.
  awayActions?: ReactNode
}

function Property({ label, children }: { label: string; children: ReactNode }) {
  return <>
    <dt className="text-lw-text-2">{label}</dt>
    <dd className="m-0 min-w-0 break-words">{children}</dd>
  </>
}

// presetLabel is a review preset by name and the start of its digest, which
// says whether two loops ran the same definition.
function presetLabel(name: string, digest?: string): string {
  return digest ? `${name} · ${digest.slice(0, "sha256:".length + 12)}` : name
}

const secondaryButton = "min-w-0 flex-1 basis-0 truncate px-2"

// The selected card beside the board, as the TUI's task panel: where it
// stands, the start of its description, and what can be done with it.
// An away task's panel: where it went and how, the worker's state of it as
// last heard, and a way to open it there. It changes only on the worker.
function AwayProperties({ card, actions }: { card: BoardCard; actions?: ReactNode }) {
  const away = card.away!
  const look = awayLook(away)
  return (
    <section aria-label="Away" className="flex flex-col gap-2.5 border-b border-lw-line px-4 py-3.5">
      <div className={cn("flex items-center gap-1.5 rounded-md px-2.5 py-1.5 text-xs", look.tint, look.tone)}>
        <span aria-hidden="true">{look.glyph}</span><span className="min-w-0 truncate">{look.label}</span>
      </div>
      <dl className="m-0 grid grid-cols-[96px_minmax(0,1fr)] gap-y-2">
        <Property label="Worker">{away.worker}</Property>
        <Property label="Purpose">{purposeLabel(away.purpose)}</Property>
        <Property label="Started from">{kindLabel(away.kind)}</Property>
        {away.agent_kind && <Property label="Agent tool">{agentKindLabel(away.agent_kind)}{away.account && ` · ${accountLabel(away.account, away.account_label)}`}</Property>}
        <Property label="Branch"><span className="font-lw-mono text-xs">{away.branch}</span></Property>
        <Property label="Repository"><span className="font-lw-mono text-xs">{away.repo}</span></Property>
        <Property label="Left">{away.left_column}</Property>
        <Property label="Handed off"><time dateTime={away.handed_off_at} className="text-lw-text-2">{awayTime(away.handed_off_at)}</time></Property>
        {away.review?.preset && <Property label="Review preset"><span title={away.review.preset_digest}>{presetLabel(away.review.preset, away.review.preset_digest)}</span></Property>}
      </dl>
      <div className="flex flex-col gap-1.5">
        <SectionLabel as="p">Pull requests</SectionLabel>
        <AwayPullRequests prs={card.pull_requests ?? []} branches={away.branches ?? []} />
      </div>
      {away.review?.links && away.review.links.length > 0 && (
        <div className="flex flex-col gap-1">
          <SectionLabel as="p">Legato's reviews</SectionLabel>
          {away.review.links.map((link) => <a key={link.pr} href={link.url} target="_blank" rel="noreferrer" className="w-fit text-[13px] text-lw-link hover:underline">Review of #{link.pr}</a>)}
        </div>
      )}
      {away.url && <a href={away.url} target="_blank" rel="noreferrer" className="w-fit text-[13px] text-lw-link hover:underline">Open on {away.worker}</a>}
      {workerHistoryURL(away) && <a href={workerHistoryURL(away)} target="_blank" rel="noreferrer" className="w-fit text-[13px] text-lw-link hover:underline">Session history on {away.worker}</a>}
      {actions}
    </section>
  )
}

function PullRequestsProperty({ pullRequests }: { pullRequests: PRMetaView[] }) {
  if (pullRequests.length === 0) return null
  return <Property label={pullRequests.length === 1 ? "Pull request" : "Pull requests"}>
    <ul aria-label="Pull requests" className="m-0 flex list-none flex-col gap-0.5 p-0">
      {pullRequests.map(pr => <li key={`${pr.repo}#${pr.pr_number}`} className="flex flex-wrap items-baseline gap-x-1.5">
        {pr.pr_url ? <a href={pr.pr_url} target="_blank" rel="noreferrer" className="font-lw-mono text-lw-link hover:underline">#{pr.pr_number}</a> : <span className="font-lw-mono">#{pr.pr_number}</span>}
        <span className="text-xs"><PullState status={pullStatus(pr)} /></span>
      </li>)}
    </ul>
  </Property>
}

// The agent running here (never for an away task), or the time agents
// spent on the task while none runs.
function AgentProperties({ card }: { card: BoardCard }) {
  const reeve = useReeveName()
  const look = card.agent_active ? agentStripLook(card, reeve) : null
  const spent = formatDuration(card.working_seconds + card.waiting_seconds + card.error_seconds)
  return <>
    {!card.away && <Property label="Agent">
      {look
        ? <span className={look.tone}>{look.tool ? `${look.label} · ${look.tool}` : look.label}</span>
        : <span className="text-lw-text-2">None yet</span>}
    </Property>}
    {!card.agent_active && spent && <Property label="Agent time"><span className="text-lw-text-2">{spent}</span></Property>}
  </>
}

// Where the task stands. The column, the agent and the pull requests are
// left out for an away task, which keeps them on its worker.
function TaskProperties({ card, column, ready }: { card: BoardCard; column: string; ready: CardDetail | null }) {
  const here = !card.away
  return (
    <dl className="m-0 grid grid-cols-[96px_minmax(0,1fr)] gap-y-2 border-b border-lw-line px-4 py-3.5">
      {here && <Property label="Column">{column}</Property>}
      {card.priority && <Property label="Priority"><span className={priorityTone(card.priority)}>{card.priority}</span></Property>}
      {card.issue_type && <Property label="Type">{card.issue_type}</Property>}
      <Property label="Workspace">{card.workspace_name || <span className="text-lw-text-2">Unassigned</span>}</Property>
      <AgentProperties card={card} />
      {here && <PullRequestsProperty pullRequests={card.pull_requests ?? []} />}
      {ready?.worktree && <Property label="Worktree"><span className="font-lw-mono text-xs">{ready.worktree.branch}</span></Property>}
    </dl>
  )
}

// The page to open: the ticket's at its provider, else the first pull
// request's, else none.
function OpenPageButton({ card, ready, onOpenURL }: { card: BoardCard; ready: CardDetail | null; onOpenURL: (url: string) => void }) {
  const providerURL = ready?.remote_meta?.url || ""
  if (providerURL) return <Button variant="outline" size="sm" onClick={() => onOpenURL(providerURL)} className={secondaryButton}>Open in {providerLabel(card.provider) || "browser"}</Button>
  const prURL = card.pull_requests?.[0]?.pr_url || ready?.pr_meta?.pr_url || ""
  if (!prURL) return null
  return <Button variant="outline" size="sm" onClick={() => onOpenURL(prURL)} className={secondaryButton}>Open PR</Button>
}

// Under the description: the agent action, or for an away task where its
// changes come from, and the buttons.
function PanelActions({ card, ready, onOpenDetails, onMove, onOpenURL, onHandOff }: Pick<BoardTaskPanelProps, "card" | "onOpenDetails" | "onMove" | "onOpenURL" | "onHandOff"> & { ready: CardDetail | null }) {
  const here = !card.away
  return (
    <div className="flex flex-col gap-2 border-t border-lw-line px-4 py-3.5">
      {card.away
        ? <p className="m-0 text-xs text-lw-text-2">Changes come from {card.away.worker} when the task comes back. Talk to its agent there.</p>
        : <TaskAgentAction
          taskId={card.id}
          worktreePath={ready?.worktree?.path}
          rememberedWorkingDir={ready?.code_context?.working_dir}
          resumableAgentKinds={ready?.resumable_agent_kinds}
        />}
      <div className="flex gap-2">
        <Button variant="outline" size="sm" onClick={onOpenDetails} className={secondaryButton}>Open details</Button>
        {here && <Button variant="outline" size="sm" onClick={onMove} className={secondaryButton}>Move</Button>}
        {here && onHandOff && <Button variant="outline" size="sm" onClick={onHandOff} className={secondaryButton}>Hand off…</Button>}
        <OpenPageButton card={card} ready={ready} onOpenURL={onOpenURL} />
      </div>
      <Link to={missionPath(card.id)} className="w-fit text-[13px] text-lw-link underline-offset-2 hover:underline">Open in Mission</Link>
    </div>
  )
}

export function BoardTaskPanel({ card, column, detail, onClose, onOpenDetails, onMove, onOpenURL, onHandOff, awayActions }: BoardTaskPanelProps) {
  // The record read may still be the task selected before.
  const ready = detail?.id === card.id ? detail : null

  return (
    <aside aria-label="Selected task" className="flex w-[360px] shrink-0 flex-col border-l border-lw-line bg-lw-surface font-lw">
      <div className="flex flex-col gap-1.5 border-b border-lw-line px-4 py-4">
        <div className="flex items-center justify-between font-lw-mono text-xs text-lw-text-2">
          <span className="truncate">{cardSource(card)}</span>
          <Button variant="ghost" size="icon-sm" aria-label="Close task panel" onClick={onClose} className="-mr-2"><X size={16} aria-hidden="true" /></Button>
        </div>
        <h2 className="m-0 text-base font-semibold leading-6">{card.title}</h2>
      </div>

      <WorkStrip work={card.work} away={card.away} className="border-b border-lw-line px-4 py-2.5" />
      {card.away && <AwayProperties card={card} actions={awayActions} />}
      <TaskProperties card={card} column={column} ready={ready} />
      <div className="min-h-0 flex-1 overflow-y-auto px-4 py-3.5 text-lw-text-2">
        {card.away && <SectionLabel as="p" className="mb-2">Description, read-only while away</SectionLabel>}
        {!ready
          ? <p className="m-0 text-lw-text-2">Reading the task…</p>
          : ready.description_md
            ? <MarkdownBody body={ready.description_md} />
            : <p className="m-0 text-lw-text-2">No description</p>}
      </div>
      <PanelActions card={card} ready={ready} onOpenDetails={onOpenDetails} onMove={onMove} onOpenURL={onOpenURL} onHandOff={onHandOff} />
    </aside>
  )
}
