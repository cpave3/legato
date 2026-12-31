import { useQuery, useQueryClient } from "@tanstack/react-query"
import { useCallback, useEffect, useMemo, useRef, useState } from "react"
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
// model choice (backed by Legato's stale-while-revalidate cache), and whether
// to resume the tool's saved session for the task.
export function useAgentChoice({ open, openKey, baseUrl, resumableAgentKinds, workingDir = "" }: AgentChoiceOptions) {
  const queryClient = useQueryClient()
  // Kept from one opening to the next: the person's last choice of tool.
  const [agentKind, setAgentKind] = useState("")
  const [account, setAccount] = useState("")
  const [model, setModel] = useState("")
  const [refreshingModels, setRefreshingModels] = useState(false)
  const [sessionPolicy, setSessionPolicy] = useState<SessionPolicy>("resume")
  const trimmedDir = workingDir.trim()
  // The directory the workspace-scoped model list is for: the typed path once
  // it rests, not every keystroke — each distinct directory is its own scoped
  // server read, and the dialog's directory suggestions settle the same way.
  const settledDir = useSettledValue(trimmedDir, 300)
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
  const dirQueryKey = useMemo(() => [...queryKeys.adapters(baseUrl), "models", settledDir] as const, [baseUrl, settledDir])
  const dirModelsQuery = useQuery({
    queryKey: dirQueryKey,
    queryFn: () => fetchAdapters(baseUrl, settledDir),
    enabled: open && Boolean(baseAdapters?.models) && Boolean(settledDir),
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
  }, [openKey])

  // The tool that runs: the one picked, else the default.
  const effectiveAdapter = agentKind || (adapters?.default ?? "")
  const prevEffective = useRef(effectiveAdapter)
  useEffect(() => {
    // Switching to another adapter (directly or via macro) clears any stale model.
    if (prevEffective.current && prevEffective.current !== effectiveAdapter) {
      setModel("")
    }
    prevEffective.current = effectiveAdapter
  }, [effectiveAdapter])

  const modelCaps = effectiveAdapter ? adapters?.models?.[effectiveAdapter] : undefined
  useEffect(() => {
    if (!modelCaps) return
    if (!modelCaps.supports_selection) {
      if (model !== "") setModel("")
      return
    }
    if (model !== "" && modelCaps.supports_enumeration && !modelCaps.allows_custom) {
      if (!modelCaps.models.some((opt) => opt.id === model)) {
        setModel("")
      }
    }
  }, [modelCaps, model])

  // When the server returned a stale cached list and started revalidating in
  // the background, refetch once shortly after so the fresh list swaps in.
  const isServerRefreshing = Boolean(modelCaps?.refreshing)
  useEffect(() => {
    if (!open || !isServerRefreshing) return
    const timer = setTimeout(() => {
      if (settledDir) void dirModelsQuery.refetch()
      else void adapterQuery.refetch()
    }, 1500)
    return () => clearTimeout(timer)
  }, [open, isServerRefreshing, settledDir, adapterQuery, dirModelsQuery])

  const refreshModels = useCallback(() => {
    if (refreshingModels) return
    setRefreshingModels(true)
    void fetchAdapters(baseUrl, settledDir || undefined, { refresh: true })
      .then((fresh) => {
        if (settledDir) queryClient.setQueryData(dirQueryKey, fresh)
        queryClient.setQueryData(queryKeys.adapters(baseUrl), fresh)
      })
      .catch(() => undefined)
      .finally(() => setRefreshingModels(false))
  }, [baseUrl, dirQueryKey, queryClient, refreshingModels, settledDir])

  const offersSessionChoice = resumableAgentKinds.includes(effectiveAdapter)
  return {
    agentKind,
    setAgentKind,
    // Another tool forgets the account and model, which belong to the tool.
    pickAgent: (kind: string) => {
      if (kind !== agentKind) setModel("")
      setAgentKind(kind)
      setAccount("")
    },
    account,
    setAccount,
    model,
    setModel,
    modelCaps,
    refreshModels,
    refreshingModels,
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

// useSettledValue holds the previous value until a new one has rested for
// delayMs, so a field typed into does not fire a request per keystroke.
function useSettledValue<T>(value: T, delayMs: number): T {
  const [settled, setSettled] = useState(value)
  useEffect(() => {
    const timer = setTimeout(() => setSettled(value), delayMs)
    return () => clearTimeout(timer)
  }, [value, delayMs])
  return settled
}
