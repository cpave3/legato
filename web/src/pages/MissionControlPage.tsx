import { Bell } from "lucide-react"
import { ActsProvider } from "../components/mission/act/ActsProvider"
import { BlockedLane, DoneLane, MovingLane, Parked, StalledLane } from "../components/mission/Lanes"
import { NeedsYouLane } from "../components/mission/NeedsYouLane"
import { Behind, Stopped } from "../components/mission/Notices"
import { UntiedLane } from "../components/mission/UntiedLane"
import { ink, panel, type Tone } from "../components/mission/look"
import { KeepPlace, RowsSkeleton } from "../components/mission/parts"
import { useAnswered, type Retry } from "../hooks/useAnswered"
import { PageColumn } from "../components/shell/PageFrame"
import { PageHeader } from "../components/shell/PageHeader"
import { Button } from "../components/ui/Button"
import { useNavigationSummary } from "../hooks/useNavigationSummary"
import { useNow } from "../hooks/useNow"
import { useWorkItems } from "../hooks/useWorkItems"
import { agoText, buildMission, clock, machineText, workerNames, type Mission } from "../lib/mission"
import { openNeedsYou } from "../lib/railState"
import type { WorkLane, WorkLoad, WorkView } from "../lib/workItems"
import { cn } from "../lib/utils"

// Mission (LEG-743): every work item by lane, as the state engine
// has it. It works out no state, and no button moves a row: each reads what its
// decision rests on first (act/), and the row leaves as the engine has it. See docs/ai/web-ui.md § Mission Control.

const lanes: { lane: WorkLane; label: string; tone: Tone }[] = [
  { lane: "needs_you", label: "Needs you", tone: "needs" },
  { lane: "stalled", label: "Stalled", tone: "error" },
  { lane: "blocked", label: "Blocked", tone: "plain" },
  { lane: "moving", label: "Moving", tone: "live" },
  { lane: "done", label: "Done today", tone: "done" },
]

export function MissionControlPage() {
  const query = useWorkItems()
  const now = useNow(10_000)
  const { retry, unanswered } = useAnswered(query, now)
  const view = query.data
  const read = { updatedAt: query.dataUpdatedAt || undefined, retry }
  if (view) return <Known view={view} mission={missionNow(view, unanswered)} unanswered={unanswered} now={now} retry={retry} read={read} />
  if (query.isError) return <Frame meta={null} read={read}><Stopped title="Legato did not say where work stands." detail={query.error.message} {...retry} /></Frame>
  return <Frame meta={<span role="status">Reading agents, runs and GitHub…</span>} read={read}><LaneStrip /><RowsSkeleton /></Frame>
}

// Read is when the page last read the work, and how to read it again.
type Read = { updatedAt?: number; retry: Retry }

// missionNow is the view's rows; what was last read while Legato does not
// answer is as late as what its engine stopped working out.
function missionNow(view: WorkView, unanswered: boolean): Mission {
  const mission = buildMission(view)
  return unanswered ? { ...mission, late: true, clear: false } : mission
}

function Known({ view, mission, unanswered, now, retry, read }: { view: WorkView; mission: Mission; unanswered: boolean; now: number; retry: Retry; read: Read }) {
  const from = clock(view.as_of, now)
  return (
    <Frame meta={<><LoadText load={view.load} /><AsOf view={view} late={mission.late} now={now} /></>} read={read}>
      {mission.late
        ? <Stopped title={unanswered ? "Legato is not answering." : `Legato stopped working out states at ${from}.`} detail={`What's below is from ${from}. Buttons are off until it answers.`} {...retry} />
        : <Behind sources={mission.behind} names={workerNames(view.items)} now={now} />}
      <LaneStrip mission={mission} />
      <ActsProvider items={view.items} off={mission.late}><NeedsYouLane mission={mission} view={view} now={now} /></ActsProvider>
      <Rest view={view} mission={mission} now={now} />
    </Frame>
  )
}

// Rest is the lanes under Needs you, in two columns where there is room. With
// nothing stalled or blocked, what moves takes their column. The cards parked
// with nothing running end the second column.
function Rest({ view, mission, now }: { view: WorkView; mission: Mission; now: number }) {
  const stuck = mission.stalled.length + mission.groups.length > 0
  const moving = <MovingLane items={mission.moving} now={now} />
  return (
    <div className="grid items-start gap-4 @4xl:grid-cols-2">
      <div className="flex min-w-0 flex-col gap-4">
        <StalledLane items={mission.stalled} now={now} off={mission.late} />
        <BlockedLane groups={mission.groups} />
        {!stuck && moving}
      </div>
      <div className="flex min-w-0 flex-col gap-4">
        {stuck && moving}
        <DoneLane items={mission.done} now={now} />
        <UntiedLane threads={view.untied} now={now} off={mission.late} />
        <Parked count={view.parked_started} />
      </div>
    </div>
  )
}

// Frame is the page: its header, then what the work's view says of itself
// (the load, as of when), then the lanes.
function Frame({ meta, read, children }: { meta: React.ReactNode; read: Read; children: React.ReactNode }) {
  return (
    <div className="flex h-full min-h-0 min-w-0 flex-1 flex-col overflow-hidden bg-lw-ground font-lw text-sm text-lw-text">
      <PageHeader width="full" title="Mission" updatedAt={read.updatedAt} onRefresh={read.retry.onRetry} refreshing={read.retry.busy} actions={<AttentionBell />} />
      <KeepPlace className="@container min-h-0 flex-1 overflow-y-auto">
        <PageColumn width="full" className="flex flex-col gap-4 py-4 sm:py-5">
          {meta && <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-lw-text-2">{meta}</div>}
          {children}
        </PageColumn>
      </KeepPlace>
    </div>
  )
}

// AttentionBell opens the Attention sheet on a phone, where the rail is not.
function AttentionBell() {
  const { data: summary } = useNavigationSummary()
  const waiting = (summary?.rail ?? 0) + (summary?.peer_approvals ?? 0)
  return (
    <Button variant="outline" size="sm" className="min-h-11 md:hidden" aria-label={`Attention: ${waiting}`} onClick={openNeedsYou}>
      <Bell size={16} aria-hidden="true" />{waiting > 0 && <span aria-hidden="true" className="font-lw-mono text-lw-needs">{waiting}</span>}
    </Button>
  )
}

const counted = (n: number, one: string, many: string) => n === 1 ? one : many

function LoadText({ load }: { load?: WorkLoad }) {
  if (!load) return null
  const reviewers = load.reviewers?.working ?? 0
  const machine = machineText(load)
  return <>
    <span><span className="font-medium text-lw-text">{load.working}</span> {counted(load.working, "agent", "agents")} working{reviewers > 0 && `, ${reviewers} of them ${counted(reviewers, "a reviewer", "reviewers")}`}</span>
    {load.background > 0 && <span>{load.background} in background</span>}
    {machine && <span>{machine}</span>}
  </>
}

function AsOf({ view, late, now }: { view: WorkView; late: boolean; now: number }) {
  const github = view.sources.find((source) => source.name === "github" && source.read_at)
  return <>
    <span>As of <time dateTime={view.as_of} className="font-lw-mono text-lw-text">{clock(view.as_of, now, true)}</time></span>
    {late && view.as_of && <span className="text-lw-error">{agoText(view.as_of, now)}</span>}
    {github && <span className={cn(github.behind && "text-lw-needs")}>GitHub read {agoText(github.read_at, now)}{github.behind && ", behind"}</span>}
  </>
}

// LaneStrip counts each lane's rows; dashes until they are known.
function LaneStrip({ mission }: { mission?: Mission }) {
  return (
    <nav aria-label="Lanes" className={cn(panel, "grid grid-cols-5")}>
      {lanes.map(({ lane, label, tone }, i) => {
        const count = mission?.counts[lane] ?? "–"
        const none = count === "0" || !mission
        const look = cn("flex min-h-11 min-w-0 flex-col items-center gap-x-2 px-0.5 py-2.5 text-center @xl:flex-row @xl:items-baseline @xl:px-4 @xl:text-left", i > 0 && "border-l border-lw-line")
        const inside = <>
          <b className={cn("font-lw-mono text-lg font-semibold leading-6 @xl:text-xl", none ? "text-lw-text-2" : ink(tone))}>{count}</b>
          <span className="text-xs text-lw-text-2 @xl:truncate @xl:text-body-dense">{label}</span>
        </>
        return none && lane !== "needs_you"
          ? <div key={lane} className={look}>{inside}</div>
          : <a key={lane} href={`#mission-${lane}`} data-keep={`lane:${lane}`} className={cn(look, "no-underline hover:bg-lw-raised")}>{inside}</a>
      })}
    </nav>
  )
}
