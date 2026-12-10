import { useLayoutEffect, useRef, useState, type ReactNode } from "react"
import { createPortal } from "react-dom"
import { Link } from "react-router-dom"
import { ExternalLink, Maximize2, X } from "lucide-react"
import type { DesignFrame } from "../../lib/design"
import { designCanvasPath, embeddedFrames, EMBED_MAX_HEIGHT, fitScale, parseDesignEmbed } from "../../lib/designEmbed"
import type { PlanDesign } from "../../lib/plan"
import { FrameNotLoaded } from "../design/DesignFrameView"
import { useFrameLoad } from "../design/useFrameLoad"
import { useModalLayer } from "../ui/useModalLayer"

// The width a frame is fitted to before its column has been measured.
const FALLBACK_WIDTH = 640

function useWidth() {
  const ref = useRef<HTMLDivElement>(null)
  const [width, setWidth] = useState(0)
  useLayoutEffect(() => {
    const element = ref.current
    if (!element) return
    setWidth(element.clientWidth)
    if (typeof ResizeObserver === "undefined") return
    const observer = new ResizeObserver(() => setWidth(element.clientWidth))
    observer.observe(element)
    return () => observer.disconnect()
  }, [])
  return { ref, width }
}

// FrameIframe is a frame of a design from the content origin, sandboxed to
// scripts alone and never on Legato's origin (LEG-768 D4), drawn at its own
// size and scaled.
function FrameIframe({ frame, origin, scale, interactive }: { frame: DesignFrame; origin: string; scale: number; interactive: boolean }) {
  const src = origin + frame.url
  const { loaded, late, onLoad } = useFrameLoad(src)
  return (
    <div className="relative overflow-hidden bg-white" style={{ width: frame.width * scale, height: frame.height * scale }}>
      <iframe
        title={`Design frame: ${frame.name}`}
        src={src}
        sandbox="allow-scripts"
        referrerPolicy="no-referrer"
        allow=""
        onLoad={onLoad}
        width={frame.width}
        height={frame.height}
        className="block origin-top-left border-0"
        style={{ width: frame.width, height: frame.height, transform: `scale(${scale})`, pointerEvents: interactive ? "auto" : "none" }}
      />
      {!loaded && !late && <div aria-hidden="true" className="pointer-events-none absolute inset-0 flex items-center justify-center bg-lw-surface text-sm text-lw-faint">Loading…</div>}
      {!loaded && late && <FrameNotLoaded src={src} fontSize={14} />}
    </div>
  )
}

// LargeFrame is one frame over the whole window, fitted to it and live:
// the operator can use it as the page it is.
function LargeFrame({ frame, origin, canvas, onClose }: { frame: DesignFrame; origin: string; canvas: string; onClose: () => void }) {
  const dialog = useRef<HTMLDivElement>(null)
  useModalLayer({ open: true, onClose, containerRef: dialog })
  const scale = fitScale(frame, Math.max(200, window.innerWidth - 48), Math.max(200, window.innerHeight - 120))
  return createPortal(
    <div ref={dialog} role="dialog" aria-modal="true" aria-label={`${frame.name}, large`} tabIndex={-1}
      className="fixed inset-0 z-[60] flex flex-col bg-lw-ground/95 outline-none" style={{ maxWidth: "none", maxHeight: "none" }}>
      <div className="flex shrink-0 items-center gap-3 border-b border-lw-line bg-lw-surface px-4 py-2 text-sm">
        <span className="min-w-0 flex-1 truncate font-medium text-lw-text">{frame.name}</span>
        <span className="shrink-0 font-lw-mono text-xs tabular-nums text-lw-text-2">{frame.width} × {frame.height}</span>
        <Link to={canvas} className="inline-flex shrink-0 items-center gap-1 text-lw-link underline"><ExternalLink size={14} aria-hidden="true" />Open in Designs</Link>
        <button type="button" aria-label="Close frame" onClick={onClose} className="flex size-11 shrink-0 items-center justify-center rounded-md text-lw-text-2 hover:bg-lw-raised hover:text-lw-text">
          <X size={18} aria-hidden="true" />
        </button>
      </div>
      <div className="flex min-h-0 flex-1 items-center justify-center overflow-auto p-4" onClick={event => { if (event.target === event.currentTarget) onClose() }}>
        <div className="shadow-lg ring-1 ring-lw-line"><FrameIframe frame={frame} origin={origin} scale={scale} interactive /></div>
      </div>
    </div>,
    document.body,
  )
}

function EmbeddedFrame({ frame, origin, width, onOpen }: { frame: DesignFrame; origin: string; width: number; onOpen: () => void }) {
  const scale = fitScale(frame, width || FALLBACK_WIDTH, EMBED_MAX_HEIGHT)
  return (
    <figure className="m-0 min-w-0">
      <div className="relative w-fit rounded-md shadow-sm ring-1 ring-lw-line">
        {/* Inline, the frame is a picture of the screen: the click opens it
            large, where it is live. */}
        <FrameIframe frame={frame} origin={origin} scale={scale} interactive={false} />
        <button type="button" aria-label={`Open frame ${frame.name} large`} onClick={onOpen}
          className="group/frame absolute inset-0 flex cursor-zoom-in items-start justify-end rounded-md p-2 focus:outline-none focus-visible:ring-2 focus-visible:ring-lw-accent-ring">
          <span aria-hidden="true" className="flex size-7 items-center justify-center rounded-md bg-lw-surface text-lw-text-2 opacity-0 shadow ring-1 ring-lw-line transition-opacity group-hover/frame:opacity-100 group-focus-visible/frame:opacity-100"><Maximize2 size={14} /></span>
        </button>
      </div>
      <figcaption className="mt-1 flex items-baseline gap-2 text-xs text-lw-text-2">
        <span className="font-medium text-lw-text">{frame.name}</span>
        <span className="font-lw-mono tabular-nums">{frame.width} × {frame.height}</span>
      </figcaption>
    </figure>
  )
}

// EmbedNote says why a design block draws no frame.
function EmbedNote({ label, children }: { label: string; children: ReactNode }) {
  return <div role="note" aria-label={label} className="my-3 rounded-md border border-dashed border-lw-line p-3 text-sm text-lw-text-2">{children}</div>
}

// EmbedHeader names the design and its pinned revision, links its canvas
// there, and says when the design has a newer revision.
function EmbedHeader({ design, name, canvas }: { design: PlanDesign; name: string; canvas: string }) {
  const newer = (design.latest_revision ?? 0) > (design.revision ?? 0)
  return (
    <>
      <header className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
        <span className="rounded-sm bg-lw-raised px-1.5 py-0.5 text-xs font-medium text-lw-text-2">Design</span>
        <span className="font-medium text-lw-text">{design.title || name}</span>
        <span className="text-sm text-lw-text-2">Revision {design.revision}</span>
        <Link to={canvas} className="ml-auto inline-flex items-center gap-1 text-sm text-lw-link underline"><ExternalLink size={14} aria-hidden="true" />Open in Designs</Link>
      </header>
      {newer && design.design_id && (
        <p role="status" className="text-sm text-lw-text-2">
          This design has a newer revision, {design.latest_revision}.{" "}
          <Link to={designCanvasPath(design.design_id)} className="text-lw-link underline">See revision {design.latest_revision}</Link>
        </p>
      )}
    </>
  )
}

// PlanDesignEmbed draws a plan's `design` block (LEG-1051): the design at
// the revision the plan revision pinned, its named frames live from the
// design content origin, a link to its canvas at that revision, and a word
// when the design has a newer revision.
export function PlanDesignEmbed({ source, designs, origin }: { source: string; designs: PlanDesign[]; origin: string }) {
  const block = parseDesignEmbed(source)
  const { ref, width } = useWidth()
  const [large, setLarge] = useState<DesignFrame | null>(null)
  if (!block) return <pre className="my-3 overflow-x-auto rounded-md bg-lw-raised p-3 font-lw-mono text-sm">{source}</pre>
  const design = designs.find(item => item.name === block.name)
  const label = `Design ${design?.title || block.name}`
  const named = <span className="font-medium text-lw-text">{block.name}</span>
  if (!design?.design_id) return <EmbedNote label={label}>Design {named} is not pinned to this revision of the plan.</EmbedNote>
  if (design.missing) return <EmbedNote label={label}>Design {named} (revision {design.revision}) has been withdrawn, so its frames no longer show.</EmbedNote>
  const canvas = designCanvasPath(design.design_id, design.revision)

  return (
    <section ref={ref} aria-label={label} data-design-embed={block.name} className="my-3 space-y-3 rounded-lg border border-lw-line bg-lw-surface p-3">
      <EmbedHeader design={design} name={block.name} canvas={canvas} />
      {origin
        ? <div className="flex flex-wrap gap-4">
            {embeddedFrames(design, block.frames).map(frame => <EmbeddedFrame key={frame.id} frame={frame} origin={origin} width={width ? width - 24 : 0} onOpen={() => setLarge(frame)} />)}
          </div>
        : <p role="status" className="text-sm text-lw-text-2">The design content origin is not listening, so the frames cannot show here. Open the design to see them.</p>}
      {large && <LargeFrame frame={large} origin={origin} canvas={canvas} onClose={() => setLarge(null)} />}
    </section>
  )
}
