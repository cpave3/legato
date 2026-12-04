import { useEffect, useRef, useState } from "react"

/** What a diagram renderer makes: its SVG, and what to bind to it once shown. */
export type RenderedDiagram = { svg: string; bind?: (container: HTMLElement) => void }

/**
 * Draws a diagram into `containerRef` each time `render` changes (wrap it
 * in useCallback over what the drawing depends on): the old drawing, a
 * failure and the expanded view are cleared first, and output that arrives
 * after a newer render or after unmount is dropped. Escape collapses an
 * expanded diagram.
 */
export function useRenderedDiagram(render: () => Promise<RenderedDiagram>) {
  const containerRef = useRef<HTMLDivElement>(null)
  const [failure, setFailure] = useState<{ cause: unknown } | null>(null)
  const [expanded, setExpanded] = useState(false)

  useEffect(() => {
    const container = containerRef.current
    if (!container) return

    let current = true
    container.replaceChildren()
    setFailure(null)
    setExpanded(false)

    void render()
      .then(({ svg, bind }) => {
        if (!current) return
        container.innerHTML = svg
        bind?.(container)
      })
      .catch(cause => {
        if (current) setFailure({ cause })
      })

    return () => {
      current = false
    }
  }, [render])

  useEffect(() => {
    if (!expanded) return
    const collapse = (event: globalThis.KeyboardEvent) => {
      if (event.key === "Escape") setExpanded(false)
    }
    document.addEventListener("keydown", collapse)
    return () => document.removeEventListener("keydown", collapse)
  }, [expanded])

  return { containerRef, failure, expanded, setExpanded }
}
