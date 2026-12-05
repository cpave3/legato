import { useEffect, useRef, useState, type KeyboardEvent } from "react"
import type { DesignFrame, DesignHint } from "../../lib/design"
import { Button } from "../ui/Button"
import { fieldClass } from "../document/fields"
import { DesignHintText } from "./DesignComments"
import { useAction } from "../../hooks/useAction"
import type { DesignDraft } from "./DesignFrameView"

/** A pin being placed: where, on which frame, and the frame's hint on its way. */
export type PendingDraft = DesignDraft & { frame: DesignFrame; hint: Promise<DesignHint | null> }

// The hint, once the frame has answered (or not).
function useHint(hint: Promise<DesignHint | null>) {
  const [value, setValue] = useState<DesignHint | null>(null)
  useEffect(() => {
    let live = true
    void hint.then(answer => { if (live) setValue(answer) })
    return () => { live = false }
  }, [hint])
  return value
}

// The box for a pin's comment, at the pin on a desktop and under the frame
// on a phone.
export function DraftBox({ draft, onSave, onCancel }: { draft: PendingDraft; onSave: (body: string) => Promise<void>; onCancel: () => void }) {
  const [body, setBody] = useState("")
  const { busy, error, run } = useAction()
  const hint = useHint(draft.hint)
  const input = useRef<HTMLTextAreaElement>(null)
  useEffect(() => { input.current?.focus({ preventScroll: true }) }, [])

  const save = () => { if (body.trim() && !busy) void run(() => onSave(body.trim())) }
  const onKeyDown = (event: KeyboardEvent<HTMLTextAreaElement>) => {
    if (event.key === "Escape") onCancel()
    if (event.key === "Enter" && (event.metaKey || event.ctrlKey)) { event.preventDefault(); save() }
  }

  return (
    <div role="dialog" aria-label={`Pin on ${draft.frame.name}`} onPointerDown={event => event.stopPropagation()}
      className="ml-3 w-72 rounded-xl border border-lw-line-strong bg-lw-surface p-3 text-left text-[13px] text-lw-text shadow-[var(--shadow-lw-overlay)]">
      <p className="text-xs text-lw-text-2">Pin on {draft.frame.name}</p>
      {hint && <DesignHintText selector={hint.selector} text={hint.text} />}
      <textarea ref={input} aria-label="Pin comment" value={body} onChange={event => setBody(event.target.value)} onKeyDown={onKeyDown}
        placeholder="What should change here?" className={`mt-2 h-20 ${fieldClass}`} />
      {error && <p role="alert" className="mt-1 text-xs text-lw-error">{error}</p>}
      <div className="mt-2 flex justify-end gap-2">
        <Button variant="ghost" size="sm" disabled={busy} onClick={onCancel}>Cancel</Button>
        <Button size="sm" disabled={busy || !body.trim()} onClick={save} aria-label="Save pin">{busy ? "Saving…" : "Save"}</Button>
      </div>
    </div>
  )
}
