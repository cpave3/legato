import { Dialog, DialogPanel, DialogHeader, DialogTitle, DialogBody, DialogFooter, DialogClose } from "../ui/Dialog"

import { SectionLabel } from "../ui/SectionLabel"
import { KeyHints } from "./KeyHints"

interface HelpModalProps {
  open: boolean
  onClose: () => void
}

const sections = [
  {
    title: "Navigation",
    items: [
      { key: "h/l", desc: "Move between columns" },
      { key: "j/k", desc: "Move up/down within column" },
      { key: "g/G", desc: "Jump to first/last card" },
      { key: "1-5", desc: "Jump to column by number" },
      { key: "z", desc: "Show or fold empty columns" },
      { key: "/", desc: "Open command palette" },
    ],
  },
  {
    title: "Actions",
    items: [
      { key: "enter", desc: "Open task detail" },
      { key: "s", desc: "Start or go to the task's agent (wide screens)" },
      { key: "m", desc: "Move task" },
      { key: "n", desc: "Create new task" },
      { key: "d", desc: "Delete task" },
      { key: "i", desc: "Import remote ticket" },
      { key: "p", desc: "Link PR" },
      { key: "t", desc: "Edit title (local)" },
      { key: "e", desc: "Edit description (local)" },
      { key: "y", desc: "Copy description" },
      { key: "Y", desc: "Copy full context" },
      { key: "o", desc: "Open URL" },
      { key: "X", desc: "Archive done cards" },
      { key: "A", desc: "Browse archived tasks" },
      { key: "f", desc: "Search all tasks, archived too" },
      { key: "w", desc: "Workspace filter" },
      { key: "esc", desc: "Back / close" },
    ],
  },
  {
    title: "Detail view",
    items: [
      { key: "t", desc: "Edit title" },
      { key: "e", desc: "Edit description" },
      { key: "m", desc: "Move" },
      { key: "D", desc: "Delete" },
      { key: "y", desc: "Copy description" },
      { key: "Y", desc: "Copy full context" },
      { key: "o", desc: "Open URL" },
      { key: "esc", desc: "Close detail" },
    ],
  },
]

export function HelpModal({ open, onClose }: HelpModalProps) {
  if (!open) return null

  return (
    <Dialog open={open} onClose={onClose}>
      <DialogPanel className="max-w-xl">
        <DialogHeader>
          <DialogTitle>Keyboard shortcuts</DialogTitle>
          <DialogClose aria-label="Close" />
        </DialogHeader>
        <DialogBody className="grid grid-cols-1 gap-4 space-y-0 sm:grid-cols-2">
          {sections.map((sec) => (
            <div key={sec.title}>
              <SectionLabel as="h3" className="mb-2">{sec.title}</SectionLabel>
              <div className="space-y-1">
                {sec.items.map((item) => (
                  <div key={item.key} className="flex items-center gap-2 text-xs">
                    <kbd className="min-w-12 rounded-sm bg-lw-raised px-1.5 py-0.5 text-center font-lw-mono text-xs text-lw-text">
                      {item.key}
                    </kbd>
                    <span className="text-lw-text-2">{item.desc}</span>
                  </div>
                ))}
              </div>
            </div>
          ))}
        </DialogBody>
        <DialogFooter className="justify-start py-2"><KeyHints hints={[["?", "close"], ["Esc", "close"]]} /></DialogFooter>
      </DialogPanel>
    </Dialog>
  )
}
