import { agoText } from "../../../lib/mission"
import { pullText, pullToneClass } from "../../../lib/pullStatus"
import type { WorkItemPR, WorkItemView, WorkLayer } from "../../../lib/workItem"
import type { WorkSource } from "../../../lib/workItems"
import { cn } from "../../../lib/utils"
import { Chip } from "../../ui/Chip"
import { Why } from "../parts"
import { CardLink, MainSection, Row, Rows, textLink } from "./parts"

// A pull request; its read is said where it is not the section's.
function PRRow({ pr, read, now }: { pr: WorkItemPR; read?: string; now: number }) {
  return (
    <Row className="grid grid-cols-[3.75rem_minmax(0,1fr)]">
      <a href={pr.url} target="_blank" rel="noopener noreferrer" aria-label={`#${pr.number}, in a new tab`} className={cn(textLink, "font-lw-mono text-xs")}>#{pr.number}</a>
      <div className="flex min-w-0 flex-col gap-0.5">
        <span className="min-w-0 break-words">{pr.title || pr.repo}</span>
        <span className="flex flex-wrap gap-x-2 text-body-dense">
          <span className={pullToneClass(pr.status.tone)}>{pullText(pr.status)}</span>
          {pr.waits_for && <span className="text-lw-text-2">Waits for {pr.waits_for}</span>}
          {pr.status.read_at && agoText(pr.status.read_at, now) !== agoText(read, now) && <span className="text-lw-text-2">read {agoText(pr.status.read_at, now)}</span>}
        </span>
        {pr.status.notes?.map((note) => <Why key={note}>{note}</Why>)}
      </div>
    </Row>
  )
}

// The pull requests of other cards that the item's open reviews hold.
function otherLayers(item: WorkItemView): [string, WorkLayer[]][] {
  const byCard = new Map<string, WorkLayer[]>()
  for (const layer of (item.facts?.loops ?? []).filter((loop) => loop.open).flatMap((loop) => loop.layers ?? [])) {
    if (layer.task && layer.task !== item.task_id) byCard.set(layer.task, [...byCard.get(layer.task) ?? [], layer])
  }
  return [...byCard]
}

function OtherRow({ card, layers, item }: { card: string; layers: WorkLayer[]; item: WorkItemView }) {
  const approved = layers.filter((layer) => layer.approved).length
  return (
    <Row className="justify-between">
      <span className="min-w-0 text-body-dense text-lw-text-2">{layers.length} {layers.length === 1 ? "PR" : "PRs"} of <CardLink taskId={card} card={item.cards[card]} />, in the same review</span>
      {approved > 0 && <Chip tone="live">{approved === layers.length ? "Approved" : `${approved} approved`}</Chip>}
    </Row>
  )
}

function GitHubRead({ source, now }: { source: WorkSource; now: number }) {
  return <span className={cn(source.behind && "text-lw-needs")}>GitHub read {agoText(source.read_at, now)}{source.behind && ", behind"}</span>
}

// PullRequests are the item's, in the words of the one status (LEG-725), and
// in a line those of other cards its review holds.
export function PullRequests({ item, now }: { item: WorkItemView; now: number }) {
  const others = otherLayers(item)
  if (!item.prs.length && !others.length) return null
  const github = item.sources.find((source) => source.name === "github" && source.read_at)
  return (
    <MainSection id="prs" title="Pull requests and CI" aside={github && <GitHubRead source={github} now={now} />}>
      <Rows rows={item.prs} render={(pr) => <PRRow key={`${pr.repo}#${pr.number}`} pr={pr} read={github?.read_at} now={now} />} />
      {others.length > 0 && <ul className="m-0 list-none border-t border-lw-line p-0">
        {others.map(([card, layers]) => <OtherRow key={card} card={card} layers={layers} item={item} />)}
      </ul>}
    </MainSection>
  )
}
