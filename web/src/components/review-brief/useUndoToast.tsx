import { useCallback, useEffect, useRef, useState } from "react"

// useUndoToast shows one message at a time at the foot of the page, with
// Undo when the action can be taken back.
export function useUndoToast(duration = 8000) {
  const [toast, setToast] = useState<{ id: number; message: string; undo?: () => void | Promise<void> } | null>(null)
  const timer = useRef<ReturnType<typeof setTimeout> | null>(null)
  const clear = useCallback(() => {
    if (timer.current) clearTimeout(timer.current)
    timer.current = null
    setToast(null)
  }, [])
  const show = useCallback((message: string, undo?: () => void | Promise<void>) => {
    if (timer.current) clearTimeout(timer.current)
    setToast({ id: Date.now(), message, undo })
    timer.current = setTimeout(() => setToast(null), duration)
  }, [duration])
  useEffect(() => () => { if (timer.current) clearTimeout(timer.current) }, [])
  const element = toast ? (
    <div role="status" className="fixed inset-x-3 bottom-20 z-40 mx-auto flex max-w-md items-center gap-3 rounded-lg border border-lw-line bg-lw-surface px-4 py-2.5 text-sm text-lw-text shadow-xl md:bottom-6">
      <span className="min-w-0 flex-1">{toast.message}</span>
      {toast.undo && <button type="button" className="shrink-0 font-medium text-lw-link hover:text-lw-accent-text" onClick={() => { const undo = toast.undo; clear(); void undo?.() }}>Undo</button>}
    </div>
  ) : null
  return { show, clear, element }
}
