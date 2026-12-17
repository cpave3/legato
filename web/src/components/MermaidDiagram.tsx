import { isValidElement, useCallback, useSyncExternalStore, type ReactNode } from "react"

import { appTheme, subscribeTheme } from "../lib/appTheme"
import { mermaidConfig } from "../lib/agentUi"
import { CopyablePre } from "./CopyablePre"
import { InlineNotice } from "./ui/InlineNotice"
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

// MermaidMarkdownPre draws a mermaid code block as a diagram, and any other
// as a code block: with a copy button when copyable.
export function MermaidMarkdownPre({ children, fallbackClassName = "my-3 overflow-x-auto rounded bg-[var(--theme-canvas,rgba(0,0,0,0.4))] p-3", copyable = false }: { children?: ReactNode; fallbackClassName?: string; copyable?: boolean }) {
  const source = mermaidCodeSource(children)
  if (source !== null) return <MermaidDiagram source={source}/>
  return copyable
    ? <CopyablePre className={fallbackClassName}>{children}</CopyablePre>
    : <pre className={fallbackClassName}>{children}</pre>
}

// FAILURE_CHARS bounds the reason shown: Mermaid may quote a whole line of
// the diagram in it.
const FAILURE_CHARS = 240

// failureLine is the first line of why Mermaid could not draw a diagram,
// as a sentence: Mermaid ends a parse error's first line with a colon
// before the context it quotes on the lines after.
function failureLine(cause: unknown) {
  const message = cause instanceof Error ? cause.message : String(cause ?? "")
  let line = message.split("\n", 1)[0].trim()
  if (line.length > FAILURE_CHARS) line = `${line.slice(0, FAILURE_CHARS)}…`
  let end = line.length
  while (end > 0 && (line[end - 1] === ":" || /\s/.test(line[end - 1]))) end--
  line = line.slice(0, end) || "unknown error"
  return /[.!?…]$/.test(line) ? line : `${line}.`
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
      {failed && <InlineNotice variant="error">
        Diagram could not be rendered: {failureLine(failure.cause)}{" "}
        <button type="button" onClick={onActivate} className="underline underline-offset-2">Edit source</button>
      </InlineNotice>}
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
