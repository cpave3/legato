import { useCallback, useEffect, useEffectEvent, useLayoutEffect, useRef, useState } from "react"
import { useLocation, useNavigate } from "react-router-dom"
import { useServer } from "../../hooks/useServer"
import { reasonText } from "../../lib/nativeAgentView"
import { fetchWorkflowFile, type WorkflowFile } from "../../lib/workflowFiles"
import { useConfirm } from "../ui/useConfirm"
import { useEditHistory } from "./useEditHistory"

export type Draft = { text: string; digest: string }

// A draft is the unsaved text kept in this browser, so that leaving the
// page by any way (another section, browser Back, a reload) loses nothing.
// A new workflow's is kept under "new".
const draftKey = (baseUrl: string, mode: "new" | "edit", name: string) => `legato:workflow-draft:${baseUrl}:${mode === "new" ? "new" : name}`

// A new workflow starts on the start page (LEG-514), unless it was sent
// here with what to start from (the Workflows tab's start page does so).
function sentStartOf(mode: "new" | "edit", state: unknown): string | null {
  if (mode !== "new") return null
  return (state as { start?: string } | null)?.start ?? null
}

function readDraft(key: string): Draft | null {
  try {
    const raw = localStorage.getItem(key)
    const draft = raw ? JSON.parse(raw) as Draft : null
    return draft && typeof draft.text === "string" ? draft : null
  // codeeval-ignore lost-errors/error-to-success: storage can throw (a private window, blocked site data) and a draft can be malformed; either way there is no draft to offer
  } catch { return null }
}

export function writeDraft(key: string, draft: Draft | null) {
  try {
    if (draft) localStorage.setItem(key, JSON.stringify(draft))
    else localStorage.removeItem(key)
  // codeeval-ignore lost-errors/empty-handler: storage can throw; the draft is then only not kept
  } catch { /* kept only where storage works */ }
}

// The draft kept under key, unless it is the text the page opens with.
function keptDraft(key: string, opened: string | null): Draft | null {
  const kept = readDraft(key)
  return kept && kept.text !== opened ? kept : null
}

export type WorkflowDocument = ReturnType<typeof useWorkflowDocument>

// useDraftOffer is the draft kept under key, read once and offered back
// until it is restored or thrown away.
function useDraftOffer(key: string) {
  const [draft, setDraft] = useState<Draft | null>(null)
  // Nothing is written to the kept draft until it has been read, so
  // opening the page never removes the draft it is about to offer.
  const [draftRead, setDraftRead] = useState(false)
  // Offers the kept draft, unless it is the text the page opens with.
  const offer = useCallback((opened: string | null) => {
    const kept = keptDraft(key, opened)
    if (kept) setDraft(kept)
    setDraftRead(true)
  }, [key])
  return { draft, draftRead, offer, settle: () => setDraft(null), discard: () => { writeDraft(key, null); setDraft(null) } }
}

// useWorkflowFile reads the file being edited (in edit mode only), and
// keeps the text and digest it was last saved at.
function useWorkflowFile(mode: "new" | "edit", name: string, opened: (yaml: string) => void) {
  const { baseUrl } = useServer()
  const [file, setFile] = useState<WorkflowFile | null>(null)
  const [loadError, setLoadError] = useState("")
  const [saved, setSaved] = useState("")
  const [digest, setDigest] = useState("")
  const [attempt, setAttempt] = useState(0)
  useEffect(() => {
    if (mode !== "edit") return
    let current = true
    setLoadError("")
    fetchWorkflowFile(baseUrl, name).then(loaded => {
      if (!current) return
      setLoadError("")
      setFile(loaded)
      setSaved(loaded.yaml)
      setDigest(loaded.digest)
      opened(loaded.yaml)
    }, reason => { if (current) setLoadError(reasonText(reason)) })
    return () => { current = false }
  }, [baseUrl, mode, name, attempt, opened])
  return { file, loadError, retry: () => setAttempt(n => n + 1), saved, setSaved, digest, setDigest }
}

// useWorkflowDocument is the text being edited and where it came from: a
// new workflow's start (/workflows/new), or a file's text and the version it
// was opened at (/workflows/:name/edit); and the draft kept of it, offered
// back until restored or thrown away.
export function useWorkflowDocument(mode: "new" | "edit", name: string) {
  const { baseUrl } = useServer()
  const location = useLocation()
  const sentStart = sentStartOf(mode, location.state)
  const [startText, setStartText] = useState<string | null>(sentStart)
  const history = useEditHistory(sentStart)
  const key = draftKey(baseUrl, mode, name)
  const drafts = useDraftOffer(key)
  const { reset } = history
  const { offer } = drafts
  // An opened file is the text, and its kept draft is offered if it differs.
  const opened = useCallback((yaml: string) => { reset(yaml); offer(yaml) }, [reset, offer])
  const { file, loadError, retry, saved, setSaved, digest, setDigest } = useWorkflowFile(mode, name, opened)
  // A new workflow's draft is offered against the text it opened with; a
  // start chosen later does not offer it again.
  const offerNew = useEffectEvent(() => offer(startText))
  useEffect(() => { if (mode !== "edit") offerNew() }, [mode, key])

  const text = history.text
  return {
    mode,
    name,
    key,
    history,
    text,
    file,
    // A new workflow can always be edited; a file only when Legato says so.
    editable: mode === "new" || Boolean(file?.editable),
    // The text differs from what it was opened at.
    changed: text !== null && text !== (mode === "new" ? startText : saved),
    loadError,
    retry,
    saved,
    digest,
    draft: drafts.draft,
    draftRead: drafts.draftRead,
    start: (begun: string) => { setStartText(begun); history.reset(begun) },
    // A draft restored on the start page is where the new workflow starts.
    startFromDraft: (kept: Draft) => { history.reset(kept.text); setStartText(null); drafts.settle() },
    // A draft restored in the editor is one change, which Undo takes back,
    // saved over the version it was begun at.
    restoreDraft: (kept: Draft) => {
      history.push(kept.text, "Restore unsaved changes")
      if (kept.digest) setDigest(kept.digest)
      drafts.settle()
    },
    discardDraft: drafts.discard,
    markSaved: (savedText: string, savedDigest: string) => { setDigest(savedDigest); setSaved(savedText) },
    // The file as it is on disk now: reloaded, or only its version adopted
    // so the edits save over it.
    reload: (yaml: string, diskDigest: string) => { history.reset(yaml); setSaved(yaml); setDigest(diskDigest) },
    adopt: (diskDigest: string) => setDigest(diskDigest),
  }
}

// useKeptDraft keeps the unsaved text as a draft, with the digest it was
// begun at, until it is saved or thrown away (an offered draft is not
// overwritten), and asks before the page is left with it. It answers
// forget, for once the text is saved or deleted, and the dialog that asks,
// to render.
export function useKeptDraft(doc: WorkflowDocument, dirty: boolean) {
  const { key, text, digest, draft, draftRead } = doc
  const dirtyRef = useRef(dirty)
  useLayoutEffect(() => { dirtyRef.current = dirty })
  useEffect(() => {
    if (!draftRead || draft || text === null) return
    writeDraft(key, dirty ? { text, digest } : null)
  }, [key, text, digest, dirty, draft, draftRead])
  const dialog = useLeaveGuard(dirtyRef)
  const forget = () => { dirtyRef.current = false; writeDraft(key, null) }
  return { forget, dialog }
}

// A left click, unmodified, on a link to another page of this app, which
// the router would follow without asking: where it goes, else null.
function linkElsewhere(event: MouseEvent): URL | null {
  if (event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey) return null
  const link = (event.target as Element | null)?.closest?.("a[href]") as HTMLAnchorElement | null
  if (!link || link.target === "_blank") return null
  const to = new URL(link.href, window.location.href)
  return to.origin === window.location.origin && to.pathname !== window.location.pathname ? to : null
}

const LEAVE = { title: "Leave without saving?", message: "Your changes are kept in this browser as a draft.", confirmLabel: "Leave" }

// A link to elsewhere in the app asks first, in the app's own dialog: the
// router has no blocker, so the click is held and followed on Leave.
function useLeaveGuard(dirty: React.RefObject<boolean>) {
  const navigate = useNavigate()
  const { confirm, dialog } = useConfirm()
  useEffect(() => {
    const warn = (event: BeforeUnloadEvent) => { if (dirty.current) event.preventDefault() }
    const click = (event: MouseEvent) => {
      const to = dirty.current ? linkElsewhere(event) : null
      if (!to) return
      event.preventDefault()
      event.stopPropagation()
      void confirm(LEAVE).then((leave) => { if (leave) navigate(to.pathname + to.search + to.hash) })
    }
    window.addEventListener("beforeunload", warn)
    document.addEventListener("click", click, true)
    return () => { window.removeEventListener("beforeunload", warn); document.removeEventListener("click", click, true) }
  }, [confirm, dirty, navigate])
  return dialog
}
