import { CheckCircle2 } from "lucide-react"
import { useAgentInView, type useRailApprovals, type useRailItems } from "../../hooks/useNeedsYou"
import { decisionOf } from "../../lib/attentionDecision"
import { itemAgent, streamRows, type StreamRow } from "../../lib/needsYou"
import { PeerApprovalCard } from "../approvals/ApprovalTray"
import { DecisionActs, DecisionRow, type Seen } from "./DecisionRow"
import { NeedsYouRow } from "../needsYou/NeedsYouRow"
import { RailApproval } from "../needsYou/RailApproval"
import { EmptyState } from "../ui/EmptyState"

const PLACE = "flex min-h-0 flex-1 flex-col gap-2.5 overflow-y-auto p-3"

interface StreamProps {
  list: ReturnType<typeof useRailItems>
  approvals: ReturnType<typeof useRailApprovals>
}

// Stream is Attention's entries, in the order they are served: the rail's,
// and the phone's sheet's. With none it says so (and fact, when given), beside
// what the last press still says or has open.
export function Stream({ list, approvals, fact }: StreamProps & { fact?: string }) {
  const inView = useAgentInView()
  const rows = streamRows(list.items, approvals.approvals, approvals.peers)
  return (
    <DecisionActs items={list.items} className={PLACE}>
      {(seen) => <>
        {rows.map((row) => <Entry key={keyOf(row)} row={row} seen={seen} inView={inView} list={list} approvals={approvals} />)}
        {list.loaded && rows.length === 0 && <EmptyState icon={CheckCircle2} title="Nothing waits here" fact={fact} level={3} />}
      </>}
    </DecisionActs>
  )
}

function keyOf(row: StreamRow): string {
  if (row.kind === "item") return row.item.id
  return row.kind === "peer" ? `peer:${row.peer.instance_id}:${row.peer.id}` : `approval:${row.approval.id}`
}

function Entry({ row, seen, inView, list, approvals }: StreamProps & { row: StreamRow; seen: Seen; inView: string | null }) {
  if (row.kind === "approval") return <RailApproval approval={row.approval} of={row.item} wanted={approvals.wanted} inView={inView} onDone={approvals.refresh} />
  if (row.kind === "peer") return <PeerApprovalCard approval={row.peer} />
  const { item } = row
  const here = inView !== null && itemAgent(item) === inView
  if (decisionOf(item)) return <DecisionRow item={item} seen={seen} here={here} />
  return <NeedsYouRow item={item} here={here} onAction={list.onAction} onDismiss={list.onDismiss} pending={list.pending === item.id} />
}
