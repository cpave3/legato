import { Fragment, useEffect, useId, useRef, useState } from "react"
import { Link, useLocation } from "react-router-dom"
import { Search, Server } from "lucide-react"
import { cn } from "../lib/utils"
import { useCommandPalette } from "./command-palette/CommandPaletteContext"
import { useServerTint, useServerVersion } from "../hooks/useServerTint"
import { tintColor, tintWash } from "../lib/tints"
import { badgeTone, railOrder, sectionActive, sectionBadge, sectionName, type NavSection } from "../lib/navSections"

// NavIcon draws a section's icon from its path, as the design draws it.
export function NavIcon({ d, size = 18 }: { d: string; size?: number }) {
  return (
    <svg width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth={1.7} strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <path d={d} />
    </svg>
  )
}

function RailLink({ section }: { section: NavSection }) {
  const { pathname, search } = useLocation()
  const active = sectionActive(section, pathname, search)
  const name = sectionName(section)
  return (
    <Link
      to={section.to}
      aria-label={name}
      title={name}
      aria-current={active ? "page" : undefined}
      className={cn(
        "relative flex w-15.5 flex-col items-center gap-1 rounded-lg py-1 no-underline transition-colors",
        active ? "bg-lw-selected text-lw-text" : "text-lw-text-2 hover:bg-lw-raised hover:text-lw-text",
      )}
    >
      <NavIcon d={section.icon} />
      <span className="whitespace-nowrap text-xs font-medium">{section.label}</span>
      {!!section.count && (
        <span aria-hidden="true" className={cn("absolute right-0.5 top-0 h-4.5 min-w-4.5 rounded-lg px-1 text-center font-lw-mono text-xs font-medium leading-4.5 tabular-nums", badgeTone[section.tone ?? "neutral"])}>
          {sectionBadge(section)}
        </span>
      )}
    </Link>
  )
}

interface NavRailProps {
  sections: Record<string, NavSection>
  connected: boolean
  servers: { name: string; url: string }[]
  activeServerName: string
  baseUrl: string
  onSwitchServer: (url: string) => void
  // The tint of the server in use (Settings › Appearance), "" for none.
  tint?: string
}

// connectionTitle is the connection status's tooltip: the state, and the
// version of the server in use when it is known.
function connectionTitle(connected: boolean, version: string): string {
  const state = connected ? "Synced" : "Offline"
  return version ? `${state}\nLegato ${version}` : state
}

// NavRail is the column of sections down the left of a wide screen: each an
// icon over its name, in groups, with what waits in it counted.
export function NavRail({ sections, connected, servers, activeServerName, baseUrl, onSwitchServer, tint }: NavRailProps) {
  const color = tintColor(tint)
  const version = useServerVersion(baseUrl)
  const palette = useCommandPalette()
  // A wash of the server's tint over the rail, which keeps its own colour.
  const tinted = color ? { backgroundImage: `linear-gradient(${tintWash(color, 0.16)}, ${tintWash(color, 0.16)})`, borderRightColor: tintWash(color, 0.45) } : undefined
  return (
    <nav aria-label="Primary" data-tint={color ? tint : undefined} style={tinted}
      className="board-column-scrollbar hidden w-16 shrink-0 flex-col items-center gap-0.5 overflow-y-auto border-r border-lw-line bg-lw-rail pb-3.5 pt-2.5 font-lw md:flex">
      {palette && (
        <button
          type="button"
          onClick={palette.openPalette}
          aria-label="Open command palette (/)"
          title="Command palette (/)"
          className="mb-1 flex h-8 w-14 shrink-0 items-center justify-center gap-1.5 rounded-lg border border-lw-line-strong bg-lw-raised text-xs font-medium text-lw-text shadow-[var(--shadow-lw-control)] transition-colors hover:border-lw-accent hover:bg-lw-selected"
        >
          <Search size={14} aria-hidden="true" />
          <kbd className="rounded-sm border border-lw-line bg-lw-surface px-1 font-lw-mono text-xs leading-4 text-lw-text-2">/</kbd>
        </button>
      )}
      {railOrder.map((key) => (
        <Fragment key={key}>
          {sections[key].separated && <div role="separator" className="my-1.5 h-px w-7 bg-lw-line" />}
          <RailLink section={sections[key]} />
        </Fragment>
      ))}
      <div className="mt-auto flex flex-col items-center gap-2.5">
        <RailLink section={sections.settings} />
        {servers.length > 0 && <ServerSwitcher servers={servers} activeServerName={activeServerName} baseUrl={baseUrl} onSwitch={onSwitchServer} color={color} />}
        {/* The version of the server in use is in the status's tooltip. */}
        <div role="status" aria-label="Connection" title={connectionTitle(connected, version)} className={cn("flex items-center gap-1 text-xs", connected ? "text-lw-text-2" : "text-lw-error")}>
          <span aria-hidden="true" className={cn("size-2 rounded-full", connected ? "bg-lw-live" : "bg-lw-error")} />
          {connected ? "Synced" : "Offline"}
        </div>
      </div>
    </nav>
  )
}

// The servers this page can talk to, when there are more than this one.
function ServerSwitcher({ servers, activeServerName, baseUrl, onSwitch, color }: {
  servers: { name: string; url: string }[]
  activeServerName: string
  baseUrl: string
  onSwitch: (url: string) => void
  // The tint of the server in use.
  color?: string
}) {
  const [open, setOpen] = useState(false)
  const box = useRef<HTMLDivElement>(null)
  const trigger = useRef<HTMLButtonElement>(null)
  const choices = useRef<HTMLDivElement>(null)
  const choicesId = useId()

  useEffect(() => {
    if (!open) return
    const current = choices.current?.querySelector<HTMLButtonElement>('[aria-current="true"]')
    const first = current ?? choices.current?.querySelector("button")
    first?.focus()
    const outside = (event: MouseEvent) => {
      if (box.current && !box.current.contains(event.target as Node)) setOpen(false)
    }
    document.addEventListener("click", outside, true)
    return () => document.removeEventListener("click", outside, true)
  }, [open])

  const close = () => { setOpen(false); trigger.current?.focus() }
  const choose = (url: string) => { onSwitch(url); close() }
  const item = (label: string, url: string) => (
    <ServerItem key={url || "local"} label={label} url={url} current={baseUrl === url} onChoose={choose} />
  )

  return (
    <div ref={box} className="relative" onBlur={(event) => {
      if (!event.currentTarget.contains(event.relatedTarget as Node)) setOpen(false)
    }} onKeyDown={(event) => {
      if (open && event.key === "Escape") { event.preventDefault(); event.stopPropagation(); close() }
    }}>
      <button
        type="button"
        onClick={() => setOpen((value) => !value)}
        ref={trigger}
        aria-expanded={open}
        aria-controls={open ? choicesId : undefined}
        aria-label={`Server: ${activeServerName}`}
        title={`Server: ${activeServerName}`}
        className={cn("flex size-9 items-center justify-center rounded-lg hover:bg-lw-raised", baseUrl ? "text-lw-link" : "text-lw-text-2 hover:text-lw-text")}
        style={color ? { color } : undefined}
      >
        <Server size={16} />
      </button>
      {open && (
        <div ref={choices} id={choicesId} role="group" aria-label="Servers" className="absolute bottom-0 left-full z-50 ml-2 min-w-[180px] rounded-md border border-lw-line-strong bg-lw-surface py-1 shadow-(--shadow-lw-overlay)">
          {item("Local", "")}
          {servers.map((server) => item(server.name, server.url))}
        </div>
      )}
    </div>
  )
}

// One server in the switcher, with its tint as a dot when it has one.
function ServerItem({ label, url, current, onChoose }: { label: string; url: string; current: boolean; onChoose: (url: string) => void }) {
  const tint = useServerTint(url)
  const color = tintColor(tint)
  return (
    <button type="button" aria-current={current ? "true" : undefined} onClick={() => onChoose(url)}
      className={cn("flex w-full items-center gap-2 px-3 py-1.5 text-left text-xs", current ? "bg-lw-selected text-lw-link" : "text-lw-text hover:bg-lw-raised")}>
      <span className="truncate">{label}</span>
      {color && <span title={tint} className="ml-auto size-2 shrink-0 rounded-full" style={{ backgroundColor: color }} />}
    </button>
  )
}
