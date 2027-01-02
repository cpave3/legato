import { useEffect, useId, useRef, useState, type ReactNode } from "react"
import { Link, useLocation } from "react-router-dom"
import { Bell, ChevronRight, Search, X } from "lucide-react"
import { openNeedsYou } from "../lib/railState"
import { cn } from "../lib/utils"
import { useCommandPalette } from "../hooks/useCommandPalette"
import { SectionLabel } from "./ui/SectionLabel"
import { badgeTone, navIcons, sectionActive, sectionBadge, sectionName, type NavSection } from "../lib/navSections"
import { animatedAgentActivityEnabled, setAnimatedAgentActivityEnabled } from "../lib/appearancePreferences"
import { NavIcon } from "./NavRail"
import { TAB_BAR_ATTRIBUTE, useModalLayer } from "./ui/useModalLayer"

function Badge({ section, className }: { section: Pick<NavSection, "count" | "badge" | "tone">; className?: string }) {
  return (
    <span aria-hidden="true" className={cn("h-4.5 min-w-4.5 rounded-lg px-1 text-center font-lw-mono text-xs font-medium leading-4.5 tabular-nums", badgeTone[section.tone ?? "neutral"], className)}>
      {sectionBadge(section)}
    </span>
  )
}

const tabClass = (active: boolean) => cn(
  "relative flex min-h-12 flex-col items-center justify-center gap-1 text-xs font-medium no-underline",
  active ? "text-lw-text" : "text-lw-text-2",
)

// MobileTabBar is the bar along the foot of a phone: the four sections used
// most, Mission first, and More for the rest.
export function MobileTabBar({ attentionCount, sections, connected, moreOpen, onMore }: {
  attentionCount: number
  sections: Record<string, NavSection>
  connected: boolean
  moreOpen: boolean
  onMore: () => void
}) {
  const { pathname, search } = useLocation()
  // On a phone the agent list and the ensemble are one tab, with the
  // ensemble's grid and its count.
  const agents: NavSection = { ...sections.agents, icon: navIcons.ensemble, count: sections.ensemble.count, tone: "live", noun: sections.ensemble.noun }
  const tabs = [sections.mission, sections.board, agents, sections.review]
  const rest = [sections.plans, sections.designs, sections.learning, sections.workflows]
  const restActive = moreOpen || [...rest, sections.shipping, sections.macros, sections.knowledge, sections.reports, sections.remote, sections.audit, sections.settings].some((section) => sectionActive(section, pathname, search))

  return (
    <nav aria-label="Primary navigation" {...{ [TAB_BAR_ATTRIBUTE]: "" }} className="fixed inset-x-0 bottom-0 z-40 grid grid-cols-5 border-t border-lw-line bg-lw-rail px-1 pb-[env(safe-area-inset-bottom)] pt-1.5 font-lw md:hidden">
      {/* Read out, not drawn: on a phone More shows the connection, and the
          offline notice covers a lost one. Drawn, it sat over the More tab. */}
      <span role="status" aria-label="Connection" className="sr-only">{connected ? "Synced" : "Offline"}</span>
      {tabs.map((section) => {
        const active = section.key === "agents" ? pathname.startsWith("/agents") : sectionActive(section, pathname, search)
        return (
          <Link key={section.key} to={section.to} aria-label={sectionName(section)} aria-current={active ? "page" : undefined} className={tabClass(active)}>
            <NavIcon d={section.icon} size={22} />
            <span>{section.label}</span>
            {!!section.count && <Badge section={section} className="absolute left-1/2 top-0 ml-1.5" />}
          </Link>
        )
      })}
      <button type="button" onClick={onMore} aria-label={attentionCount ? `More, Attention: ${attentionCount}` : "More"} aria-expanded={moreOpen} className={tabClass(restActive)}>
        <NavIcon d={navIcons.more} size={22} />
        <span>More</span>
        {attentionCount > 0 && <Badge section={{ count: attentionCount, tone: "needs" }} className="absolute left-1/2 top-0 ml-1.5" />}
      </button>
    </nav>
  )
}

function Group({ label, children }: { label: string; children: ReactNode }) {
  const id = useId()
  return (
    <div role="group" aria-labelledby={id} className="flex flex-col gap-1.5">
      <SectionLabel as="span" id={id} className="pl-1">{label}</SectionLabel>
      <div className="divide-y divide-lw-line rounded-xl border border-lw-line bg-lw-surface">{children}</div>
    </div>
  )
}

const row = "flex min-h-13 items-center justify-between gap-3 px-3.5 text-sm text-lw-text no-underline"

function SectionRow({ section, onClick }: { section: NavSection; onClick?: () => void }) {
  const { pathname, search } = useLocation()
  return (
    <Link to={section.to} onClick={onClick} aria-label={sectionName(section)} aria-current={sectionActive(section, pathname, search) ? "page" : undefined} className={row}>
      <span>{section.label}</span>
      <span className="flex items-center gap-2">
        {!!section.count && <Badge section={section} />}
        <ChevronRight size={16} aria-hidden="true" className="text-lw-faint" />
      </span>
    </Link>
  )
}

function Toggle({ label, on, onChange }: { label: string; on: boolean; onChange: (on: boolean) => void }) {
  return (
    <div className={row}>
      <span>{label}</span>
      <button
        type="button"
        role="switch"
        aria-checked={on}
        aria-label={label}
        onClick={() => onChange(!on)}
        className={cn("flex h-[26px] w-11 shrink-0 items-center rounded-full p-[3px] transition-colors", on ? "justify-end bg-lw-accent" : "justify-start bg-lw-line-strong")}
      >
        <span className="size-5 rounded-full bg-white" />
      </button>
    </div>
  )
}

function MoreAction({ icon, label, count, onClick }: {
  icon: ReactNode
  label: string
  count?: number
  onClick: () => void
}) {
  return (
    <button
      type="button"
      aria-label={count === undefined ? undefined : `${label}: ${count}`}
      onClick={onClick}
      className="flex min-h-13 w-full shrink-0 items-center justify-between gap-3 rounded-xl border border-lw-line-strong bg-lw-surface px-3.5 text-left text-sm font-medium text-lw-text"
    >
      <span className="flex items-center gap-2.5">{icon}{label}</span>
      <span className="flex items-center gap-2">
        {!!count && <Badge section={{ badge: String(count), tone: "needs" }} />}
        <ChevronRight size={16} aria-hidden="true" className="text-lw-faint" />
      </span>
    </button>
  )
}

const PROMPT_DETECTION_KEY = "legato:prompt-detection"

// MoreSheet holds what the tab bar has no room for: the server in use, the
// other queues and tools, and the settings reached for most on a phone.
export function MoreSheet({ attentionCount, sections, connected, servers, activeServerName, baseUrl, onSwitchServer, onClose }: {
  sections: Record<string, NavSection>
  connected: boolean
  attentionCount: number
  servers: { name: string; url: string }[]
  activeServerName: string
  baseUrl: string
  onSwitchServer: (url: string) => void
  onClose: () => void
}) {
  const [switching, setSwitching] = useState(false)
  const serverTrigger = useRef<HTMLButtonElement>(null)
  const serverChoices = useRef<HTMLDivElement>(null)
  const serverChoicesId = useId()
  const closeServers = () => { setSwitching(false); serverTrigger.current?.focus() }

  useEffect(() => {
    if (!switching) return
    const current = serverChoices.current?.querySelector<HTMLButtonElement>('[aria-current="true"]')
    const first = current ?? serverChoices.current?.querySelector("button")
    first?.focus()
  }, [switching])
  const [promptDetection, setPromptDetection] = useState(() => localStorage.getItem(PROMPT_DETECTION_KEY) !== "false")
  const [animated, setAnimated] = useState(animatedAgentActivityEnabled)

  const containerRef = useRef<HTMLDivElement>(null)
  const palette = useCommandPalette()
  useModalLayer({ open: true, onClose, containerRef, keepTabBar: true })

  const address = baseUrl ? baseUrl.replace(/^https?:\/\//, "") : window.location.host
  const server = (label: string, url: string) => (
    <button key={url || "local"} type="button" onClick={() => { onSwitchServer(url); closeServers() }}
      aria-current={baseUrl === url ? "true" : undefined}
      className={cn(row, "w-full text-left", baseUrl === url && "text-lw-link")}>
      {label}
    </button>
  )

  return (
    // It opens above the tab bar, which stays live: a tab goes to its page
    // and More closes the sheet. Keyboard focus stays inside the sheet. The
    // modal layer holds the backdrop too, so a tap on it closes the sheet.
    // A sheet spans the screen, so it sets aside index.css's margin and
    // height for dialogs on a phone.
    <div ref={containerRef} className="fixed inset-x-0 top-0 bottom-[calc(3.5rem+env(safe-area-inset-bottom))] z-30 md:hidden">
      <div aria-hidden="true" className="absolute inset-0 bg-black/50" onClick={onClose} />
      <div role="dialog" aria-modal="true" tabIndex={-1} aria-label="More" style={{ maxWidth: "none", maxHeight: "85%" }} className="absolute inset-x-0 bottom-0 flex flex-col rounded-t-xl border-t border-lw-line-strong bg-lw-ground font-lw text-lw-text shadow-(--shadow-lw-overlay)">
        <div className="flex items-center justify-between px-4 pb-3 pt-4">
          <h2 className="m-0 text-base font-semibold">More</h2>
          <button type="button" onClick={onClose} aria-label="Close" className="flex size-11 items-center justify-center rounded-full text-lw-text-2 hover:text-lw-text">
            <X size={20} />
          </button>
        </div>
        <div className="flex flex-col gap-5 overflow-y-auto px-4 pb-4">
          <MoreAction label="Attention" count={attentionCount}
            icon={<Bell size={16} aria-hidden="true" className="text-lw-text-2" />}
            onClick={() => { onClose(); openNeedsYou() }} />
          <div className="rounded-xl border border-lw-line bg-lw-surface" onKeyDown={(event) => {
            if (switching && event.key === "Escape") { event.preventDefault(); event.stopPropagation(); closeServers() }
          }}>
            <div className="flex items-center gap-3 px-3.5 py-3">
              <span aria-hidden="true" className={cn("size-2.5 shrink-0 rounded-full", connected ? "bg-lw-live" : "bg-lw-error")} />
              <div className="flex min-w-0 flex-1 flex-col">
                <span className="text-sm font-semibold">{activeServerName}</span>
                <span className="truncate font-lw-mono text-xs text-lw-text-2">{address}</span>
              </div>
              <span className={cn("shrink-0 text-xs", connected ? "text-lw-text-2" : "text-lw-error")}>{connected ? "Synced" : "Offline"}</span>
              {servers.length > 0 && (
                <button ref={serverTrigger} aria-controls={switching ? serverChoicesId : undefined} type="button" onClick={() => setSwitching((value) => !value)} aria-label="Switch server" aria-expanded={switching} className="flex min-h-11 shrink-0 items-center gap-0.5 text-[13px] text-lw-text-2">
                  Switch<ChevronRight size={14} aria-hidden="true" />
                </button>
              )}
            </div>
            {switching && (
              <div ref={serverChoices} id={serverChoicesId} role="group" aria-label="Servers" className="divide-y divide-lw-line border-t border-lw-line">
                {server("Local", "")}
                {servers.map((entry) => server(entry.name, entry.url))}
              </div>
            )}
          </div>
          {palette && (
            <MoreAction label="Search agents"
              icon={<Search size={16} aria-hidden="true" className="text-lw-text-2" />}
              onClick={() => { onClose(); palette.openPalette() }} />
          )}
          <Group label="Queues">
            <SectionRow section={sections.shipping} onClick={onClose} />
            <SectionRow section={sections.plans} />
            <SectionRow section={sections.designs} />
            <SectionRow section={sections.learning} />
          </Group>
          <Group label="Tools">
            <SectionRow section={sections.workflows} />
            <SectionRow section={sections.macros} onClick={onClose} />
            <SectionRow section={sections.knowledge} onClick={onClose} />
            <SectionRow section={sections.reports} />
            <SectionRow section={sections.remote} onClick={onClose} />
            <SectionRow section={sections.audit} />
          </Group>
          <Group label="Settings">
            <Toggle label="Prompt detection" on={promptDetection} onChange={(on) => { setPromptDetection(on); localStorage.setItem(PROMPT_DETECTION_KEY, on ? "true" : "false") }} />
            <Toggle label="Animated agent activity" on={animated} onChange={(on) => { setAnimated(on); setAnimatedAgentActivityEnabled(on) }} />
            <Link to="/settings?pair=qr" className={row}><span>Pair with QR code</span><ChevronRight size={16} aria-hidden="true" className="text-lw-faint" /></Link>
            <Link to="/settings" className={row}><span>All settings</span><ChevronRight size={16} aria-hidden="true" className="text-lw-faint" /></Link>
          </Group>
        </div>
      </div>
    </div>
  )
}
