import { Dialog, DialogPanel, DialogHeader, DialogTitle, DialogBody, DialogFooter, DialogClose } from "../ui/Dialog"
import { useEffect, useMemo } from "react"
import { cn } from "../../lib/utils"
import type { Workspace } from "../../lib/board-types"
import { Chip } from "../ui/Chip"
import { SectionLabel } from "../ui/SectionLabel"
import { KeyHints } from "./KeyHints"

interface MoveTaskModalProps {
  open: boolean
  taskId: string
  taskTitle: string
  columns: string[]
  currentColumn: string
  workspaces: Workspace[]
  currentWorkspaceId: number | null
  onClose: () => void
  onMoveColumn: (column: string) => void
  onMoveWorkspace: (workspaceId: number | null) => void
  loading?: boolean
}

function buildShortcuts(columns: string[]): Map<string, string> {
  const shortcuts = new Map<string, string>()
  const used = new Set<string>()
  for (const col of columns) {
    const key = col[0]?.toLowerCase()
    if (key && !used.has(key)) {
      shortcuts.set(key, col)
      used.add(key)
    }
  }
  let num = 1
  for (const col of columns) {
    if (!Array.from(shortcuts.values()).includes(col) && num <= 9) {
      shortcuts.set(String(num), col)
      num++
    }
  }
  return shortcuts
}

export function MoveTaskModal({
  open,
  taskId,
  taskTitle,
  columns,
  currentColumn,
  workspaces,
  currentWorkspaceId,
  onClose,
  onMoveColumn,
  onMoveWorkspace,
  loading = false,
}: MoveTaskModalProps) {
  const shortcuts = useMemo(() => buildShortcuts(columns), [columns])
  const shortcutFor = (col: string): string => {
    for (const [key, value] of shortcuts) {
      if (value === col) return key
    }
    return ""
  }

  useEffect(() => {
    if (!open) return
    const handler = (event: KeyboardEvent) => {
      const target = event.target as HTMLElement | null
      if (target && (target.tagName === "INPUT" || target.tagName === "TEXTAREA")) return
      const column = shortcuts.get(event.key.toLowerCase())
      if (column && column !== currentColumn && !loading) {
        event.preventDefault()
        onMoveColumn(column)
      }
    }
    window.addEventListener("keydown", handler)
    return () => window.removeEventListener("keydown", handler)
  }, [open, shortcuts, currentColumn, onMoveColumn, loading])

  if (!open) return null

  const destinationButton = (label: string, current: boolean, onClick: () => void, shortcut = "") => (
    <div key={label} className="flex items-center gap-2">
      {current ? (
        <Chip className="min-w-6 justify-center">Current</Chip>
      ) : shortcut ? (
        <kbd className="min-w-6 rounded-sm bg-lw-raised px-1.5 py-0.5 text-center font-lw-mono text-xs text-lw-text">{shortcut}</kbd>
      ) : (
        <span className="min-w-6" />
      )}
      <button
        disabled={current || loading}
        onClick={onClick}
        className={cn(
          "min-h-9 flex-1 rounded-md px-2 text-left text-sm transition-colors",
          current ? "cursor-not-allowed text-lw-text-2" : "text-lw-text hover:bg-lw-raised",
        )}
      >
        {label}{current && <span className="sr-only"> current</span>}
      </button>
    </div>
  )

  return (
    <Dialog open={open} onClose={onClose} dismissible={!loading}>
      <DialogPanel className="max-w-sm">
        <DialogHeader>
          <DialogTitle>Move {taskId}</DialogTitle>
          <DialogClose aria-label="Close" disabled={loading} />
        </DialogHeader>
        {taskTitle && <div className="border-b border-lw-line px-5 py-2 text-sm text-lw-text-2">{taskTitle}</div>}
        <DialogBody className="max-h-[70vh] space-y-4 overflow-y-auto px-5 py-3">
          <section className="flex flex-col gap-1">
            <SectionLabel as="h3">Column</SectionLabel>
            {columns.map((column) => destinationButton(column, column === currentColumn, () => onMoveColumn(column), shortcutFor(column)))}
          </section>
          <section className="flex flex-col gap-1">
            <SectionLabel as="h3">Workspace</SectionLabel>
            {destinationButton("Unassigned", currentWorkspaceId === null, () => onMoveWorkspace(null))}
            {workspaces.map((workspace) => destinationButton(workspace.name, workspace.id === currentWorkspaceId, () => onMoveWorkspace(workspace.id)))}
          </section>
        </DialogBody>
        <DialogFooter className="justify-start py-2"><KeyHints hints={[["key", "move to that column"], ["Esc", "close"]]} /></DialogFooter>
      </DialogPanel>
    </Dialog>
  )
}
