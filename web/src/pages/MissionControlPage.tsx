import { Bell } from "lucide-react"
import { useSearchParams } from "react-router-dom"
import { ActsProvider } from "../components/mission/act/ActsProvider"
import { BlockedLane, DoneLane, MovingLane, Parked, StalledLane } from "../components/mission/Lanes"
import { NeedsYouLane } from "../components/mission/NeedsYouLane"
import { Behind, Stopped } from "../components/mission/Notices"
import { UntiedLane } from "../components/mission/UntiedLane"
import { type Tone } from "../components/mission/look"
import { KeepPlace, RowsSkeleton } from "../components/mission/parts"
import { useAnswered, type Retry } from "../hooks/useAnswered"
import { PageColumn } from "../components/shell/PageFrame"
import { PageHeader } from "../components/shell/PageHeader"
import { Button } from "../components/ui/Button"
import { useNavigationSummary } from "../hooks/useNavigationSummary"
import { useNow } from "../hooks/useNow"
import { useWorkItems } from "../hooks/useWorkItems"
import { agoText, buildMission, clock, machineText, missionTab, workerNames, type Mission, type MissionTab } from "../lib/mission"
import { openNeedsYou } from "../lib/railState"
import type { WorkLoad, WorkView } from "../lib/workItems"
import { cn } from "../lib/utils"

// Mission (LEG-743, reworked in LEG-1025 Direction C): focused single-lane tabs
// in PageHeader on the centred 1080px list column, dense rows with an inline
// inspect drawer, and a compact pulse footer. Works out no state. See
// docs/ai/web-ui.md § Mission.

interface TabSpec {
  id: MissionTab
  label: string
  count: string
  tone: Tone
}

const badgeTones: Record<Tone, string> = {
  needs: "bg-lw-needs-soft text-lw-needs",
  error: "bg-lw-error-soft text-lw-error",
  live: "bg-lw-live-soft text-lw-live",
  done: "bg-lw-done-soft text-lw-done",
  plain: "bg-lw-raised text-lw-text-2",
}

function visibleTabs(active: MissionTab, mission?: Mission, untiedCount = 0): TabSpec[] {
  if (!mission) {
    return [
      { id: "needs_you", label: "Needs you", count: "–", tone: "plain" },
      { id: "stalled", label: "Stalled", count: "–", tone: "plain" },
      { id: "moving", label: "Moving", count: "–", tone: "plain" },
      { id: "done", label: "Done today", count: "–", tone: "plain" },
    ]
  }
  const blockedCount = Number(mission.counts.blocked)
  const tabs: TabSpec[] = [
    { id: "needs_you", label: "Needs you", count: mission.counts.needs_you, tone: mission.counts.needs_you === "0" ? "plain" : "needs" },
    { id: "stalled", label: "Stalled", count: mission.counts.stalled, tone: mission.stalled.length > 0 ? "error" : "plain" },
  ]
  if (blockedCount > 0 || active === "blocked") {
    tabs.push({ id: "blocked", label: "Blocked", count: mission.counts.blocked, tone: "plain" })
  }
  tabs.push(
    { id: "moving", label: "Moving", count: mission.counts.moving, tone: mission.moving.length > 0 ? "live" : "plain" },
    { id: "done", label: "Done today", count: mission.counts.done, tone: mission.done.length > 0 ? "done" : "plain" },
  )
  if (untiedCount > 0 || active === "untied") {
    tabs.push({ id: "untied", label: "Untied", count: String(untiedCount), tone: "plain" })
  }
  return tabs
}

export function MissionControlPage() {
  const [params, setParams] = useSearchParams()
  const active = missionTab(params.get("lane"))
  const selectTab = (next: MissionTab) => {
    const updated = new URLSearchParams(params)
    if (next === "needs_you") updated.delete("lane")
    else updated.set("lane", next)
    setParams(updated, { replace: true })
  }

  const query = useWorkItems()
  const now = useNow(10_000)
  const { retry, unanswered } = useAnswered(query, now)
  const view = query.data
  const read = { updatedAt: query.dataUpdatedAt || undefined, retry }

  if (view) {
    return (
      <Known
        view={view}
        mission={missionNow(view, unanswered)}
        active={active}
        onSelect={selectTab}
        unanswered={unanswered}
        now={now}
        retry={retry}
        read={read}
      />
    )
  }
  if (query.isError) {
    return (
      <Frame tabs={<LaneTabs active={active} onSelect={selectTab} />} read={read}>
        <Stopped title="Legato did not say where work stands." detail={query.error.message} {...retry} />
      </Frame>
    )
  }
  return (
    <Frame tabs={<LaneTabs active={active} onSelect={selectTab} />} read={read}>
      <span role="status" className="text-xs text-lw-text-2">Reading agents, runs and GitHub…</span>
      <RowsSkeleton />
    </Frame>
  )
}

// Read is when the page last read the work, and how to read it again.
type Read = { updatedAt?: number; retry: Retry }

function missionNow(view: WorkView, unanswered: boolean): Mission {
  const mission = buildMission(view)
  return unanswered ? { ...mission, late: true, clear: false } : mission
}

function Known({ view, mission, active, onSelect, unanswered, now, retry, read }: {
  view: WorkView
  mission: Mission
  active: MissionTab
  onSelect: (tab: MissionTab) => void
  unanswered: boolean
  now: number
  retry: Retry
  read: Read
}) {
  const from = clock(view.as_of, now)
  return (
    <Frame tabs={<LaneTabs active={active} mission={mission} untiedCount={view.untied.length} onSelect={onSelect} />} read={read}>
      {mission.late
        ? <Stopped title={unanswered ? "Legato is not answering." : `Legato stopped working out states at ${from}.`} detail={`What's below is from ${from}. Buttons are off until it answers.`} {...retry} />
        : <Behind sources={mission.behind} names={workerNames(view.items)} now={now} />}
      <ActsProvider items={view.items} off={mission.late}>
        <div role="tabpanel" aria-label={tabLabel(active)} className="flex min-w-0 flex-col gap-4">
          {active === "needs_you" && <NeedsYouLane mission={mission} view={view} now={now} />}
          {active === "stalled" && <StalledLane items={mission.stalled} now={now} off={mission.late} />}
          {active === "blocked" && <BlockedLane groups={mission.groups} />}
          {active === "moving" && <MovingLane items={mission.moving} now={now} />}
          {active === "done" && <DoneLane items={mission.done} now={now} />}
          {active === "untied" && <UntiedLane threads={view.untied} now={now} off={mission.late} />}
        </div>
      </ActsProvider>
      <PulseFooter view={view} late={mission.late} now={now} />
    </Frame>
  )
}

const tabLabels: Record<MissionTab, string> = {
  needs_you: "Needs you",
  stalled: "Stalled",
  blocked: "Blocked",
  moving: "Moving",
  done: "Done today",
  untied: "Untied",
}

function tabLabel(tab: MissionTab): string {
  return tabLabels[tab]
}

// LaneTabs sit inside PageHeader so one lane is in focus at a time on a stable
// 1080px column, preventing multi-column reflow when items move between lanes.
function LaneTabs({ active, mission, untiedCount, onSelect }: {
  active: MissionTab
  mission?: Mission
  untiedCount?: number
  onSelect: (tab: MissionTab) => void
}) {
  const tabs = visibleTabs(active, mission, untiedCount)
  return (
    <div role="tablist" aria-label="Mission lanes" className="flex gap-1 overflow-x-auto">
      {tabs.map((tab) => {
        const selected = tab.id === active
        return (
          <button
            key={tab.id}
            type="button"
            role="tab"
            aria-selected={selected}
            data-keep={`tab:${tab.id}`}
            onClick={() => onSelect(tab.id)}
            className={cn(
              "-mb-px inline-flex min-h-11 shrink-0 items-center gap-1.5 whitespace-nowrap border-b-2 px-3 text-body-dense font-medium transition-colors",
              selected ? "border-lw-accent font-semibold text-lw-text" : "border-transparent text-lw-text-2 hover:text-lw-text",
            )}
          >
            <span>{tab.label}</span>{" "}
            <span data-tab-count className={cn("rounded-sm px-1.5 py-0.5 font-lw-mono text-xs tabular-nums", badgeTones[tab.tone])}>
              {tab.count}
            </span>
          </button>
        )
      })}
    </div>
  )
}

function Frame({ tabs, read, children }: { tabs: React.ReactNode; read: Read; children: React.ReactNode }) {
  return (
    <div className="flex h-full min-h-0 min-w-0 flex-1 flex-col overflow-hidden bg-lw-ground font-lw text-sm text-lw-text">
      <PageHeader
        width="list"
        title="Mission"
        tabs={tabs}
        updatedAt={read.updatedAt}
        onRefresh={read.retry.onRetry}
        refreshing={read.retry.busy}
        actions={<AttentionBell />}
      />
      <KeepPlace className="@container min-h-0 flex-1 overflow-y-auto">
        <PageColumn width="list" className="flex flex-col gap-4 py-4 sm:py-5">
          {children}
        </PageColumn>
      </KeepPlace>
    </div>
  )
}

function PulseFooter({ view, late, now }: { view: WorkView; late: boolean; now: number }) {
  return (
    <footer aria-label="Fleet status" className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 rounded-xl border border-lw-line bg-lw-surface px-4 py-2.5 text-xs text-lw-text-2">
      <div className="flex flex-wrap items-center gap-x-4 gap-y-1">
        <LoadText load={view.load} />
        <AsOf view={view} late={late} now={now} />
      </div>
      <Parked count={view.parked_started} />
    </footer>
  )
}

// AttentionBell opens the Attention sheet on a phone, where the rail is not.
function AttentionBell() {
  const { data: summary } = useNavigationSummary()
  const waiting = (summary?.rail ?? 0) + (summary?.peer_approvals ?? 0)
  return (
    <Button variant="outline" size="sm" className="min-h-11 md:hidden" aria-label={`Attention: ${waiting}`} onClick={openNeedsYou}>
      <Bell size={16} aria-hidden="true" />{waiting > 0 && <span aria-hidden="true" className="font-lw-mono text-lw-needs tabular-nums">{waiting}</span>}
    </Button>
  )
}

const counted = (n: number, one: string, many: string) => n === 1 ? one : many

function LoadText({ load }: { load?: WorkLoad }) {
  if (!load) return null
  const reviewers = load.reviewers?.working ?? 0
  const machine = machineText(load)
  return <>
    <span><span className="font-medium text-lw-text tabular-nums">{load.working}</span> {counted(load.working, "agent", "agents")} working{reviewers > 0 && `, ${reviewers} of them ${counted(reviewers, "a reviewer", "reviewers")}`}</span>
    {load.background > 0 && <span>{load.background} in background</span>}
    {machine && <span>{machine}</span>}
  </>
}

function AsOf({ view, late, now }: { view: WorkView; late: boolean; now: number }) {
  const github = view.sources.find((source) => source.name === "github" && source.read_at)
  return <>
    <span>As of <time dateTime={view.as_of} className="font-lw-mono text-lw-text tabular-nums">{clock(view.as_of, now, true)}</time></span>
    {late && view.as_of && <span className="text-lw-error">{agoText(view.as_of, now)}</span>}
    {github && <span className={cn(github.behind && "text-lw-needs")}>GitHub read {agoText(github.read_at, now)}{github.behind && ", behind"}</span>}
  </>
}
