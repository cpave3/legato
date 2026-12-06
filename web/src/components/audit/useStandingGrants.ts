import { useCallback, useEffect, useLayoutEffect, useRef, useState } from "react"
import { endCredentialGrant, listCredentialGrants, type CredentialGrant } from "../../lib/credentials"
import { reasonText } from "../../lib/nativeAgentView"
import { REFRESH_MS } from "./useAuditLog"

// useStandingGrants reads the grants the operator gave, polling, and ends
// one. Grants a rule gives without asking are left out: they would be
// given again at the next use. After a revoke it calls onRevoked, the
// latest one given, so the log reads its revoke row under the filter shown
// by then.
export function useStandingGrants(baseUrl: string, onRevoked: () => void) {
  const [grants, setGrants] = useState<CredentialGrant[] | null>(null)
  const [error, setError] = useState("")
  const [ending, setEnding] = useState("")
  const active = useRef(false)
  const onRevokedRef = useRef(onRevoked)
  useLayoutEffect(() => { onRevokedRef.current = onRevoked }, [onRevoked])
  const request = useRef({ sequence: 0 })

  const load = useCallback(async () => {
    const id = ++request.current.sequence
    setError("")
    try {
      const next = await listCredentialGrants(baseUrl)
      if (id !== request.current.sequence) return
      setGrants(next.filter((g) => g.mode !== "auto"))
      setError("")
    } catch (reason) {
      if (id !== request.current.sequence) return
      setError(`Could not load grants: ${reasonText(reason)}`)
    }
  }, [baseUrl])

  useEffect(() => {
    const pending = request.current
    active.current = true
    void load()
    const timer = window.setInterval(() => void load(), REFRESH_MS)
    return () => { active.current = false; pending.sequence++; window.clearInterval(timer) }
  }, [load])

  const revoke = async (grant: CredentialGrant) => {
    setEnding(grant.id)
    try {
      await endCredentialGrant(baseUrl, grant.id)
      if (!active.current) return
      await load()
      if (active.current) onRevokedRef.current()
    } catch (reason) {
      setError(`Could not revoke the grant: ${reasonText(reason)}`)
    } finally {
      setEnding("")
    }
  }

  return { grants, error, ending, load, revoke }
}
