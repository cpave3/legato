import { useEffect, useRef, type RefObject } from "react"
import { createPortal } from "react-dom"
import { useMenuLayer } from "./ui/useMenuLayer"
import { AgentToolLogo } from "./agent-tool-mark/AgentToolMark"
import type { MentionAgent } from "../lib/agentMention"

// The native composer's @ picker: the agents eligible for this
// conversation, filtered by what was typed after the @. A portal above
// the message box, like the slash menu, so it sits above a mobile
// keyboard instead of pushing the draft away. Selecting inserts
// @<agent-id> at the caret; it never sends.
// One picker row: the tool's mark, the agent's ID (always shown, so
// duplicate display names stay distinguishable) and its display name,
// with the repo under when one is known.
function MentionOption({ row, index, selected, optionId, onHover, onPick }: {
  row: MentionAgent
  index: number
  selected: boolean
  optionId: string
  onHover: (index: number) => void
  onPick: (row: MentionAgent) => void
}) {
  return (
    <div
      id={optionId}
      role="option"
      aria-selected={selected}
      aria-label={`@${row.id}${row.repo ? `, ${row.repo}` : ""}, ${row.name}`}
      data-index={index}
      data-agent-id={row.id}
      onMouseDown={(e) => e.preventDefault()}
      onClick={() => onPick(row)}
      onMouseEnter={() => onHover(index)}
      className={
        "flex min-h-11 cursor-pointer items-center gap-2.5 rounded-md px-2.5 py-2 transition-colors " +
        (selected ? "bg-lw-selected" : "hover:bg-lw-selected/60")
      }
    >
      <AgentToolLogo kind={row.kind} />
      <span className="min-w-0 flex-1">
        <span className="flex min-w-0 items-baseline gap-2">
          <span className="shrink-0 font-lw-mono text-sm text-lw-text">@{row.id}</span>
          <span className="min-w-0 truncate text-sm text-lw-text-2" title={row.name}>{row.name}</span>
        </span>
        {row.repo && <span className="block truncate font-lw-mono text-xs text-lw-faint">{row.repo}</span>}
      </span>
    </div>
  )
}

export function NativeMentionMenu({
  isReeve, anchorRef, onClose,
  loading, error, onRetry,
  listId, optionId, matches, eligibleCount, active, onHover, onPick,
}: {
  isReeve: boolean
  anchorRef: RefObject<HTMLTextAreaElement | null>
  onClose: () => void
  loading: boolean
  error: string
  onRetry: () => void
  listId: string
  optionId: (index: number) => string
  matches: MentionAgent[]
  eligibleCount: number
  active: number
  onHover: (index: number) => void
  onPick: (row: MentionAgent) => void
}) {
  const listRef = useRef<HTMLDivElement>(null)
  const panelRef = useRef<HTMLDivElement>(null)
  useMenuLayer({ open: true, onClose, containerRef: panelRef, triggerRef: anchorRef, placement: "above", keyboard: false, dismissOnOutside: true })

  // Keep the highlighted row in view as the arrows move it.
  useEffect(() => {
    const row = listRef.current?.querySelector<HTMLElement>(`[data-index="${active}"]`)
    row?.scrollIntoView?.({ block: "nearest" })
  }, [active, matches])

  return createPortal(
    <div ref={panelRef} onKeyDown={(event) => {
      if (event.key === "Escape" && !event.nativeEvent.isComposing) {
        event.preventDefault()
        event.stopPropagation()
        onClose()
      }
    }} className="fixed z-[60] flex w-[min(28rem,calc(100vw-1rem))] flex-col overflow-hidden rounded-[10px] border border-lw-line-strong bg-lw-raised shadow-[var(--shadow-lw-panel)]">
      <div
        ref={listRef}
        id={listId}
        role="listbox"
        aria-label="Agents"
        className="min-h-0 max-h-[min(22rem,45vh)] overflow-y-auto overscroll-contain p-1"
      >
        {loading && <p role="status" className="px-3 py-2 text-sm text-lw-text-2">Loading agents…</p>}
        {error && <div role="alert" className="px-3 py-2 text-sm text-lw-danger">
          <p>Agents unavailable: {error}</p>
          <button type="button" onClick={onRetry} disabled={loading} className="min-h-11 underline disabled:opacity-50">Retry</button>
        </div>}
        {!loading && !error && matches.length === 0 && (
          <div className="px-2.5 py-3 text-sm text-lw-text-2">
            {eligibleCount === 0 ? (isReeve ? "No active agents" : "No agents in this worktree") : "No agents match"}
          </div>
        )}
        {!loading && !error && matches.map((row, i) => (
          <MentionOption
            key={row.id}
            row={row}
            index={i}
            selected={i === active}
            optionId={optionId(i)}
            onHover={onHover}
            onPick={onPick}
          />
        ))}
      </div>
      <div className="flex min-w-0 items-center gap-2 overflow-hidden whitespace-nowrap border-t border-lw-line px-2.5 py-1 text-xs text-lw-text-2 max-sm:hidden">
        <span>↑↓ to move</span>
        <span>·</span>
        <span>Enter to choose</span>
        <span>·</span>
        <span>Esc to close</span>
      </div>
    </div>, document.body
  )
}
