import { useQuery } from "@tanstack/react-query"
import { useEffect, useRef, useState } from "react"
import { fetchAdapters } from "../../lib/adapters"
import { agentKindLabel } from "../../lib/agentKind"
import { queryKeys } from "../../lib/query"
import { accountsOffered, agentOptionsFor } from "../../lib/spawnAgent"
import type { SessionPolicy } from "../../lib/spawnRequest"

interface AgentChoiceOptions {
  open: boolean
  // Changes whenever the dialog opens afresh; empty while it is closed.
  openKey: string
  baseUrl: string
  // The agent tools that have a saved session for this task.
  resumableAgentKinds: string[]
  // Optional working directory for workspace-aware model capabilities (e.g. Codex trust).
  workingDir?: string
}

// useAgentChoice is the agent tool, its Claude Code account, its launch-scoped
// model choice, and whether to resume the tool's saved session for the task.
export function useAgentChoice({ open, openKey, baseUrl, resumableAgentKinds, workingDir = "" }: AgentChoiceOptions) {
  // Kept from one opening to the next: the person's last choice of tool.
  const [agentKind, setAgentKind] = useState("")
  const [account, setAccount] = useState("")
  const [model, setModel] = useState("")
  const [customModelMode, setCustomModelMode] = useState(false)
  const [sessionPolicy, setSessionPolicy] = useState<SessionPolicy>("resume")
  const trimmedDir = workingDir.trim()
  const adapterQuery = useQuery({
    queryKey: queryKeys.adapters(baseUrl),
    queryFn: () => fetchAdapters(baseUrl),
    enabled: open,
    staleTime: 0,
    retry: false,
  })
  const baseAdapters = adapterQuery.data
  // Workspace-aware model capability refresh (e.g. Codex workspace trust or
  // project .chimera/config.json). Never gates `ready` or breaks base tools.
  const dirModelsQuery = useQuery({
    queryKey: [...queryKeys.adapters(baseUrl), "models", trimmedDir] as const,
    queryFn: () => fetchAdapters(baseUrl, trimmedDir),
    enabled: open && Boolean(baseAdapters?.models) && Boolean(trimmedDir),
    staleTime: 0,
    retry: false,
  })
  const adapters = baseAdapters
    ? (dirModelsQuery.data?.models ? { ...baseAdapters, models: dirModelsQuery.data.models } : baseAdapters)
    : undefined

  useEffect(() => {
    if (!openKey) return
    setSessionPolicy("resume")
    setModel("")
    setCustomModelMode(false)
  }, [openKey])

  // The tool that runs: the one picked, else the default.
  const effectiveAdapter = agentKind || (adapters?.default ?? "")
  const prevEffective = useRef(effectiveAdapter)
  useEffect(() => {
    // Switching to another adapter (directly or via macro) clears any stale model.
    if (prevEffective.current && prevEffective.current !== effectiveAdapter) {
      setModel("")
      setCustomModelMode(false)
    }
    prevEffective.current = effectiveAdapter
  }, [effectiveAdapter])

  const modelCaps = effectiveAdapter ? adapters?.models?.[effectiveAdapter] : undefined
  useEffect(() => {
    if (!modelCaps) return
    if (!modelCaps.supports_selection) {
      if (model !== "" || customModelMode) {
        setModel("")
        setCustomModelMode(false)
      }
      return
    }
    if (model !== "" && modelCaps.supports_enumeration && !modelCaps.allows_custom) {
      if (!modelCaps.models.some((opt) => opt.id === model)) {
        setModel("")
        setCustomModelMode(false)
      }
    }
  }, [modelCaps, model, customModelMode])

  const offersSessionChoice = resumableAgentKinds.includes(effectiveAdapter)
  return {
    agentKind,
    setAgentKind,
    // Another tool forgets the account and model, which belong to the tool.
    pickAgent: (kind: string) => {
      if (kind !== agentKind) {
        setModel("")
        setCustomModelMode(false)
      }
      setAgentKind(kind)
      setAccount("")
    },
    account,
    setAccount,
    model,
    setModel,
    customModelMode,
    setCustomModelMode,
    modelCaps,
    adapters,
    // False until the adapters are known, since the default one decides
    // whether there is a session to resume.
    ready: adapterQuery.isFetched,
    options: agentOptionsFor(adapters, agentKind),
    // Reading the tools, a first time or again after a failure.
    loading: !adapters && adapterQuery.isFetching,
    // Why the tools could not be read, while they are not being read again.
    loadError: !adapters && !adapterQuery.isFetching && adapterQuery.error ? adapterQuery.error.message : "",
    retry: () => { void adapterQuery.refetch() },
    effectiveAdapter,
    toolLabel: agentKindLabel(effectiveAdapter),
    accountsShown: accountsOffered(effectiveAdapter, adapters),
    sessionPolicy,
    setSessionPolicy,
    offersSessionChoice,
    // A resumed session keeps its own account and model.
    resuming: offersSessionChoice && sessionPolicy === "resume",
  }
}

export type AgentChoice = ReturnType<typeof useAgentChoice>
