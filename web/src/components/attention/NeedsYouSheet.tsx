import { useRef } from "react"
import { Link } from "react-router-dom"
import { X } from "lucide-react"
import { useModalLayer } from "../ui/useModalLayer"
import { setFocusMode, useFocusMode } from "../../lib/focusMode"
import { counted, railLeavesOut } from "../../lib/needsYou"
import { FocusButton } from "../approvals/ApprovalTray"
import { Stream } from "./Stream"
import { useStream } from "../../hooks/useNeedsYou"
import { Chip } from "../ui/Chip"

// NeedsYouSheet is the Attention rail on a phone: the same list, in a sheet over the page opened from More or Mission Control's bell.
export function NeedsYouSheet({ onClose }: { onClose: () => void }) {
  const { list, approvals, count } = useStream()
  const focusMode = useFocusMode()
  const left = railLeavesOut(list.hidden, list.fyi)
  const containerRef = useRef<HTMLDivElement>(null)
  useModalLayer({ open: true, onClose, containerRef, keepTabBar: true })

  return (
    // It opens above the tab bar, as More does, and leaves the tab bar live.
    // The modal layer holds the backdrop too, so a tap on it closes the sheet.
    <div ref={containerRef} className="fixed inset-x-0 top-0 bottom-[calc(3.5rem+env(safe-area-inset-bottom))] z-30 md:hidden">
      <div aria-hidden="true" className="absolute inset-0 bg-black/45" onClick={onClose} />
      <div role="dialog" aria-modal="true" tabIndex={-1} aria-label="Attention" style={{ maxWidth: "none", maxHeight: "85%" }}
        className="absolute inset-x-0 bottom-0 flex flex-col rounded-t-xl border-t border-lw-line-strong/40 bg-lw-rail font-lw text-lw-text shadow-(--shadow-lw-overlay)">
        <div className="flex justify-center pt-2"><span aria-hidden="true" className="h-1 w-10 rounded-full bg-lw-line" /></div>
        <div className="flex items-center gap-2 px-4 pb-3 pt-2.5">
          <h2 className="m-0 text-base font-semibold">Attention</h2>
          {count > 0 && <span aria-label={counted(count)} className="inline-flex"><Chip tone="needs" className="tabular-nums">{count}</Chip></span>}
          <span className="flex-1" />
          {focusMode && !approvals.asking && (
            <>
              <Chip className="bg-lw-accent-soft px-2 text-lw-accent-text">Focus is on</Chip>
              <button type="button" onClick={() => setFocusMode(false)} className="min-h-11 rounded-lg px-2 text-sm text-lw-text-2 hover:bg-lw-raised">Leave focus</button>
            </>
          )}
          {approvals.asking && <FocusButton />}
          <button type="button" onClick={onClose} aria-label="Close" className="flex size-11 items-center justify-center rounded-full text-lw-text-2 hover:text-lw-text"><X size={20} /></button>
        </div>
        {list.error && <p role="alert" className="mx-4 mb-2 text-xs text-lw-error">{list.error}</p>}
        <Stream list={list} approvals={approvals} />
        <div className="flex flex-wrap gap-x-3 border-t border-lw-line px-4 py-3 text-xs text-lw-text-2">
          {left && <span>{left}</span>}
          <Link to="/attention?view=all" onClick={onClose} className="text-lw-link hover:underline">All in Attention</Link>
        </div>
      </div>
    </div>
  )
}
