import { useState, useCallback, useRef } from "react"
import { railEdgeStyle, useRailState } from "../lib/railState"
import { ToastContext, type ToastItem } from "../hooks/useToast"
import { InlineNotice } from "./ui/InlineNotice"

function useToastProvider() {
  const [toasts, setToasts] = useState<ToastItem[]>([])
  const timersRef = useRef<Record<string, ReturnType<typeof setTimeout>>>({})

  const removeToast = useCallback((id: string) => {
    setToasts((prev) => prev.filter((t) => t.id !== id))
    if (timersRef.current[id]) {
      clearTimeout(timersRef.current[id])
      delete timersRef.current[id]
    }
  }, [])

  const addToast = useCallback((message: string, variant: ToastItem["variant"]) => {
    const id = `${Date.now()}-${Math.random()}`
    const duration = 4000
    setToasts((prev) => [...prev, { id, message, variant, duration }])
    timersRef.current[id] = setTimeout(() => removeToast(id), duration)
  }, [removeToast])

  return { toasts, addToast, removeToast }
}

export function ToastProvider({ children }: { children: React.ReactNode }) {
  const value = useToastProvider()
  // From md up the toasts sit left of the Attention rail.
  const rail = useRailState()
  return (
    <ToastContext.Provider value={value}>
      {children}
      <div style={railEdgeStyle(rail)} className="fixed bottom-4 right-4 z-50 flex flex-col gap-2 md:right-[var(--lw-rail-offset)]" aria-live="polite" aria-atomic="false">
        {value.toasts.map((toast) => (
          // A toast is a notice on its state's wash: an error is an alert,
          // the rest a status.
          <InlineNotice key={toast.id} variant={toast.variant} className="shadow-(--shadow-lw-overlay)">
            {toast.message}
          </InlineNotice>
        ))}
      </div>
    </ToastContext.Provider>
  )
}
