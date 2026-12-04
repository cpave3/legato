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

export function MermaidDiagram({ source }: { source: string }) {
  const theme = useSyncExternalStore(subscribeTheme, () => appTheme().id)
  const { containerRef, failure, expanded, setExpanded } = useRenderedDiagram(useCallback(() => {
    const renderID = `mermaid-diagram-${++nextDiagramID}`
    return loadMermaid()
      .then(mermaid => mermaid.render(renderID, source))
      .then(({ svg, bindFunctions }) => ({ svg, bind: bindFunctions }))
    // eslint-disable-next-line react-hooks/exhaustive-deps -- theme: loadMermaid reads the app theme, and a new one redraws the diagram
  }, [source, theme]))
  const failed = failure !== null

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
