import { Dialog, DialogPanel, DialogHeader, DialogTitle, DialogBody, DialogFooter, DialogClose } from "../ui/Dialog"
import { useEffect } from "react"
import { KeyHints } from "./KeyHints"
import { providerItem, providerLabel } from "../../lib/providers"

interface OpenURLPickerProps {
  open: boolean
  providerURL: string
  // The task's provider ("jira", "burnlite", ...), which names its link.
  provider?: string
  prURL: string
  onSelect: (url: string) => void
  onClose: () => void
}

export function OpenURLPicker({ open, providerURL, provider = "", prURL, onSelect, onClose }: OpenURLPickerProps) {
  useEffect(() => {
    if (!open) return
    const handler = (e: KeyboardEvent) => {
      if (e.key === "j" && providerURL) {
        e.preventDefault()
        onSelect(providerURL)
      } else if (e.key === "g" && prURL) {
        e.preventDefault()
        onSelect(prURL)

      }
    }
    window.addEventListener("keydown", handler)
    return () => window.removeEventListener("keydown", handler)
  }, [open, providerURL, prURL, onSelect, onClose])

  if (!open) return null

  return (
    <Dialog open={open} onClose={onClose}>
      <DialogPanel className="max-w-sm">
        <DialogHeader>
          <DialogTitle>Open link</DialogTitle>
          <DialogClose aria-label="Close" />
        </DialogHeader>
        <DialogBody className="px-5 py-4 space-y-2">
          {providerURL && (
            <button
              onClick={() => onSelect(providerURL)}
              className="min-h-11 w-full rounded-md border border-lw-line-strong px-3 py-2 text-left text-sm text-lw-text transition-colors hover:bg-lw-raised"
            >
              <kbd className="mr-2 rounded-sm bg-lw-raised px-1.5 py-0.5 font-lw-mono text-xs text-lw-text">j</kbd>
              {provider ? `${providerLabel(provider)} ${providerItem(provider)}` : "Provider URL"}
              <div className="mt-1 truncate text-xs text-lw-text-2">{providerURL}</div>
            </button>
          )}
          {prURL && (
            <button
              onClick={() => onSelect(prURL)}
              className="min-h-11 w-full rounded-md border border-lw-line-strong px-3 py-2 text-left text-sm text-lw-text transition-colors hover:bg-lw-raised"
            >
              <kbd className="mr-2 rounded-sm bg-lw-raised px-1.5 py-0.5 font-lw-mono text-xs text-lw-text">g</kbd>
              GitHub PR
              <div className="mt-1 truncate text-xs text-lw-text-2">{prURL}</div>
            </button>
          )}
        </DialogBody>
        <DialogFooter className="justify-start py-2"><KeyHints hints={[["Esc", "close"]]} /></DialogFooter>
      </DialogPanel>
    </Dialog>
  )
}
