import { useEffect, useRef, useState } from "react"
import { Button } from "../ui/Button"
import { Dialog, DialogBody, DialogClose, DialogFooter, DialogHeader, DialogPanel, DialogTitle } from "../ui/Dialog"
import { InlineNotice } from "../ui/InlineNotice"
import type { CreatedWorkspace, CreateWorkspaceResult } from "../../lib/board"

// The colour a new workspace gets when none is picked: the server's
// default, so the preview matches what is stored.
export const DEFAULT_WORKSPACE_COLOR = "#6366f1"

interface CreateWorkspaceModalProps {
  open: boolean
  onClose: () => void
  // Creates the workspace; an existing name comes back as
  // already_exists with that workspace, not as an error.
  onCreate: (input: { name: string; color: string }) => Promise<CreateWorkspaceResult>
  // The workspace to show: the one just created, or an existing one the
  // person chose after a duplicate.
  onCreated: (workspace: CreatedWorkspace) => void
}

export function CreateWorkspaceModal({ open, onClose, onCreate, onCreated }: CreateWorkspaceModalProps) {
  const [name, setName] = useState("")
  const [color, setColor] = useState(DEFAULT_WORKSPACE_COLOR)
  const [error, setError] = useState("")
  const [duplicate, setDuplicate] = useState<CreatedWorkspace | null>(null)
  const [submitting, setSubmitting] = useState(false)
  const inputRef = useRef<HTMLInputElement>(null)
  const wasOpenRef = useRef(false)

  useEffect(() => {
    if (!open) {
      wasOpenRef.current = false
      return
    }
    if (wasOpenRef.current) return
    wasOpenRef.current = true
    setName("")
    setColor(DEFAULT_WORKSPACE_COLOR)
    setError("")
    setDuplicate(null)
    setSubmitting(false)
    setTimeout(() => inputRef.current?.focus(), 50)
  }, [open])

  const handleSubmit = async (event: React.FormEvent) => {
    event.preventDefault()
    const trimmed = name.trim()
    if (!trimmed) {
      setError("Enter a name for the workspace.")
      return
    }
    setError("")
    setDuplicate(null)
    setSubmitting(true)
    try {
      const result = await onCreate({ name: trimmed, color })
      if (result.outcome === "already_exists") {
        setDuplicate(result.workspace)
        setError(`A workspace named ${result.workspace.name} already exists.`)
        return
      }
      onCreated(result.workspace)
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not create the workspace.")
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <Dialog open={open} onClose={onClose} dismissible={!submitting}>
      <DialogPanel className="max-w-md">
        <DialogHeader>
          <DialogTitle>New workspace</DialogTitle>
          <DialogClose disabled={submitting} />
        </DialogHeader>
        <form onSubmit={handleSubmit}>
          <DialogBody>
            {error && (
              <InlineNotice variant="error" role="alert" className="mb-4 text-xs">{error}</InlineNotice>
            )}
            <div className="space-y-4">
              <div className="space-y-1.5">
                <label htmlFor="new-workspace-name" className="block text-xs font-medium text-lw-text">
                  Name <span aria-hidden="true" className="text-lw-error">*</span>
                </label>
                <input
                  id="new-workspace-name"
                  ref={inputRef}
                  type="text"
                  value={name}
                  aria-invalid={Boolean(error) && !name.trim()}
                  aria-describedby={error ? "new-workspace-error" : undefined}
                  onChange={(event) => { setName(event.target.value); setDuplicate(null) }}
                  placeholder="Harbour"
                  className="min-h-11 w-full rounded-md border border-lw-line-strong bg-lw-ground px-3 text-sm text-lw-text outline-none placeholder:text-lw-text-2 focus:border-lw-accent focus:ring-1 focus:ring-lw-accent"
                />
                <p id="new-workspace-error" className="sr-only">{error}</p>
              </div>
              <div className="space-y-1.5">
                <label htmlFor="new-workspace-color" className="block text-xs font-medium text-lw-text">Colour <span className="font-normal text-lw-text-2">(optional)</span></label>
                <div className="flex items-center gap-3">
                  <input
                    id="new-workspace-color"
                    type="color"
                    value={color}
                    onChange={(event) => setColor(event.target.value)}
                    className="h-11 w-14 cursor-pointer rounded-md border border-lw-line-strong bg-lw-ground p-1"
                  />
                  <span className="font-lw-mono text-sm text-lw-text-2">{color}</span>
                </div>
              </div>
            </div>
          </DialogBody>
          <DialogFooter>
            {duplicate && (
              <Button type="button" variant="outline" size="sm" disabled={submitting} onClick={() => onCreated(duplicate)}>
                Use existing {duplicate.name}
              </Button>
            )}
            <Button type="button" variant="outline" size="sm" disabled={submitting} onClick={onClose}>Cancel</Button>
            <Button type="submit" size="sm" disabled={submitting}>{submitting ? "Creating…" : "Create workspace"}</Button>
          </DialogFooter>
        </form>
      </DialogPanel>
    </Dialog>
  )
}
