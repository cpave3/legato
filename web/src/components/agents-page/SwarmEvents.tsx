import { SwarmEventLog } from "../SwarmEventLog"

// The events of the swarm in view: a column of their own, folded away at the
// bottom of a phone.
export function SwarmEvents({ parentId, mobile }: { parentId: string; mobile: boolean }) {
  if (!mobile) {
    return (
      <div className="hidden w-64 flex-col border-l border-lw-line md:flex">
        <SwarmEventLog parentId={parentId} />
      </div>
    )
  }
  return (
    <details className="fixed inset-x-2 bottom-2 z-30 max-h-[45vh] overflow-y-auto rounded-lg border border-lw-line-strong bg-lw-ground shadow-2xl">
      <summary className="cursor-pointer px-3 py-2 text-xs font-medium text-[var(--theme-text,#c9c8d0)]">Swarm events</summary>
      <div className="max-h-[38vh] overflow-y-auto border-t border-lw-line">
        <SwarmEventLog parentId={parentId} />
      </div>
    </details>
  )
}
