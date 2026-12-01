import { useEffect } from "react"
import { useLocation, useSearchParams } from "react-router-dom"
import { showApproval } from "../lib/railState"

// useApprovalLink opens the rail (or the phone's tray) on the approval that
// ?approval=<id> names, then drops it from the address. The layout calls it
// once, so the rail and the tray never both take it. The bare /attention
// leads on to Mission Control with it, where it is taken.
export function useApprovalLink() {
  const [params, setParams] = useSearchParams()
  const leaving = useLocation().pathname === "/attention" && params.get("view") !== "all"
  const wanted = leaving ? null : params.get("approval")
  useEffect(() => {
    if (!wanted) return
    showApproval(wanted)
    const next = new URLSearchParams(params)
    next.delete("approval")
    setParams(next, { replace: true })
  }, [wanted, params, setParams])
}

