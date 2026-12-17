import { isValidElement, useCallback, useSyncExternalStore, type ReactNode } from "react"

import { appTheme, subscribeTheme } from "../lib/appTheme"
import { mermaidConfig } from "../lib/agentUi"
import { useRenderedDiagram } from "./useRenderedDiagram"

let nextDiagramID = 0
let mermaidPromise: Promise<typeof import("mermaid").default> | undefined

let initializedTheme: string | undefined

function loadMermaid() {
  mermaidPromise ??= import("mermaid").then(({ default: mermaid }) => mermaid)
  return mermaidPromise.then(mermaid => {
    const theme = appTheme()
    if (initializedTheme !== theme.id) {
      mermaid.initialize(theme.tokens ? { ...mermaidConfig(), securityLevel: "strict" } : {
        startOnLoad: false,
        theme: "dark",
        securityLevel: "strict",
        suppressErrorRendering: true,
      })
      initializedTheme = theme.id
    }
    return mermaid
  })
}

function mermaidCodeSource(children: ReactNode) {
  if (!isValidElement<{ className?: string; children?: ReactNode }>(children)) return null
  if (!/^language-mermaid(?:\s|$)/i.test(children.props.className ?? "")) return null
  const source = children.props.children
  return typeof source === "string" ? source : null
}

export function MermaidMarkdownPre({ children, fallbackClassName = "my-3 overflow-x-auto rounded bg-[var(--theme-canvas,rgba(0,0,0,0.4))] p-3" }: { children?: ReactNode; fallbackClassName?: string }) {
  const source = mermaidCodeSource(children)
  return source === null
    ? <pre className={fallbackClassName}>{children}</pre>
    : <MermaidDiagram source={source}/>
}

// failureLine is the first line of why Mermaid could not draw a diagram,
// as a sentence: Mermaid ends a parse error's first line with a colon
// before the context it quotes on the lines after.
function failureLine(cause: unknown) {
  const message = cause instanceof Error ? cause.message : String(cause ?? "")
  const line = message.split("\n")[0].trim().replace(/[:\s]+$/, "") || "unknown error"
  return /[.!?]$/.test(line) ? line : `${line}.`
}

/**
 * Draws a Mermaid diagram. A click expands it full screen; with
 * onActivate (a knowledge room's diagram) a click asks to edit its source
 * instead, and a diagram that fails says why, with Edit source.
 */
export function MermaidDiagram({ source, onActivate }: { source: string; onActivate?: () => void }) {
  const theme = useSyncExternalStore(subscribeTheme, () => appTheme().id)
  const { containerRef, failure, expanded, setExpanded } = useRenderedDiagram(useCallback(() => {
    const renderID = `mermaid-diagram-${++nextDiagramID}`
    return loadMermaid()
      .then(mermaid => mermaid.render(renderID, source))
      .then(({ svg, bindFunctions }) => ({ svg, bind: bindFunctions }))
    // eslint-disable-next-line react-hooks/exhaustive-deps -- theme: loadMermaid reads the app theme, and a new one redraws the diagram
  }, [source, theme]))
  const failed = failure !== null

  if (onActivate) {
    return <div className="my-3 min-w-0 max-w-full">
      <button
        type="button"
        aria-label="Edit Mermaid diagram"
        hidden={failed}
        onClick={onActivate}
        className="block w-full max-w-full cursor-text overflow-x-auto rounded bg-[var(--theme-surface,rgba(0,0,0,0.6))] p-3 text-left"
      >
        <div ref={containerRef} role="img" aria-label="Mermaid diagram" className="min-w-max [&_svg]:mx-auto [&_svg]:max-w-none" />
      </button>
      {failed && <div role="alert" className="flex flex-wrap items-center gap-2 rounded border border-lw-danger-line bg-lw-error-soft px-3 py-2 text-sm text-lw-danger">
        <span>Diagram could not be rendered: {failureLine(failure.cause)}</span>
        <button type="button" onClick={onActivate} className="underline underline-offset-2">Edit source</button>
      </div>}
    </div>
  }

  return <div
    role={expanded ? "dialog" : undefined}
    aria-label={expanded ? "Expanded Mermaid diagram" : undefined}
    aria-modal={expanded || undefined}
    className={expanded ? "fixed inset-0 z-50 flex items-center justify-center bg-black/85 p-4 md:p-10" : "my-3 min-w-0 max-w-full"}
  >
    <button
      type="button"
      aria-label={expanded ? "Collapse Mermaid diagram" : "Expand Mermaid diagram"}
      aria-pressed={expanded}
      onClick={() => setExpanded(current => !current)}
      className={`block max-h-full max-w-full cursor-zoom-in overflow-auto rounded bg-[var(--theme-surface,rgba(0,0,0,0.6))] p-3 text-left ${expanded ? "h-full w-full cursor-zoom-out" : "w-full"}`}
    >
      <div ref={containerRef} role="img" aria-label="Mermaid diagram" className={`[&_svg]:mx-auto [&_svg]:max-w-none ${expanded ? "min-h-full min-w-full [&_svg]:h-auto [&_svg]:min-w-full" : "min-w-max"}`} />
    </button>
    {failed && <div role="alert" className="text-sm text-amber-200">
      <p className="mb-2 font-medium">Diagram could not be rendered. Mermaid source:</p>
      <pre className="overflow-x-auto whitespace-pre font-mono text-xs text-zinc-300"><code>{source}</code></pre>
    </div>}
  </div>
}
