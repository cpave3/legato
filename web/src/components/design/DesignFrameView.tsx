import { useEffect, useRef, useState, type KeyboardEvent, type MouseEvent, type ReactNode } from "react"
import { cn } from "../../lib/utils"
import { pinFraction, type DesignComment, type DesignFrame } from "../../lib/design"

// How long a frame may take to load before the canvas says it has not.
export const FRAME_LOAD_TIMEOUT_MS = 15_000

export interface DesignPin { comment: DesignComment; number: number; earlier: boolean }
export interface DesignDraft { frameId: string; x: number; y: number }

/** What every frame of a canvas shares: where frames come from and the pin flow. */
export interface FrameControls {
  origin: string
  pinsFor: (frameId: string) => DesignPin[]
  pinMode: boolean
  draft: DesignDraft | null
  selectedPin: string | null
  onPlace: (frame: DesignFrame, x: number, y: number, frameWindow: Window | null) => void
  onSelectPin: (comment: DesignComment) => void
  renderDraft: () => ReactNode
}

function pinLabel({ comment, number, earlier }: DesignPin) {
  const from = earlier ? ` (from revision ${comment.revision})` : ""
  const resolved = comment.resolved_at ? " (resolved)" : ""
  return `Pin ${number}: ${comment.body}${from}${resolved}`
}

function PinMarker({ pin, unscale, selected, onSelect }: { pin: DesignPin; unscale: string; selected: boolean; onSelect: () => void }) {
  const { comment, number, earlier } = pin
  return (
    <button
      type="button"
      aria-label={pinLabel(pin)}
      data-earlier={earlier ? "true" : undefined}
      title={earlier ? `From revision ${comment.revision}` : undefined}
      onClick={onSelect}
      className={cn(
        "absolute flex size-7 items-center justify-center rounded-full rounded-bl-none border-2 font-lw-mono text-xs font-semibold shadow-md",
        earlier ? "border-dashed border-lw-accent bg-lw-surface text-lw-accent-text opacity-70" : "border-lw-ground bg-lw-accent text-[var(--theme-canvas,white)]",
        comment.resolved_at && "opacity-40",
        selected && "ring-4 ring-lw-accent-ring",
      )}
      style={{ left: `${(comment.x ?? 0) * 100}%`, top: `${(comment.y ?? 0) * 100}%`, transform: `translate(0, -100%) ${unscale}`, transformOrigin: "0 100%" }}
    >
      {number}
    </button>
  )
}

// The layer of Legato's own page over a frame in pin mode: it takes the
// click, so the frame's page is never asked where it was clicked.
function PinLayer({ name, onPlace }: { name: string; onPlace: (x: number, y: number) => void }) {
  function place(event: MouseEvent<HTMLDivElement>) {
    const { x, y } = pinFraction(event.clientX, event.clientY, event.currentTarget.getBoundingClientRect())
    onPlace(x, y)
  }
  function placeByKey(event: KeyboardEvent<HTMLDivElement>) {
    if (event.key !== "Enter" && event.key !== " ") return
    event.preventDefault()
    onPlace(0.5, 0.5)
  }
  return <div role="button" tabIndex={0} aria-label={`Place a pin on ${name}`} onClick={place} onKeyDown={placeByKey} className="absolute inset-0 cursor-crosshair bg-transparent outline-2 outline-lw-accent" />
}

function DraftAnchor({ draft, unscale, children }: { draft: DesignDraft; unscale: string; children: ReactNode }) {
  return (
    <div className="absolute z-10" style={{ left: `${draft.x * 100}%`, top: `${draft.y * 100}%`, transform: unscale, transformOrigin: "0 0" }}>
      <span aria-hidden="true" className="absolute -left-2 -top-2 size-4 rounded-full border-2 border-lw-ground bg-lw-accent" />
      {children}
    </div>
  )
}

// The load of the address a frame shows now. The same frame shows another
// revision's address without being made again, and each change of address
// is a new request: it starts again from loading. A frame whose request is
// refused (its certificate not trusted, its server not answering) never
// fires load, so it is late after FRAME_LOAD_TIMEOUT_MS.
function useFrameLoad(src: string) {
  const [load, setLoad] = useState({ src, loaded: false, late: false })
  if (load.src !== src) setLoad({ src, loaded: false, late: false })
  const current = load.src === src
  const loaded = current && load.loaded
  useEffect(() => {
    if (loaded) return
    const timer = setTimeout(() => setLoad(now => (now.src === src ? { ...now, late: true } : now)), FRAME_LOAD_TIMEOUT_MS)
    return () => clearTimeout(timer)
  }, [loaded, src])
  const onLoad = () => setLoad(now => (now.src === src ? { ...now, loaded: true } : now))
  return { loaded, late: current && load.late, onLoad }
}

function FrameNotLoaded({ src, fontSize }: { src: string; fontSize: number }) {
  return (
    <div role="status" className="absolute inset-0 flex flex-col items-center justify-center gap-2 bg-lw-surface p-6 text-center text-lw-text-2" style={{ fontSize }}>
      <p>This frame hasn't loaded: its server may not be answering, or this window may not trust its certificate.</p>
      <a href={src} target="_blank" rel="noopener noreferrer" className="text-lw-link underline">Open the frame in a new tab</a>
    </div>
  )
}

// One frame of a design: its iframe at its exact size, from the content
// origin and sandboxed to scripts alone (LEG-768 D4), and the pins on it.
export function DesignFrameView({ frame, scale, interactive, controls }: {
  frame: DesignFrame
  // The scale the frame is drawn at, which pins and the draft undo so they
  // stay readable at any zoom.
  scale: number
  // False while the canvas pans: the pointer then passes over the frame.
  interactive: boolean
  controls: FrameControls
}) {
  const iframe = useRef<HTMLIFrameElement>(null)
  const unscale = `scale(${1 / scale})`
  const { origin, pinMode, draft, selectedPin, onPlace, onSelectPin, renderDraft } = controls
  const src = origin + frame.url
  const { loaded, late, onLoad } = useFrameLoad(src)

  return (
    <div className="relative bg-white shadow-lg ring-1 ring-lw-line" style={{ width: frame.width, height: frame.height }} data-frame-id={frame.id}>
      <iframe
        ref={iframe}
        title={`Design frame: ${frame.name}`}
        src={src}
        sandbox="allow-scripts"
        referrerPolicy="no-referrer"
        allow=""
        onLoad={onLoad}
        width={frame.width}
        height={frame.height}
        className="block border-0"
        style={{ width: frame.width, height: frame.height, pointerEvents: interactive ? "auto" : "none" }}
      />
      {!loaded && !late && <div aria-hidden="true" className="pointer-events-none absolute inset-0 flex items-center justify-center bg-lw-surface text-lw-faint" style={{ fontSize: 14 / scale }}>Loading…</div>}
      {!loaded && late && <FrameNotLoaded src={src} fontSize={14 / scale} />}
      {pinMode && <PinLayer name={frame.name} onPlace={(x, y) => onPlace(frame, x, y, iframe.current?.contentWindow ?? null)} />}
      {controls.pinsFor(frame.id).map(pin => (
        <PinMarker key={pin.comment.id} pin={pin} unscale={unscale} selected={selectedPin === pin.comment.id} onSelect={() => onSelectPin(pin.comment)} />
      ))}
      {draft?.frameId === frame.id && <DraftAnchor draft={draft} unscale={unscale}>{renderDraft()}</DraftAnchor>}
    </div>
  )
}
