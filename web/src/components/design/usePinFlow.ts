import { useCallback, useEffect, useMemo, useState } from "react"
import { addDesignComment, requestDesignHint, type DesignComment, type DesignFrame, type DesignHint, type DesignView } from "../../lib/design"
import type { DesignPin } from "./DesignFrameView"
import type { PendingDraft } from "./DraftBox"

function isPin(comment: DesignComment) {
  return !!comment.frame_id && comment.x !== undefined && comment.y !== undefined
}

/**
 * The pins of a design: numbered in the order they were made, on every
 * revision, so a number means the same pin wherever it is shown; and those
 * a frame shows, which keep pins of earlier revisions, marked (D5). A pin
 * made on a later revision than the shown one is in the list only.
 */
export function useDesignPins(comments: DesignComment[], shownRevision: number, showResolved: boolean) {
  const numbers = useMemo(() => {
    const ordered = comments.filter(isPin).sort((a, b) => a.created_at.localeCompare(b.created_at) || a.id.localeCompare(b.id))
    return new Map(ordered.map((item, index) => [item.id, index + 1]))
  }, [comments])

  const pinsFor = useCallback((frameId: string): DesignPin[] => comments
    .filter(item => isPin(item) && item.frame_id === frameId && item.revision <= shownRevision)
    .filter(item => showResolved || !item.resolved_at)
    .map(item => ({ comment: item, number: numbers.get(item.id) ?? 0, earlier: item.revision < shownRevision })), [comments, numbers, shownRevision, showResolved])

  return { numbers, pinsFor }
}

function hintFields(hint: DesignHint | null) {
  return {
    ...(hint?.selector ? { hint_selector: hint.selector } : {}),
    ...(hint?.text ? { hint_text: hint.text } : {}),
  }
}

// Placing a pin: pin mode, the pin being written (with the frame's hint,
// asked for as it is placed), saving it, and Esc to back out.
export function usePinFlow(baseUrl: string, designId: string, data: DesignView | null, refresh: () => Promise<void>) {
  const [pinMode, setPinMode] = useState(false)
  const [draft, setDraft] = useState<PendingDraft | null>(null)

  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      if (event.key !== "Escape") return
      if (draft) setDraft(null)
      else setPinMode(false)
    }
    window.addEventListener("keydown", onKey)
    return () => window.removeEventListener("keydown", onKey)
  }, [draft])

  const place = useCallback((frame: DesignFrame, x: number, y: number, frameWindow: Window | null) => {
    setDraft({ frameId: frame.id, frame, x, y, hint: requestDesignHint(frameWindow, x, y) })
  }, [])

  const save = useCallback(async (body: string) => {
    if (!draft || !data) return
    const hint = await draft.hint
    await addDesignComment(baseUrl, designId, {
      revision: data.revision.revision,
      frame_id: draft.frameId,
      x: draft.x,
      y: draft.y,
      viewport_w: draft.frame.width,
      viewport_h: draft.frame.height,
      ...hintFields(hint),
      body,
    })
    setDraft(null)
    await refresh()
  }, [baseUrl, data, draft, designId, refresh])

  const togglePinMode = useCallback(() => {
    setPinMode(on => !on)
    setDraft(null)
  }, [])

  return { pinMode, togglePinMode, draft, setDraft, place, save }
}
