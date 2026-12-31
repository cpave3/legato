import { Button } from "../ui/Button"
import { InlineNotice } from "../ui/InlineNotice"
import type { ReactNode, RefObject } from "react"

interface SpawnSheetProps {
  // The dialog's accessible name.
  name: string
  formRef: RefObject<HTMLFormElement | null>
  // Starts the agent: on submit, and on ctrl+enter or cmd+enter anywhere.
  onStart: () => void
  // Closes it: a press on the backdrop.
  onClose: () => void
  children: ReactNode
}

// The backdrop and the form: a centered dialog on a wide screen, a sheet
// from the bottom on a phone.
export function SpawnSheet({ name, formRef, onStart, onClose, children }: SpawnSheetProps) {
  return (
    <div
      className="fixed inset-0 z-50 flex items-end justify-center bg-black/60 sm:items-center sm:p-4"
      onMouseDown={(event) => { if (event.target === event.currentTarget) onClose() }}
    >
      <form
        ref={formRef}
        tabIndex={-1}
        role="dialog"
        aria-modal="true"
        aria-label={name}
        onSubmit={(event) => { event.preventDefault(); onStart() }}
        onKeyDown={(event) => {
          if (event.key === "Enter" && (event.metaKey || event.ctrlKey)) { event.preventDefault(); onStart() }
        }}
        // index.css keeps every dialog a margin away from a phone's screen
        // edges; a sheet reaches them, so maxWidth sets that aside.
        style={{ maxWidth: "none" }}
        className="flex max-h-[calc(100dvh-1rem)] w-full flex-col rounded-t-xl border-t border-lw-line-strong bg-lw-surface font-lw text-base outline-none leading-5 text-lw-text shadow-[var(--shadow-lw-overlay)] sm:w-[580px] sm:rounded-xl sm:border sm:text-[13px]"
      >
        {children}
      </form>
    </div>
  )
}

// A failure to show above the fields; nothing when there is none.
export function ErrorNote({ message }: { message: string }) {
  if (!message) return null
  return <InlineNotice variant="error" className="text-[13px] sm:text-xs">{message}</InlineNotice>
}

interface SpawnFooterProps {
  // The button's words, before and while the agent is started, and where
  // it starts ("" when it has no name).
  action: string
  busyLabel: string
  where: string
  // True while the agent is being started or the dialog is not ready.
  busy: boolean
  loading: boolean
  onClose: () => void
}

const spawnKeys = () => /Mac|iPhone|iPad/.test(navigator.platform) ? "⌘↵" : "Ctrl ↵"

// The footer: Cancel and start, on one row at every width. The start
// button flexes to fill the phone row and names where on a phone; on a
// wide screen it keeps its keys. "Save path as preset" lives in Where,
// next to the path it saves.
export function SpawnFooter({ action, busyLabel, where, busy, loading, onClose }: SpawnFooterProps) {
  const named = where ? `${action} in ${where}` : action
  return (
    <div className="flex shrink-0 items-center gap-3 border-t border-lw-line px-4 pb-[max(0.75rem,env(safe-area-inset-bottom))] pt-3 sm:gap-2 sm:px-5 sm:pb-3">
      <Button variant="ghost" size="sm" disabled={loading} onClick={onClose} className="min-h-12 px-3 sm:min-h-9 sm:px-3">
        Cancel
      </Button>
      <span className="hidden flex-1 sm:block" />
      <Button
        type="submit"
        disabled={busy}
        aria-label={named}
        className="min-h-12 flex-1 text-base font-semibold sm:min-h-9 sm:flex-none sm:px-3 sm:text-[13px] sm:font-medium"
      >
        <span className="sm:hidden">{busy ? busyLabel : named}</span>
        <span className="hidden sm:inline">
          {busy ? busyLabel : <>{action} <span className="text-[var(--theme-canvas,#fff)]/75">{spawnKeys()}</span></>}
        </span>
      </Button>
    </div>
  )
}
