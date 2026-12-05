import { Dialog, DialogPanel, DialogHeader, DialogTitle, DialogBody, DialogFooter, DialogClose } from "../ui/Dialog"
import { Button } from "../ui/Button"
import { InlineNotice } from "../ui/InlineNotice"
import { KeyHints } from "./KeyHints"
import { useState, useEffect, useRef } from "react"
import { useServer } from "../../hooks/useServer"
import { detectRepo, prPreview, linkPR } from "../../lib/board"
import type { PRPreviewResponse } from "../../lib/board-types"


interface LinkPRModalProps {
  open: boolean
  taskId: string
  onClose: () => void
  onLinked: () => void
}

export function LinkPRModal({ open, taskId, onClose, onLinked }: LinkPRModalProps) {
  const { baseUrl } = useServer()
  const [phase, setPhase] = useState<"input" | "loading" | "confirm">("input")
  const [repo, setRepo] = useState("")
  const [prNumber, setPrNumber] = useState("")
  const [preview, setPreview] = useState<PRPreviewResponse | null>(null)
  const [error, setError] = useState("")
  const [linking, setLinking] = useState(false)
  const repoRef = useRef<HTMLInputElement>(null)

  useEffect(() => {
    if (!open) return
    setPhase("input")
    setPrNumber("")
    setPreview(null)
    setError("")
    setLinking(false)
    detectRepo(baseUrl)
      .then((d) => setRepo(`${d.owner}/${d.repo}`))
      .catch(() => setRepo(""))
  }, [open, baseUrl])

  const handleFetch = async () => {
    setError("")
    const parts = repo.trim().split("/")
    if (parts.length !== 2 || !parts[0] || !parts[1]) {
      setError("Use owner/repo format")
      return
    }
    const num = Number(prNumber.trim())
    if (!num || num <= 0) {
      setError("Enter a valid PR number")
      return
    }
    setPhase("loading")
    try {
      const p = await prPreview(baseUrl, taskId, parts[0], parts[1], num)
      setPreview(p)
      setPhase("confirm")
    } catch (e) {
      setPhase("input")
      setError(e instanceof Error ? e.message : "Could not fetch the pull request")
    }
  }

  const handleConfirm = async () => {
    if (!preview || linking) return
    const parts = repo.trim().split("/")
    setLinking(true)
    setError("")
    try {
      await linkPR(baseUrl, taskId, { owner: parts[0], repo: parts[1], pr_number: preview.number })
      onLinked()
      onClose()
    } catch (e) {
      setError(e instanceof Error ? e.message : "Link failed")
    } finally {
      setLinking(false)
    }
  }

  if (!open) return null

  return (
    <Dialog open={open} onClose={onClose}>
      <DialogPanel className="max-w-sm">
        <DialogHeader>
          <DialogTitle>Link PR</DialogTitle>
          <DialogClose aria-label="Close" />
        </DialogHeader>
        <DialogBody className="space-y-3">
          {error && <InlineNotice variant="error">{error}</InlineNotice>}
          {(phase === "input" || phase === "loading") && (
            <>
              <div className="space-y-1.5">
                <label htmlFor="link-repo" className="text-xs font-medium text-lw-text-2">Repository</label>
                <input
                  id="link-repo"
                  ref={repoRef}
                  data-autofocus
                  type="text"
                  value={repo}
                  onChange={(e) => setRepo(e.target.value)}
                  placeholder="acme/app"
                  className="min-h-11 w-full rounded-md border border-lw-line-strong bg-lw-ground px-3 text-sm text-lw-text outline-none focus:border-lw-accent focus:ring-1 focus:ring-lw-accent"
                />
              </div>
              <div className="space-y-1.5">
                <label htmlFor="link-pr" className="text-xs font-medium text-lw-text-2">PR #</label>
                <input
                  id="link-pr"
                  type="text"
                  value={prNumber}
                  onChange={(e) => setPrNumber(e.target.value.replace(/\D/g, ""))}
                  inputMode="numeric"
                  placeholder="128"
                  className="min-h-11 w-full rounded-md border border-lw-line-strong bg-lw-ground px-3 text-sm text-lw-text outline-none focus:border-lw-accent focus:ring-1 focus:ring-lw-accent"
                />
              </div>
              {phase === "loading" ? (
                <p role="status" className="m-0 text-sm text-lw-text-2">Fetching the pull request…</p>
              ) : (
                <KeyHints hints={[["Tab", "next field"], ["Enter", "fetch"], ["Esc", "close"]]} />
              )}
            </>
          )}
          {phase === "confirm" && preview && (
            <>
              <div className="text-sm font-semibold text-lw-text">
                #{preview.number}
              </div>
              <div className="text-sm text-lw-text-2">
                State: <span className="text-lw-text">{preview.state}</span>
                {preview.is_draft && " (draft)"}
              </div>
              {preview.comment_count > 0 && (
                <div className="text-sm text-lw-text-2">{preview.comment_count} comments</div>
              )}
              <p className="m-0 text-sm text-lw-text">Link it to card {taskId}?</p>
              <KeyHints hints={[["y", "link"], ["n", "back"]]} />
            </>
          )}
        </DialogBody>
        <DialogFooter>
          {phase === "input" && (
            <>
              <Button variant="outline" size="sm" onClick={onClose}>Cancel</Button>
              <Button size="sm" onClick={handleFetch}>Fetch</Button>
            </>
          )}
          {phase === "confirm" && (
            <>
              <Button variant="outline" size="sm" onClick={() => setPhase("input")}>Back</Button>
              <Button size="sm" disabled={linking} onClick={handleConfirm}>{linking ? "Linking…" : "Link PR"}</Button>
            </>
          )}
        </DialogFooter>
      </DialogPanel>
    </Dialog>
  )
}
