import { useCallback, useEffect, useId, useLayoutEffect, useMemo, useRef, useState } from "react"
import { useLocation, useNavigate } from "react-router-dom"
import { Search, X } from "lucide-react"
import { useAgentSelection } from "../../hooks/useAgentSelection"
import { usePaletteAgents } from "../../hooks/usePaletteAgents"
import { useServer } from "../../hooks/useServer"
import type { AgentInfo } from "../../lib/agentWire"
import { createAgentProvider } from "../../lib/commandPalette/agentProvider"
import { tokenizeQuery } from "../../lib/commandPalette/highlight"
import { readRecentAgents, recordRecentAgent } from "../../lib/commandPalette/recentAgents"
import { shouldOpenCommandPalette } from "../../lib/commandPalette/shortcut"
import type { PaletteProvider, PaletteResult } from "../../lib/commandPalette/types"
import { Button } from "../ui/Button"
import { InlineNotice } from "../ui/InlineNotice"
import { hasOpenModalLayer, useModalLayer } from "../ui/useModalLayer"
import { AgentResultRow } from "./AgentResultRow"

interface CommandPaletteProps {
  open: boolean
  onOpen: () => void
  onClose: () => void
  // Additional providers can be passed in for v2+ sources or tests.
  providers?: PaletteProvider[]
}

function Kbd({ children }: { children: string }) {
  return (
    <kbd className="inline-flex min-w-5 items-center justify-center rounded-sm border border-lw-line bg-lw-raised px-1.5 py-0.5 font-lw-mono text-xs leading-4 text-lw-text-2">
      {children}
    </kbd>
  )
}

export function CommandPalette({ open, onOpen, onClose, providers: extraProviders }: CommandPaletteProps) {
  const { baseUrl } = useServer()
  const { setSelectedAgentId } = useAgentSelection()
  const navigate = useNavigate()
  const location = useLocation()
  const [query, setQuery] = useState("")
  const [activeIndex, setActiveIndex] = useState(0)
  const [recentIds, setRecentIds] = useState<string[]>([])
  const containerRef = useRef<HTMLDivElement>(null)
  const inputRef = useRef<HTMLInputElement>(null)
  const listRef = useRef<HTMLDivElement>(null)
  const inputId = useId()
  const listboxId = useId()
  const optionPrefix = useId()

  const { agents, hasData, loading, error, refetch } = usePaletteAgents(open)

  // Reset search state and refresh recents each time the palette opens.
  useEffect(() => {
    if (!open) return
    setQuery("")
    setActiveIndex(0)
    setRecentIds(readRecentAgents(baseUrl))
  }, [open, baseUrl])

  // Global "/" (and secondary Cmd/Ctrl+K) listener installed in a layout
  // effect so opening is ready in the same commit as the route mounts.
  useLayoutEffect(() => {
    if (open) return
    const onKeyDown = (event: KeyboardEvent) => {
      const modalOpen = hasOpenModalLayer() || document.querySelector('[role="dialog"]') !== null
      if (!shouldOpenCommandPalette(event, modalOpen)) return
      event.preventDefault()
      onOpen()
    }
    window.addEventListener("keydown", onKeyDown)
    return () => window.removeEventListener("keydown", onKeyDown)
  }, [open, onOpen])

  useModalLayer({ open, onClose, containerRef })

  const openAgent = useCallback((agent: AgentInfo) => {
    recordRecentAgent(baseUrl, agent.task_id)
    onClose()
    const params = new URLSearchParams(location.search)
    const onAgentsList = location.pathname === "/agents" && !params.get("view")
    if (onAgentsList) {
      setSelectedAgentId(agent.task_id)
      return
    }
    navigate(`/agents?task=${encodeURIComponent(agent.task_id)}`)
  }, [baseUrl, location.pathname, location.search, navigate, onClose, setSelectedAgentId])

  const providers = useMemo<PaletteProvider[]>(() => {
    const agentProvider = createAgentProvider({ onOpen: openAgent })
    return extraProviders ? [agentProvider, ...extraProviders] : [agentProvider]
  }, [openAgent, extraProviders])

  const tokens = useMemo(() => tokenizeQuery(query), [query])

  const sections = useMemo(() => {
    const ctx = { agents, recentIds, baseUrl }
    return providers.flatMap((provider) => provider.search(query, ctx))
  }, [providers, query, agents, recentIds, baseUrl])

  const flatItems = useMemo<PaletteResult[]>(() => sections.flatMap((section) => section.items), [sections])

  const clampedIndex = flatItems.length === 0 ? 0 : Math.min(activeIndex, flatItems.length - 1)
  const activeItem = flatItems[clampedIndex]
  const activeOptionId = activeItem ? `${optionPrefix}-${clampedIndex}` : undefined

  // Scroll the highlighted option into view when moving with the keyboard.
  useEffect(() => {
    if (!open || !activeOptionId) return
    const el = document.getElementById(activeOptionId)
    if (el && typeof el.scrollIntoView === "function") el.scrollIntoView({ block: "nearest" })
  }, [open, activeOptionId])

  // Keyboard navigation in a layout effect so Enter acts on visible results in
  // the same commit they render (matching SearchModal's readiness contract).
  useLayoutEffect(() => {
    if (!open) return
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.defaultPrevented) return
      if (event.key === "ArrowDown" || (event.ctrlKey && event.key === "n")) {
        if (flatItems.length === 0) return
        event.preventDefault()
        setActiveIndex((current) => (current + 1) % flatItems.length)
      } else if (event.key === "ArrowUp" || (event.ctrlKey && event.key === "p")) {
        if (flatItems.length === 0) return
        event.preventDefault()
        setActiveIndex((current) => (current - 1 + flatItems.length) % flatItems.length)
      } else if (event.key === "Enter") {
        const chosen = flatItems[clampedIndex]
        if (!chosen) return
        event.preventDefault()
        chosen.primaryAction.run()
      }
    }
    window.addEventListener("keydown", onKeyDown)
    return () => window.removeEventListener("keydown", onKeyDown)
  }, [open, flatItems, clampedIndex])

  if (!open) return null

  const clearQuery = () => {
    setQuery("")
    setActiveIndex(0)
    inputRef.current?.focus()
  }

  const trimmed = query.trim()
  const statusAnnouncement = loading
    ? "Loading agents"
    : error && !hasData
      ? `Could not load agents: ${error}`
      : flatItems.length === 0
        ? trimmed ? `No agents match ${trimmed}` : "No running agents"
        : `${flatItems.length} ${flatItems.length === 1 ? "result" : "results"}${trimmed ? ` for ${trimmed}` : ""}`

  let runningOffset = 0

  return (
    <div
      ref={containerRef}
      data-testid="command-palette-backdrop"
      className="fixed inset-0 z-50 flex items-stretch justify-center bg-lw-ground md:items-start md:bg-black/60 md:px-4 md:pt-[11vh] md:pb-6"
      onMouseDown={(event) => {
        if (event.target === event.currentTarget) onClose()
      }}
    >
      <div
        role="dialog"
        aria-modal="true"
        aria-label="Command palette"
        className="flex h-full w-full flex-col overflow-hidden bg-lw-ground font-lw text-lw-text max-md:!max-h-none max-md:!max-w-none md:h-auto md:max-h-[min(560px,calc(100dvh-14vh))] md:max-w-[660px] md:rounded-xl md:border md:border-lw-line-strong md:bg-lw-surface md:shadow-[var(--shadow-lw-overlay)]"
      >
        <div className="command-palette-search flex shrink-0 items-center gap-2.5 border-b border-lw-line bg-lw-surface px-3 py-2.5 focus-within:shadow-[inset_0_-2px_0_var(--color-lw-accent)] md:px-4 md:py-3">
          <Search size={17} aria-hidden="true" className="shrink-0 text-lw-text-2" />
          <label htmlFor={inputId} className="sr-only">Search agents</label>
          <input
            ref={inputRef}
            id={inputId}
            data-autofocus
            type="text"
            role="combobox"
            aria-expanded={true}
            aria-autocomplete="list"
            aria-controls={listboxId}
            aria-activedescendant={activeOptionId}
            autoComplete="off"
            spellCheck={false}
            value={query}
            onChange={(event) => {
              setQuery(event.target.value)
              setActiveIndex(0)
            }}
            placeholder="Search agents by key, title, tool, repo, branch, stage…"
            className="min-w-0 flex-1 bg-transparent text-base leading-6 text-lw-text outline-none placeholder:text-lw-text-2 md:text-sm"
          />
          {query && (
            <button
              type="button"
              onClick={clearQuery}
              aria-label="Clear search"
              className="flex size-7 shrink-0 items-center justify-center rounded-md text-lw-text-2 transition-colors hover:bg-lw-raised hover:text-lw-text"
            >
              <X size={15} aria-hidden="true" />
            </button>
          )}
          <button
            type="button"
            onClick={onClose}
            className="min-h-9 shrink-0 px-2.5 text-sm font-medium text-lw-link md:hidden"
          >
            Cancel
          </button>
          <span className="hidden md:inline-flex">
            <Kbd>Esc</Kbd>
          </span>
        </div>

        {error && (
          <div className="p-2 pb-0">
            <InlineNotice variant="error" className="items-center">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <span className="text-lw-text">
                  {hasData
                    ? `Could not refresh agents: ${error}. Showing cached list.`
                    : `Could not load agents: ${error}.`}
                </span>
                <Button size="sm" variant="outline" onClick={refetch}>
                  Retry
                </Button>
              </div>
            </InlineNotice>
          </div>
        )}

        <div
          ref={listRef}
          id={listboxId}
          role="listbox"
          aria-label="Search results"
          className="board-column-scrollbar min-h-0 flex-1 overflow-y-auto overscroll-contain p-2"
        >
          {loading && (
            <div className="lw-loading space-y-2 p-2" role="status" aria-label="Loading agents">
              <div className="px-2 text-xs font-medium text-lw-text-2">Loading agents…</div>
              {[0, 1, 2, 3].map((row) => (
                <div key={row} className="space-y-2 rounded-lg px-2.5 py-2">
                  <div className="flex items-center gap-2">
                    <div className="h-3 w-16 animate-pulse rounded bg-lw-raised motion-reduce:animate-none" />
                    <div className="h-3 flex-1 animate-pulse rounded bg-lw-raised motion-reduce:animate-none" />
                    <div className="h-3 w-20 animate-pulse rounded bg-lw-raised motion-reduce:animate-none" />
                  </div>
                  <div className="flex items-center gap-2.5">
                    <div className="h-2.5 w-28 animate-pulse rounded bg-lw-raised motion-reduce:animate-none" />
                    <div className="h-2.5 w-20 animate-pulse rounded bg-lw-raised motion-reduce:animate-none" />
                  </div>
                </div>
              ))}
            </div>
          )}

          {!loading && flatItems.length === 0 && !error && (
            <div className="flex flex-col items-center gap-2 px-5 py-8 text-center">
              <Search size={20} aria-hidden="true" className="text-lw-text-2" />
              <p className="m-0 text-sm font-semibold text-lw-text">
                {trimmed ? `No agents match “${trimmed}”` : "No running agents"}
              </p>
              <p className="m-0 max-w-sm text-body-dense text-lw-text-2">
                {trimmed
                  ? "Try a task key, tool name like “grav”, repository, branch, stage, or folder."
                  : "Start an agent from the Agents page or a card on the Board."}
              </p>
              {trimmed && (
                <Button size="sm" variant="secondary" onClick={clearQuery} className="mt-1">
                  Clear search
                </Button>
              )}
            </div>
          )}

          {!loading && sections.map((section) => {
            const startIndex = runningOffset
            runningOffset += section.items.length
            return (
              <div key={section.id} role="group" aria-label={section.label} className="mb-1 last:mb-0">
                <div className="flex items-center justify-between px-2.5 pt-2 pb-1 text-xs font-medium text-lw-text-2 first:pt-1">
                  <span>{section.label}</span>
                  <span className="font-lw-mono tabular-nums">{section.items.length}</span>
                </div>
                {section.items.map((item, idx) => {
                  const flatIdx = startIndex + idx
                  return (
                    <AgentResultRow
                      key={item.id}
                      result={item}
                      optionId={`${optionPrefix}-${flatIdx}`}
                      selected={flatIdx === clampedIndex}
                      tokens={tokens}
                      onHover={() => setActiveIndex(flatIdx)}
                      onSelect={() => item.primaryAction.run()}
                    />
                  )
                })}
              </div>
            )
          })}
        </div>

        <div className="sr-only" role="status" aria-live="polite" aria-atomic="true">
          {statusAnnouncement}
        </div>

        <div className="hidden shrink-0 items-center justify-between gap-3 border-t border-lw-line bg-lw-ground px-3.5 py-2 text-xs text-lw-text-2 md:flex">
          <div className="flex items-center gap-3.5">
            <span className="inline-flex items-center gap-1.5">
              <Kbd>↑</Kbd>
              <Kbd>↓</Kbd>
              <span>Move</span>
            </span>
            <span className="inline-flex items-center gap-1.5">
              <Kbd>↵</Kbd>
              <span>Open</span>
            </span>
            <span className="inline-flex items-center gap-1.5">
              <Kbd>Esc</Kbd>
              <span>Close</span>
            </span>
          </div>
          <span className="font-lw-mono tabular-nums">
            {flatItems.length} {flatItems.length === 1 ? "result" : "results"}
          </span>
        </div>
      </div>
    </div>
  )
}
