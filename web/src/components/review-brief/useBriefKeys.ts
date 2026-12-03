import type { ComposerKind } from "./BriefComposer"
import { useWindowKeys } from "./useWindowKeys"
import type { BriefEntry, BriefModel } from "../../lib/briefItems"

// useBriefKeys is the brief's keys: J and K move between the open items,
// A acknowledges the focused one, Q asks about it and F flags it.

type Options = {
  model: BriefModel
  current: string | null
  jump: (itemId: string) => void
  // Whether A, Q and F act: not on a stale brief, nor while one is sent.
  enabled: boolean
  // Q opens the composer only when Legato can send the question.
  canAsk: boolean
  acknowledge: (entry: BriefEntry) => void
  compose: (itemId: string, kind: ComposerKind) => void
}

const composers: Record<string, ComposerKind> = { q: "ask", f: "flag" }

export function useBriefKeys({ model, current, jump, enabled, canAsk, acknowledge, compose }: Options) {
  useWindowKeys((key) => {
    const open = model.open
    const at = open.findIndex((e) => e.item.id === current)
    const k = key.toLowerCase()
    if (k === "j" || k === "k") {
      if (open.length === 0) return false
      const step = k === "j" ? 1 : -1
      jump(open[at < 0 ? 0 : (at + step + open.length) % open.length].item.id)
      return true
    }
    const entry = open[at]
    if (!entry || !enabled) return false
    if (k === "a") {
      acknowledge(entry)
      return true
    }
    const kind = composers[k]
    if (!kind || (kind === "ask" && !canAsk)) return false
    compose(entry.item.id, kind)
    return true
  })
}
