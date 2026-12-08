import { ItemHeading } from "../components/shell/ItemHeading"
import { EmptyState } from "../components/ui/EmptyState"
import { Chip } from "../components/ui/Chip"
import { useState } from "react"
import { ArrowLeft, SearchX } from "lucide-react"
import { PageColumn } from "../components/shell/PageFrame"
import { PageHeader } from "../components/shell/PageHeader"
import { Link, useParams } from "react-router-dom"
import { ActsProvider } from "../components/mission/act/ActsProvider"
import { ClearDialog } from "../components/mission/act/ClearDialog"
import { Agents } from "../components/mission/item/Agents"
import { Attention, Brief, Card, Cost, History, Runs } from "../components/mission/item/Beside"
import { DecisionHead } from "../components/mission/item/DecisionHead"
import { laneTone } from "../components/mission/item/laneTone"
import { Lifecycle } from "../components/mission/item/Lifecycle"
import { Links } from "../components/mission/item/Links"
import { PullRequests } from "../components/mission/item/PullRequests"
import { ReviewLoops } from "../components/mission/item/ReviewLoops"
import { StateHead } from "../components/mission/item/StateHead"
import { DeclareDialog } from "../components/mission/item/WaitDialogs"
import { WhyThisState } from "../components/mission/item/WhyThisState"
import { Secondaries, textLink } from "../components/mission/item/parts"
import { Behind, Stopped } from "../components/mission/Notices"
import { chipTone } from "../components/mission/look"
import { KeepPlace, LastKnown, RowsSkeleton } from "../components/mission/parts"
import { useAnswered, type Retry } from "../hooks/useAnswered"
import { useNow } from "../hooks/useNow"
import { useWorkItem } from "../hooks/useWorkItems"
import { age, cardPath, clock, engineLate, itemLastKnown, missionPath, sourcesBehind, stateText, workerNames } from "../lib/mission"
import type { WorkItemView } from "../lib/workItem"
import { WorkItemsError } from "../lib/workItems"
import { cn } from "../lib/utils"
import { GoToAgentButton } from "../components/GoToAgentButton"

// One work item (LEG-744): every thread of it and why it is in its state, as
// the state engine has it (GET /api/work-items/{id}). It works out no state.
// See docs/ai/web-ui.md § One work item.

export function MissionItemPage() {
  const { taskId = "" } = useParams()
  // Another item is another page: no dialog or opened row of the last one.
  return <ItemPage key={taskId} taskId={taskId} />
}

function ItemPage({ taskId }: { taskId: string }) {
  const query = useWorkItem(taskId)
  const now = useNow(10_000)
  const { retry, unanswered } = useAnswered(query, now)
  const gone = query.error instanceof WorkItemsError && query.error.status === 404
  if (gone) return <Frame><NoItem taskId={taskId} /></Frame>
  if (query.data) return <Known item={query.data} unanswered={unanswered} now={now} retry={retry} />
  if (query.isError) return <Frame><Stopped title="Legato did not say where this work stands." detail={query.error.message} {...retry} /></Frame>
  return <Frame><p role="status" className="m-0 text-xs text-lw-text-2">Reading this work…</p><RowsSkeleton /></Frame>
}

// Waits is what the page's dialogs of waits are about, one or none.
type Waits = { adding: true } | { clearing: { id: number; label: string } } | null

function WaitDialog({ waits, ...rest }: { waits: Waits; item: WorkItemView; off: boolean; onClose: () => void }) {
  if (!waits) return null
  return "adding" in waits ? <DeclareDialog {...rest} /> : <ClearDialog condition={waits.clearing} {...rest} />
}

// Freshness says what is shown is late, else which sources are behind.
function Freshness({ item, late, unanswered, now, retry }: { item: WorkItemView; late: boolean; unanswered: boolean; now: number; retry: Retry }) {
  const from = clock(item.as_of, now)
  if (!late) return <Behind sources={sourcesBehind(item.sources)} names={workerNames([item])} now={now} />
  return <Stopped title={unanswered ? "Legato is not answering." : `Legato stopped working out states at ${from}.`} detail={`What's below is from ${from}. Buttons are off until it answers.`} {...retry} />
}

function Known({ item, unanswered, now, retry }: { item: WorkItemView; unanswered: boolean; now: number; retry: Retry }) {
  const [waits, setWaits] = useState<Waits>(null)
  const late = unanswered || engineLate(item.sources)
  // A card away on a worker waits for what its worker says, and one that is
  // done for nothing.
  const onAdd = item.worker || item.state === "done" ? undefined : () => setWaits({ adding: true })
  const onClear = (id: number) => setWaits({ clearing: { id, label: item.conditions?.find((each) => each.id === id)?.label ?? "it" } })
  return (
    <Frame band={<Head item={item} now={now} />} actions={<GoToAgentButton taskId={item.task_id} />}>
      <ActsProvider items={[item]} off={late}>
      <Freshness item={item} late={late} unanswered={unanswered} now={now} retry={retry} />
      {item.decision ? <DecisionHead item={item} now={now} /> : <StateHead item={item} off={late} now={now} />}
      <Lifecycle item={item} now={now} />
      <div className="grid items-start gap-4 @4xl:grid-cols-[minmax(0,1.15fr)_minmax(0,1fr)]">
        <div className="flex min-w-0 flex-col gap-4">
          <ReviewLoops item={item} now={now} />
          <PullRequests item={item} now={now} />
          <Links item={item} now={now} off={late} onAdd={onAdd} onClear={onClear} />
          <WhyThisState item={item} now={now} />
        </div>
        <div className="flex min-w-0 flex-col gap-4">
          <Agents item={item} now={now} />
          <Secondaries>
            <Runs item={item} />
            <Card item={item} off={late} onAdd={onAdd} />
            <Brief item={item} now={now} />
            <Attention item={item} now={now} />
            <Cost item={item} />
            <History item={item} now={now} />
          </Secondaries>
        </div>
      </div>
      <WaitDialog waits={waits} item={item} off={late} onClose={() => setWaits(null)} />
      </ActsProvider>
    </Frame>
  )
}

function Frame({ band, actions, children }: { band?: React.ReactNode; actions?: React.ReactNode; children: React.ReactNode }) {
  return (
    <div className="flex h-full min-h-0 min-w-0 flex-1 flex-col overflow-hidden bg-lw-ground font-lw text-lw-text">
      <PageHeader width="list" title="Mission" actions={actions} tabs={band ?? <div className="pb-3"><Link to="/mission" className="inline-flex min-h-6 items-center gap-1 text-xs text-lw-text-2 hover:text-lw-text"><ArrowLeft size={14} aria-hidden="true" />All work items</Link></div>} />
      <KeepPlace className="@container min-h-0 flex-1 overflow-y-auto text-sm">
        <PageColumn width="list" className="flex flex-col gap-4 py-4 md:py-6">
          {children}
        </PageColumn>
      </KeepPlace>
    </div>
  )
}

function Unblocks({ item }: { item: WorkItemView }) {
  const { count, items } = item.unblocks
  if (!count) return null
  const shown = items.slice(0, 3)
  return <span>Unblocks {shown.map((freed, i) => <span key={freed.task_id}>{i > 0 && ", "}<Link to={missionPath(freed.task_id)} className={cn(textLink, "font-lw-mono")}>{freed.key}</Link></span>)}{count > shown.length && ` and ${count - shown.length} more`}</span>
}

function Head({ item, now }: { item: WorkItemView; now: number }) {
  const since = age(item.state_since, now)
  return <ItemHeading back={{ to: "/mission", label: "All work items" }} title={item.title || item.key} meta={<>
    <span className="font-lw-mono">{item.key}</span>
    {item.repos.map((repo) => <span key={repo} className="break-all font-lw-mono">{repo}</span>)}
    <Chip tone={chipTone(laneTone[item.lane])}>{stateText(item)}</Chip>
    {since && since !== "now" && <span className="font-lw-mono">for {since}</span>}
    {itemLastKnown(item) && <LastKnown />}
    {item.worker && <span>on {item.worker.name}{item.worker.as_of && <>, as of <span className="font-lw-mono text-lw-text">{clock(item.worker.as_of, now)}</span></>}</span>}
    <Unblocks item={item} />
    <span>As of <time dateTime={item.as_of} className="font-lw-mono text-lw-text">{clock(item.as_of, now, true)}</time></span>
  </>} />
}

// NoItem is a card that is no work item: archived, deleted, or none of
// Legato's to look after.
function NoItem({ taskId }: { taskId: string }) {
  return <EmptyState icon={SearchX} title={`Legato has no work item for ${taskId}`} fact="It may be archived or deleted, or not worked out yet."
    action={<Link to={cardPath(taskId)} className={cn(textLink, "inline-flex min-h-11 items-center")}>Open card</Link>} />
}
