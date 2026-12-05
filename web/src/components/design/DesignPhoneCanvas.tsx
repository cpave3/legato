import { useEffect, useMemo, useRef, useState } from "react"
import type { DesignFrame, DesignSection } from "../../lib/design"
import { DesignFrameView } from "./DesignFrameView"
import { DesignNote } from "./DesignNote"
import { designRows, type DesignRow } from "./layout"
import type { CanvasProps } from "./DesignCanvas"

// The width of an element, kept current.
function useElementWidth() {
  const ref = useRef<HTMLDivElement>(null)
  const [width, setWidth] = useState(0)
  useEffect(() => {
    const el = ref.current
    if (!el) return
    const measure = () => setWidth(Math.floor(el.clientWidth))
    measure()
    if (typeof ResizeObserver === "undefined") return
    const observer = new ResizeObserver(measure)
    observer.observe(el)
    return () => observer.disconnect()
  }, [])
  return { ref, width }
}

function FrameTabs({ label, frames, shown, onShow }: { label: string; frames: DesignFrame[]; shown: string; onShow: (id: string) => void }) {
  return (
    <div role="tablist" aria-label={label} className="flex gap-1 overflow-x-auto">
      {frames.map(frame => (
        <button key={frame.id} type="button" role="tab" aria-selected={frame.id === shown} onClick={() => onShow(frame.id)}
          className={`min-h-10 whitespace-nowrap rounded px-3 text-xs ${frame.id === shown ? "bg-lw-accent text-[var(--theme-canvas,white)]" : "bg-lw-raised text-lw-text-2"}`}>
          {frame.name}
        </button>
      ))}
    </div>
  )
}

// The picker: one row of tabs, or with sections a row for each, under its
// title, and the frames in none last.
function FramePicker({ rows, shown, onShow }: { rows: DesignRow[]; shown: string; onShow: (id: string) => void }) {
  if (rows.length === 1 && !rows[0].section) {
    return <div className="px-3 pt-2"><FrameTabs label="Frames" frames={rows[0].frames} shown={shown} onShow={onShow} /></div>
  }
  return (
    <div className="flex flex-col gap-2 px-3 pt-2">
      {rows.map(row => {
        const title = row.section?.title ?? "Other frames"
        return (
          <div key={row.section?.id ?? ""}>
            <div aria-hidden="true" className="mb-1 text-xs font-medium text-lw-text-2">{title}</div>
            <FrameTabs label={title} frames={row.frames} shown={shown} onShow={onShow} />
          </div>
        )
      })}
    </div>
  )
}

const NO_SECTIONS: DesignSection[] = []

// The phone canvas: one frame at a time, picked from tabs grouped by
// section, scaled to the width of the screen, with its note under it. The
// pin being written goes under the frame, which is too small to hold it.
export function DesignPhoneCanvas({ frames, sections = NO_SECTIONS, controls, focus, toolbar }: CanvasProps) {
  const rows = useMemo(() => designRows(frames, sections), [frames, sections])
  const ordered = rows.flatMap(row => row.frames)
  const [shownId, setShownId] = useState(ordered[0]?.id ?? "")
  const { ref, width } = useElementWidth()
  const shown = ordered.find(frame => frame.id === shownId) ?? ordered[0]

  useEffect(() => {
    if (focus?.comment.frame_id) setShownId(focus.comment.frame_id)
  }, [focus])

  if (!shown) return null
  const scale = width > 0 ? Math.min(1, width / shown.width) : 1
  const { draft, renderDraft } = controls

  return (
    <section role="region" aria-label="Design canvas" className="flex flex-col">
      <div className="flex flex-wrap items-center gap-2 border-b border-lw-line px-3 py-2">{toolbar}</div>
      <FramePicker rows={rows} shown={shown.id} onShow={setShownId} />
      <div ref={ref} className="m-3">
        <div className="relative overflow-hidden" style={{ height: shown.height * scale }}>
          <div className="absolute left-0 top-0 origin-top-left" style={{ transform: `scale(${scale})` }}>
            <DesignFrameView key={shown.id} frame={shown} scale={scale} interactive controls={{ ...controls, renderDraft: () => null }} />
          </div>
        </div>
        {draft?.frameId === shown.id && <div className="mt-3">{renderDraft()}</div>}
        {shown.note && (
          <aside role="note" aria-label={`Note on ${shown.name}`} className="mt-3 rounded-lg border border-lw-line bg-lw-surface p-3 text-lw-text">
            <DesignNote body={shown.note} />
          </aside>
        )}
      </div>
    </section>
  )
}
