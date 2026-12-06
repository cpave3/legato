import { Link } from "react-router-dom"
import { useTokenUsage } from "../../../hooks/useTokenUsage"
import { externalHref, legatoHref } from "../../../lib/navigation"
import { age, cardPath, clock, stateText } from "../../../lib/mission"
import { usageLink, usageWords } from "../../../lib/tokenUsage"
import { hasLinks, runStep, runTree, type WorkBrief, type WorkItemAttention, type WorkItemView, type WorkRun, type WorkStateChange } from "../../../lib/workItem"
import { sentenceCase } from "../../../lib/sentenceCase"
import { Chip } from "../../ui/Chip"
import { chipTone, type Tone } from "../look"
import { Why } from "../parts"
import { AddWait } from "./Links"
import { Row, Rows, SecondarySection, textLink } from "./parts"

// The sections beside a work item's reviews and pull requests: rows that
// open on a phone.

const runTones: Record<string, Tone> = { running: "live", waiting_manual: "needs", paused: "needs", failed: "error", succeeded: "live", completed: "live" }

function RunRow({ run, depth, item }: { run: WorkRun; depth: number; item: WorkItemView }) {
  const stuck = item.facts?.loops?.some((loop) => loop.run_id === run.id && loop.open && loop.phase === "stuck")
  const step = runStep(run)
  return (
    <Row className="items-center justify-between">
      <span className="min-w-0 flex-1 break-words" style={{ paddingLeft: `${Math.min(depth, 4) * 18}px` }}>
        <Link to={`/workflows/runs/${encodeURIComponent(run.id)}`} className={textLink}>{run.title || run.workflow}</Link>
        {step && <span className="text-body-dense text-lw-text-2"> · step: {step}</span>}
      </span>
      <Chip tone={chipTone(stuck ? "needs" : runTones[run.status])}>{sentenceCase(stuck ? "stuck" : run.status.replaceAll("_", " "))}</Chip>
    </Row>
  )
}

export function Runs({ item }: { item: WorkItemView }) {
  const rows = runTree(item.facts?.runs ?? [])
  if (!rows.length) return null
  // Those that go on first, each with its children.
  const roots = rows.reduce<{ run: WorkRun; depth: number }[][]>((groups, row) => {
    if (row.depth === 0) groups.push([row])
    else groups[groups.length - 1].push(row)
    return groups
  }, [])
  const live = (group: { run: WorkRun }[]) => Number(group.some(({ run }) => run.live))
  const ordered = roots.reverse().sort((a, b) => live(b) - live(a)).flat()
  return (
    <SecondarySection id="runs" title="Workflow runs" summary={String(rows.length)}>
      <Rows rows={ordered} limit={6} render={({ run, depth }) => <RunRow key={run.id} run={run} depth={depth} item={item} />} />
    </SecondarySection>
  )
}

export function Card({ item, off, onAdd }: { item: WorkItemView; off: boolean; onAdd?: () => void }) {
  const column = item.facts?.card.column ?? item.column ?? ""
  return (
    <SecondarySection id="card" title="Card" summary={column}>
      <ul className="m-0 list-none p-0">
        <Row className="items-center justify-between"><span>{column || "On the board"}{item.worker && <span className="text-lw-text-2"> · away on {item.worker.name}</span>}</span><Link to={cardPath(item.task_id)} className={textLink}>Open card</Link></Row>
        {onAdd && !hasLinks(item) && <Row className="items-center justify-between"><span className="text-lw-text-2">Waits for nothing</span><AddWait off={off} onAdd={onAdd} /></Row>}
      </ul>
    </SecondarySection>
  )
}

const briefWords: Record<string, string> = { ready: "Ready", stale: "Out of date", briefing: "Being written", failed: "Could not be written" }

function Written({ brief, now }: { brief: WorkBrief; now: number }) {
  return <>
    <span>{briefWords[brief.state] ?? brief.state}{!!brief.pending && ` · ${brief.pending} to work through`}{brief.ended_at && <span className="font-lw-mono text-xs text-lw-text-2"> {clock(brief.ended_at, now)}</span>}</span>
    <Link to={`/review/brief/${encodeURIComponent(brief.loop_id)}`} className={textLink}>Open brief</Link>
  </>
}

export function Brief({ item, now }: { item: WorkItemView; now: number }) {
  const { briefs = [], loops = [] } = item.facts ?? {}
  const current = briefs.filter((brief) => brief.current)
  const none = loops.some((loop) => loop.open && !loop.approved) ? ["not written yet", "Written once the review approves"] : ["none", "None"]
  const states = [...new Set(current.map((brief) => (briefWords[brief.state] ?? brief.state).toLowerCase()))]
  return (
    <SecondarySection id="brief" title="Review brief" summary={states.join(", ") || none[0]}>
      <ul className="m-0 list-none p-0">
        {current.map((brief) => <Row key={brief.id} className="justify-between"><Written brief={brief} now={now} /></Row>)}
        {!current.length && <Row className="justify-between"><span className="text-lw-text-2">{none[1]}</span></Row>}
      </ul>
    </SecondarySection>
  )
}

function AttentionRow({ each, now }: { each: WorkItemAttention; now: number }) {
  const path = legatoHref(each.navigation)
  const external = externalHref(each.navigation)
  const since = age(each.since, now)
  return (
    <Row className="justify-between">
      <span className="min-w-0 flex-1 break-words">
        {path ? <Link to={path} className={textLink}>{each.title}</Link> : external ? <a href={external} target="_blank" rel="noopener noreferrer" className={textLink}>{each.title}</a> : each.title}
        {each.reason && <Why>{each.reason}</Why>}
      </span>
      {since && <span className="text-xs text-lw-text-2">open {since}</span>}
    </Row>
  )
}

export function Attention({ item, now }: { item: WorkItemView; now: number }) {
  if (!item.attention.length) return null
  return (
    <SecondarySection id="attention" title="Attention" summary={`${item.attention.length} open`}>
      <Rows rows={item.attention} render={(each) => <AttentionRow key={each.id} each={each} now={now} />} />
    </SecondarySection>
  )
}

// Cost is what the item's model requests used, by its key (LEG-734).
export function Cost({ item }: { item: WorkItemView }) {
  const report = useTokenUsage({ group_by: "step", task: item.key })
  const measured = report && report.totals.requests > 0 ? usageWords(report.totals) : ""
  return (
    <SecondarySection id="cost" title="Cost" summary={measured || "not measured"}>
      <ul className="m-0 list-none p-0">
        <Row>{measured ? <Link to={usageLink({ task: item.key }, "step")} className={textLink}>{measured}</Link> : <span className="text-lw-text-2">Not measured</span>}</Row>
      </ul>
    </SecondarySection>
  )
}

function ChangeRow({ change, now }: { change: WorkStateChange; now: number }) {
  const words = (state: string) => state ? stateText({ state }) : "nothing"
  const moved = change.from_state !== change.to_state
  return (
    <Row className="grid grid-cols-[auto_minmax(0,1fr)]">
      <span className="font-lw-mono text-xs text-lw-text-2">{clock(change.at, now)}</span>
      <Why>
        {moved && <span className="text-lw-text">{change.from_state && `${words(change.from_state)} → `}{words(change.to_state)}</span>}
        {change.reason && <>{moved && ": "}{change.reason}</>}
        {change.cause && <span className="text-xs"> · {change.cause.replaceAll("_", " ")}</span>}
      </Why>
    </Row>
  )
}

export function History({ item, now }: { item: WorkItemView; now: number }) {
  if (!item.history.length) return null
  const count = item.history.length
  return (
    <SecondarySection id="history" title="State history" summary={count === 1 ? "1 change" : `${count} changes`}>
      <Rows rows={item.history} limit={6} render={(change) => <ChangeRow key={change.id} change={change} now={now} />} />
    </SecondarySection>
  )
}
