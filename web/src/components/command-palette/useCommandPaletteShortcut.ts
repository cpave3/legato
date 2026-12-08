import { useLayoutEffect } from "react"
import { shouldOpenCommandPalette } from "../../lib/commandPalette/shortcut"
import { hasOpenModalLayer } from "../ui/useModalLayer"

// Global "/" (and secondary Cmd/Ctrl+K) shortcut listener. Kept separate from
// CommandPalette so Layout only mounts the palette (and its query/selection
// hooks) while it is actually open.
export function useCommandPaletteShortcut(open: boolean, onOpen: () => void) {
  useLayoutEffect(() => {
    if (open) return
    const onKeyDown = (event: KeyboardEvent) => {
      const modalOpen = hasOpenModalLayer() || document.querySelector('[role="dialog"]') !== null
      if (!shouldOpenCommandPalette(event, modalOpen)) return
      event.preventDefault()
      onOpen()
    }
    window.addEventListener("keydown", onKeyDown)
    return () => window.removeEventListener("keydown", onKeyDown)
  }, [open, onOpen])
}
