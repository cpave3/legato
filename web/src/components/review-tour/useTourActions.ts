import { useState } from "react"
import { useNavigate } from "react-router-dom"
import { reasonText } from "../../lib/nativeAgentView"
import type { TourNotice } from "./tourParts"

// TourActions is how the parts of a review tour's page call the server: one
// call at a time, its failure or notice shown once above the page.
export type TourActions = ReturnType<typeof useTourActions>

export function useTourActions(baseUrl: string, tourId: string, refresh: () => Promise<void>) {
  const navigate = useNavigate()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [notice, setNotice] = useState<TourNotice | null>(null)

  function start() {
    setBusy(true)
    setError(null)
    setNotice(null)
  }

  // run makes a call that changes the tour, then reads the tour again.
  async function run(call: () => Promise<TourNotice | void>) {
    start()
    try {
      const said = await call()
      if (said) setNotice(said)
      await refresh()
    } catch (cause) {
      setError(reasonText(cause))
    } finally {
      setBusy(false)
    }
  }

  // leave makes a call that ends the tour's page, then goes back to the
  // queue; a failure stays on the page.
  async function leave(call: () => Promise<void>, onFailed?: () => void) {
    start()
    try {
      await call()
      navigate("/review")
    } catch (cause) {
      setError(reasonText(cause))
      onFailed?.()
      setBusy(false)
    }
  }

  return { baseUrl, tourId, busy, error, setError, notice, run, leave }
}
