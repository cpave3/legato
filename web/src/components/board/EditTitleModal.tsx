import { useEffect, useRef, useState } from "react"

import { Button } from "../ui/Button"
import { Dialog, DialogBody, DialogClose, DialogFooter, DialogHeader, DialogPanel, DialogTitle } from "../ui/Dialog"

interface EditTitleModalProps {
  open: boolean
  currentTitle: string
  onClose: () => void
  onSave: (title: string) => void
  loading?: boolean
}

export function EditTitleModal({ open, currentTitle, onClose, onSave, loading = false }: EditTitleModalProps) {
  const [title, setTitle] = useState(currentTitle)
  const inputRef = useRef<HTMLInputElement>(null)

  useEffect(() => {
    if (!open) return
    setTitle(currentTitle)
    setTimeout(() => inputRef.current?.focus(), 50)
  }, [open, currentTitle])

  const handleSubmit = (event: React.FormEvent) => {
    event.preventDefault()
    if (title.trim()) onSave(title.trim())
  }

  return (
    <Dialog open={open} onClose={onClose} dismissible={!loading}>
      <DialogPanel className="max-w-sm">
        <DialogHeader><DialogTitle>Edit title</DialogTitle><DialogClose disabled={loading} /></DialogHeader>
        <form onSubmit={handleSubmit}>
          <DialogBody className="space-y-3">
            <div className="space-y-1.5">
              <label htmlFor="edit-task-title" className="text-xs font-medium text-lw-text-2">Title</label>
              <input
                id="edit-task-title"
                ref={inputRef}
                type="text"
                value={title}
                onChange={(event) => setTitle(event.target.value)}
                className="min-h-11 w-full rounded-md border border-lw-line-strong bg-lw-ground px-3 text-sm text-lw-text outline-none focus:border-lw-accent focus:ring-1 focus:ring-lw-accent"
              />
            </div>
          </DialogBody>
          <DialogFooter>
            <Button type="button" variant="outline" size="sm" disabled={loading} onClick={onClose}>Cancel</Button>
            <Button type="submit" size="sm" disabled={loading}>{loading ? "Saving…" : "Save"}</Button>
          </DialogFooter>
        </form>
      </DialogPanel>
    </Dialog>
  )
}
