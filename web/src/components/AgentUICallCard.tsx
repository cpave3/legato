import { useState } from "react"
import { Clapperboard, Maximize2, Mic, PanelRight } from "lucide-react"
import { useAgentUIItem } from "../hooks/useAgentUI"
import { useProposeMessage } from "../hooks/useProposeMessage"
import type { LegatoUICall, LegatoUITool } from "../lib/agentUi"
import { AgentUIItemView } from "./AgentUIItemView"

interface AgentUICallCardProps {
  // A tool call that asked Legato to show something (see legatoUICall).
  call: LegatoUICall
  agentId: string
  // Open an item in the side panel.
  onOpen?: (itemId: string, revision: number) => void
}

const preparing: Partial<Record<LegatoUITool, string>> = {
  show_video: "Preparing a video…",
  show_studio: "Opening a studio…",
  show_artifact: "Preparing an artifact…",
}

// AgentUICallCard is what the conversation draws in place of a tool row when
// an agent showed something: the card itself, or a line that opens an
// artifact. A call that failed is not drawn here; its error belongs in the
// ordinary tool row.
export function AgentUICallCard({ call, agentId, onOpen }: AgentUICallCardProps) {
  if (call.state === "pending") {
    return (
      <div role="status" className="mx-4 my-1.5 flex items-center gap-2 rounded-lg border border-lw-line bg-lw-surface px-3 py-2 text-xs text-lw-text-2">
        {preparing[call.tool] ?? "Preparing a card…"}
      </div>
    )
  }
  if (call.state !== "shown" || !call.itemId) return null
  const revision = call.revision ?? 0
  if (call.tool === "show_artifact" || call.tool === "show_video" || call.tool === "show_studio") {
    const video = call.tool === "show_video"
    const studio = call.tool === "show_studio"
    const kind = video ? "Video" : studio ? "Studio" : "Artifact"
    return (
      <div className="mx-4 my-1.5">
        <button
          type="button"
          onClick={() => onOpen?.(call.itemId!, revision)}
          className="flex min-h-11 w-full max-w-md items-center gap-2 rounded-lg border border-lw-line-strong bg-lw-surface px-3 py-2 text-left text-sm text-lw-text transition-colors hover:bg-lw-raised"
        >
          {video ? <Clapperboard size={16} className="shrink-0 text-lw-text-2" /> : studio ? <Mic size={16} className="shrink-0 text-lw-text-2" /> : <PanelRight size={16} className="shrink-0 text-lw-text-2" />}
          <span className="min-w-0 flex-1">
            <span className="block truncate font-medium">{call.title || kind}</span>
            <span className="block text-xs text-lw-text-2">{studio ? "Studio · record in the side panel" : `${kind} · revision ${revision} · open in side panel`}</span>
          </span>
        </button>
      </div>
    )
  }
  return <ShownCard call={call} itemId={call.itemId} revision={revision} agentId={agentId} onOpen={onOpen} />
}

function ShownCard({ call, itemId, revision, agentId, onOpen }: { call: LegatoUICall; itemId: string; revision: number; agentId: string; onOpen?: AgentUICallCardProps["onOpen"] }) {
  const { item, loading, error } = useAgentUIItem(itemId, revision)
  const proposeMessage = useProposeMessage(agentId)
  const [overflowing, setOverflowing] = useState(false)
  const title = item?.title || call.title

  if (loading) {
    return (
      <div role="status" className="mx-4 my-1.5 h-16 animate-pulse rounded-lg border border-lw-line bg-lw-surface" aria-label="Loading the card" />
    )
  }
  if (error || !item) {
    // The item was evicted or deleted, or this revision was trimmed. The
    // agent gave the same information as text for exactly this case.
    const fallback = call.fallbackText
    return (
      <div className="mx-4 my-1.5 rounded-lg border border-lw-line bg-lw-surface px-3 py-2 text-sm text-lw-text">
        {fallback && <div className="whitespace-pre-wrap break-words">{fallback}</div>}
        <div className="mt-1 text-xs text-lw-text-2">The agent's card is no longer stored{fallback ? "; this is its text version." : "."}</div>
      </div>
    )
  }
  return (
    <div
      role="group"
      aria-label={`Card from the agent${title ? `: ${title}` : ""}`}
      className="mx-4 my-1.5 max-w-2xl overflow-hidden rounded-lg border border-lw-line bg-lw-surface"
    >
      {(title || onOpen) && (
        <div className="flex min-h-9 items-center gap-2 border-b border-lw-line px-3 py-1">
          <span className="min-w-0 flex-1 truncate text-xs font-medium text-lw-text">{title}</span>
          {overflowing && <span className="shrink-0 text-xs text-lw-text-2">scrolls</span>}
          {onOpen && (
            <button
              type="button"
              aria-label="Open in side panel"
              title="Open in side panel"
              onClick={() => onOpen(item.id, revision)}
              className="-mr-1.5 flex h-8 w-8 shrink-0 items-center justify-center rounded text-lw-text-2 transition-colors hover:bg-lw-raised hover:text-lw-text"
            >
              <Maximize2 size={14} />
            </button>
          )}
        </div>
      )}
      <AgentUIItemView item={item} onOverflow={setOverflowing} onProposeMessage={proposeMessage} />
    </div>
  )
}
