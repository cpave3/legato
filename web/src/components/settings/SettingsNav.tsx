// The Settings page's nav: the sections by group with their state, the
// open section's groups, Show config keys and the server's version.
import type { ReactNode } from "react"
import { Link } from "react-router-dom"
import { ChevronRight, ExternalLink } from "lucide-react"
import { navGroups, settingsSections, slug, type SettingsSection } from "../../lib/settingsCatalog"
import { Toggle } from "./SettingsUI"
import type { SectionState } from "./settingsPageParts"

function StateMark({ state, phone }: { state?: SectionState; phone?: boolean }) {
  if (!state) return null
  if (state.count) return <span className="ml-auto inline-flex h-[18px] min-w-[18px] items-center justify-center rounded-full bg-lw-needs px-1.5 font-lw-mono text-[11px] text-lw-ground" title={`${state.count} changes wait for a restart`} aria-label={`${state.count} changes wait for a restart`}>{state.count}</span>
  if (state.dot) return phone
    ? <span className="ml-auto text-xs text-lw-needs">{state.dot}</span>
    : <span className="ml-auto h-[7px] w-[7px] rounded-full bg-lw-needs" title={state.dot} aria-label={state.dot} role="img" />
  return <span className={`ml-auto text-xs ${state.on ? "text-lw-live" : "text-lw-text-2"}`}>{state.label}</span>
}

// SectionLink is a section in the nav: while searching, with how many
// results it holds instead of its state.
function SectionLink({ section, current, state, phone, onClick, count }: { section: SettingsSection; current: boolean; state?: SectionState; phone?: boolean; onClick: () => void; count?: number }) {
  const className = phone
    ? "flex min-h-12 items-center gap-2 px-4 text-sm text-lw-text"
    : `flex min-h-9 items-center gap-2 rounded-lg px-3 text-sm ${current ? "bg-lw-selected font-medium text-lw-text" : "text-lw-text-2 hover:bg-lw-surface hover:text-lw-text"}`
  const dim = count === 0 ? " opacity-45" : ""
  if (section.href) return <Link to={section.href} className={className + dim}>{section.title}<ExternalLink size={12} aria-hidden className="ml-auto text-lw-faint" /></Link>
  return <Link to={`#${section.id}`} onClick={onClick} aria-current={current ? "page" : undefined} className={className + dim}>
    {section.title}
    {count !== undefined
      ? <span className="ml-auto font-lw-mono text-[11px] text-lw-text-2" aria-label={`${count} matches`}>{count}</span>
      : <StateMark state={state} phone={phone} />}
    {phone && !state && <ChevronRight size={14} aria-hidden className="ml-auto text-lw-faint" />}
  </Link>
}

const groupLinkLooks = {
  // Under the open section in the wide nav.
  rail: {
    nav: "ml-3 mt-0.5 mb-1.5 flex flex-col border-l border-lw-line",
    link: (open: boolean) => `px-3 py-1 text-[13px] ${open ? "-ml-px border-l-2 border-lw-accent text-lw-text" : "text-lw-text-2 hover:text-lw-text"}`,
  },
  // A row under Back on a phone.
  chips: {
    nav: "-mx-4 flex gap-2 overflow-x-auto px-4",
    link: () => "shrink-0 rounded-full border border-lw-line px-3 py-1 text-xs text-lw-text-2",
  },
}

// GroupLinks are the links to the open section's groups.
export function GroupLinks({ section, groups, open, look }: { section: SettingsSection; groups: string[]; open?: string; look: keyof typeof groupLinkLooks }) {
  if (groups.length === 0) return null
  const { nav, link } = groupLinkLooks[look]
  return <nav aria-label={`${section.title} groups`} className={nav}>
    {groups.map((g) => <Link key={g} to={`#${section.id}/${slug(g)}`} className={link(open === g)} aria-current={open === g ? "location" : undefined}>{g}</Link>)}
  </nav>
}

export function SettingsNav({ hidden, wide, currentId, states, counts, onSectionClick, openGroupLinks, showKeys, onShowKeys, version }: {
  hidden: boolean
  wide: boolean
  currentId: string
  states: Record<string, SectionState>
  // How many results each section holds, while searching; no section is
  // marked current then, though its group links stay.
  counts?: Record<string, number>
  onSectionClick: () => void
  // Drawn under the open section on a wide screen.
  openGroupLinks: ReactNode
  showKeys: boolean
  onShowKeys: () => void
  version?: string
}) {
  return <aside className={hidden ? "hidden lg:block" : ""}>
    <nav aria-label="Settings sections" className={wide ? "flex flex-col gap-px" : "flex flex-col gap-4"}>
      {navGroups.map((nav) => <div key={nav} role="group" aria-label={nav}>
        <p className="px-3 pb-1.5 pt-3 font-lw-mono text-[10.5px] uppercase tracking-wider text-lw-text-2">{nav}</p>
        <div className={wide ? "flex flex-col gap-px" : "divide-y divide-lw-line overflow-hidden rounded-xl border border-lw-line bg-lw-surface"}>
          {settingsSections.filter((s) => s.nav === nav).map((section) => <div key={section.id}>
            <SectionLink section={section} current={!counts && currentId === section.id} state={states[section.id]} phone={!wide} onClick={onSectionClick} count={counts ? counts[section.id] ?? 0 : undefined} />
            {wide && currentId === section.id && openGroupLinks}
          </div>)}
        </div>
      </div>)}
    </nav>
    <div className="mt-4 flex flex-col gap-3 border-t border-lw-line px-3 pt-3 text-[12.5px] text-lw-text-2">
      <div className="flex items-center justify-between gap-3">
        <span>Show config keys</span>
        <Toggle label="Show config keys" on={showKeys} onChange={onShowKeys} />
      </div>
      {version && <p data-testid="settings-version" className="font-lw-mono text-xs text-lw-faint">Legato {version}</p>}
    </div>
  </aside>
}
