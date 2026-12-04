import { useCallback, useEffect, useRef, useState } from "react"
import { verifyAudit, type AuditChain } from "../../lib/audit"
import { listCredentials } from "../../lib/credentials"
import { reasonText } from "../../lib/nativeAgentView"

const FAILED = ["load credentials", "verify audit chain"]

// useAuditMetadata reads what the page shows around the log: the
// credentials to filter by and whether the log's hash chain is intact. Each
// fails on its own, with its own message.
export function useAuditMetadata(baseUrl: string) {
  const [credentials, setCredentials] = useState<string[]>([])
  const [chain, setChain] = useState<AuditChain | null>(null)
  const [errors, setErrors] = useState<string[]>([])
  const request = useRef({ sequence: 0 })

  const load = useCallback(async () => {
    const id = ++request.current.sequence
    const results = await Promise.allSettled([
      listCredentials(baseUrl).then((list) => list.map((c) => c.name)),
      verifyAudit(baseUrl),
    ])
    if (id !== request.current.sequence) return
    const [names, verification] = results
    if (names.status === "fulfilled") setCredentials(names.value)
    setChain(verification.status === "fulfilled" ? verification.value : null)
    setErrors(results.flatMap((result, index) => result.status === "rejected" ? [`Could not ${FAILED[index]}: ${reasonText(result.reason)}`] : []))
  }, [baseUrl])

  useEffect(() => {
    const pending = request.current
    void load()
    return () => { pending.sequence++ }
  }, [load])

  return { credentials, chain, errors, load }
}
