import { Link } from "react-router-dom"
import { clock } from "../../../lib/mission"
import type { WorkItemView, WorkLoop, WorkPass } from "../../../lib/workItem"
import { Why } from "../parts"
import { CardLink, MainSection, Row, Rows, textLink } from "./parts"

// How a pass ended, in a word beside its line.
function Verdict({ pass }: { pass: WorkPass }) {
  if (pass.state === "reviewing") return <span className="text-lw-live">Under way</span>
  if (pass.verdict === "clean") return <span className="text-lw-live">Approved</span>
  if (pass.verdict === "changes") return <span className="text-lw-needs">Changes</span>
  return <span className="text-lw-text-2">{pass.state}</span>
}

function PassRow({ pass, now }: { pass: WorkPass; now: number }) {
  const at = pass.ended_at ?? pass.started_at
  return (
    <Row className="grid grid-cols-[4rem_minmax(0,1fr)_auto]">
      <span className="font-medium">Pass {pass.pass}</span>
      <Why><Verdict pass={pass} />{pass.line && pass.state !== "reviewing" && <> · {pass.line}</>}</Why>
      {at && <span className="font-lw-mono text-xs text-lw-text-2"><span className="sr-only">{pass.ended_at ? "ended " : "started "}</span>{clock(at, now)}</span>}
    </Row>
  )
}

// The other cards whose pull requests a loop reviews with the item's.
function sharers(loop: WorkLoop, item: WorkItemView): string[] {
  const cards = [loop.owner, ...(loop.layers ?? []).map((layer) => layer.task)]
  return [...new Set(cards)].filter((card): card is string => !!card && card !== item.task_id)
}

function loopAside(loop: WorkLoop): string {
  const count = loop.passes?.length ?? 0
  const passes = count === 1 ? "1 pass" : `${count} passes`
  return loop.open ? passes : `${passes} · ${(loop.outcome || "ended").replaceAll("_", " ")}`
}

// ReviewLoops are an item's reviews, each with its passes: those open first, then the
// newest.
export function ReviewLoops({ item, now }: { item: WorkItemView; now: number }) {
  const loops = [...item.facts?.loops ?? []].reverse().sort((a, b) => Number(b.open) - Number(a.open))
  return loops.map((loop, i) => {
    const shared = sharers(loop, item)
    const passes = [...loop.passes ?? []].reverse()
    return (
      <MainSection key={loop.id} id={`loop-${loop.id}`} title={loop.open || i === 0 ? "Review loop" : "Earlier review loop"} aside={<>
        {loopAside(loop)}
        {shared.map((card) => <span key={card}> · shared with <CardLink taskId={card} card={item.cards[card]} /></span>)}
        {loop.run_id && <> · <Link to={`/workflows/runs/${encodeURIComponent(loop.run_id)}`} className={textLink}>Open run</Link></>}
      </>}>
        {passes.length === 0
          ? <p className="m-0 px-4 py-2.5 text-body-dense text-lw-text-2">No pass yet</p>
          : <Rows rows={passes} render={(pass) => <PassRow key={pass.pass} pass={pass} now={now} />} />}
      </MainSection>
    )
  })
}
