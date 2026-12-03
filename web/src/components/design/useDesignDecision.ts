import { useState } from "react"
import { useSearchParams } from "react-router-dom"
import { designAction, type DesignAction } from "../../lib/design"

const ACTION_DONE: Record<DesignAction, string> = {
  "reject": "Design rejected",
  "request-changes": "Changes requested: the agent has your comments",
  "approve": "Design approved",
  "reopen": "Design reopened",
}

export type DesignNotice = { message: string; variant: "success" | "warning" | "error" }

// A verdict on the design. It stands even when its agent cannot be told:
// the answer's warning then says so.
export function useDesignDecision(baseUrl: string, designId: string, refresh: () => Promise<void>) {
  const [busy, setBusy] = useState(false)
  const [notice, setNotice] = useState<DesignNotice | null>(null)
  async function decide(action: DesignAction) {
    setBusy(true)
    setNotice(null)
    try {
      const result = await designAction(baseUrl, designId, action)
      setNotice(result.warning ? { message: result.warning, variant: "warning" } : { message: ACTION_DONE[action], variant: "success" })
      await refresh()
    } catch (cause) {
      setNotice({ message: cause instanceof Error ? cause.message : String(cause), variant: "error" })
    } finally {
      setBusy(false)
    }
  }
  return { busy, notice, decide }
}

// ?revision=N shows an earlier revision; the latest needs none.
export function useRevisionParam() {
  const [search, setSearch] = useSearchParams()
  const asked = Number(search.get("revision") ?? 0)
  const revision = Number.isInteger(asked) && asked > 0 ? asked : 0
  const pick = (value: number, latest: number) => {
    const next = new URLSearchParams(search)
    if (value === latest) next.delete("revision")
    else next.set("revision", String(value))
    setSearch(next, { replace: true })
  }
  return { revision, pick }
}
