import { useEffect, useRef, useState } from "react"
import type { DesignFrame } from "../../lib/design"
import { DesignFrameView } from "./DesignFrameView"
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

function FrameTabs({ frames, shown, onShow }: { frames: DesignFrame[]; shown: string; onShow: (id: string) => void }) {
  return (
    <div role="tablist" aria-label="Frames" className="flex gap-1 overflow-x-auto px-3 pt-2">
      {frames.map(frame => (
        <button key={frame.id} type="button" role="tab" aria-selected={frame.id === shown} onClick={() => onShow(frame.id)}
          className={`min-h-10 whitespace-nowrap rounded px-3 text-xs ${frame.id === shown ? "bg-lw-accent text-lw-ground" : "bg-lw-raised text-lw-text-2"}`}>
          {frame.name}
        </button>
      ))}
    </div>
  )
}

// The phone canvas: one frame at a time, picked from tabs, scaled to the
// width of the screen. The pin being written goes under the frame, which
// is too small to hold it.
export function DesignPhoneCanvas({ frames, controls, focus, toolbar }: CanvasProps) {
  const [shownId, setShownId] = useState(frames[0]?.id ?? "")
  const { ref, width } = useElementWidth()
  const shown = frames.find(frame => frame.id === shownId) ?? frames[0]

  useEffect(() => {
    if (focus?.comment.frame_id) setShownId(focus.comment.frame_id)
  }, [focus])

  if (!shown) return null
  const scale = width > 0 ? Math.min(1, width / shown.width) : 1
  const { draft, renderDraft } = controls

  return (
    <section role="region" aria-label="Design canvas" className="flex flex-col">
      <div className="flex flex-wrap items-center gap-2 border-b border-lw-line px-3 py-2">{toolbar}</div>
      <FrameTabs frames={frames} shown={shown.id} onShow={setShownId} />
      <div ref={ref} className="m-3">
        <div className="relative overflow-hidden" style={{ height: shown.height * scale }}>
          <div className="absolute left-0 top-0 origin-top-left" style={{ transform: `scale(${scale})` }}>
            <DesignFrameView key={shown.id} frame={shown} scale={scale} interactive controls={{ ...controls, renderDraft: () => null }} />
          </div>
        </div>
        {draft?.frameId === shown.id && <div className="mt-3">{renderDraft()}</div>}
      </div>
    </section>
  )
}
