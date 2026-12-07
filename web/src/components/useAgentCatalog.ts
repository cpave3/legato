import { useCallback, useEffect, useMemo, useRef, useState, type MutableRefObject } from "react"
import { apiFetch } from "../lib/api"
import {
  catalogError, catalogItems, catalogStatus, listOrEmpty, slashItemsOf, startCatalog,
  type Catalog, type CatalogKind, type MacroInfo, type ModeInfo, type ModelInfo,
} from "../lib/nativeCatalog"

export interface CatalogRefreshOptions {
  models?: boolean
  modes?: boolean
  emptyCommands?: boolean
  onlyIfEmpty?: boolean
}

interface ListTrack {
  gen: number
  count: number
  inFlight: boolean
}

// A list an agent endpoint answers; nothing when it fails, ignored if a newer
// load for the same list (or a new agent) has started since.
function fetchList<T>(
  baseUrl: string,
  path: string,
  track: MutableRefObject<ListTrack>,
  set: (list: T[]) => void,
) {
  const generation = ++track.current.gen
  track.current.inFlight = true
  // codeeval-ignore lost-errors/empty-handler: a list the agent cannot give (an older agent tool) leaves its picker empty, as when it has none
  apiFetch(baseUrl, path)
    .then((r) => r.ok ? r.json() : [])
    .then((data: unknown) => {
      if (track.current.gen !== generation) return
      const items = listOrEmpty<T>(data)
      track.current.count = items.length
      set(items)
    })
    .catch(() => {})
    .finally(() => {
      if (track.current.gen === generation) track.current.inFlight = false
    })
}

function fetchMacros(baseUrl: string, set: (macros: MacroInfo[]) => void) {
  apiFetch(baseUrl, "/api/macros")
    .then((r) => r.ok ? r.json() : { macros: [] })
    .then((data: { macros?: MacroInfo[] }) => set(listOrEmpty<MacroInfo>(data.macros)))
    .catch(() => set([]))
}

function loaded(catalog: Catalog): Catalog {
  return { ...catalog, loading: false }
}

// One of the session's lists (commands or skills) into the catalog, or why
// it could not be loaded.
function loadCatalogKind(baseUrl: string, agentId: string, kind: CatalogKind, apply: (update: (previous: Catalog) => Catalog) => void): Promise<void> {
  return apiFetch(baseUrl, `/api/agents/${agentId}/chimera/${kind}`)
    .then(async (response) => {
      const items = await catalogItems(response)
      apply((previous) => ({ ...previous, [kind]: items }))
    })
    .catch((error: unknown) => {
      apply((previous) => ({ ...previous, errors: [...previous.errors, catalogError(kind, error)] }))
    })
}

// useAgentCatalog loads what a native session offers its operator: its
// modes, models, commands and skills, and Legato's macros.
export function useAgentCatalog(agentId: string, baseUrl: string) {
  const [modes, setModes] = useState<ModeInfo[]>([])
  const [models, setModels] = useState<ModelInfo[]>([])
  const [macros, setMacros] = useState<MacroInfo[]>([])
  const catalogKey = JSON.stringify([baseUrl, agentId])
  const [catalog, setCatalog] = useState<Catalog>({ key: catalogKey, commands: [], skills: [], loading: true, errors: [] })
  const [catalogAttempt, setCatalogAttempt] = useState(0)

  const modesTrackRef = useRef<ListTrack>({ gen: 0, count: 0, inFlight: false })
  const modelsTrackRef = useRef<ListTrack>({ gen: 0, count: 0, inFlight: false })
  const commandsEmptyRef = useRef(true)
  const catalogLoadingRef = useRef(true)
  const pendingRefreshRef = useRef<{ models: boolean; modes: boolean; emptyCommands: boolean; onlyIfEmpty: boolean } | null>(null)
  const activeKeyRef = useRef(catalogKey)

  activeKeyRef.current = catalogKey
  commandsEmptyRef.current = catalog.key !== catalogKey || catalog.commands.length === 0
  catalogLoadingRef.current = catalog.key !== catalogKey || catalog.loading

  const loadModes = useCallback(() => {
    fetchList(baseUrl, `/api/agents/${agentId}/chimera/modes`, modesTrackRef, setModes)
  }, [agentId, baseUrl])

  const loadModels = useCallback(() => {
    fetchList(baseUrl, `/api/agents/${agentId}/chimera/models`, modelsTrackRef, setModels)
  }, [agentId, baseUrl])

  useEffect(() => {
    const modesTrack = modesTrackRef.current
    const modelsTrack = modelsTrackRef.current
    modesTrack.count = 0
    modelsTrack.count = 0
    pendingRefreshRef.current = null
    loadModes()
    loadModels()
    return () => {
      modesTrack.gen++
      modesTrack.inFlight = false
      modelsTrack.gen++
      modelsTrack.inFlight = false
      pendingRefreshRef.current = null
    }
  }, [loadModes, loadModels])

  useEffect(() => {
    let current = true
    // Changes the catalog while this load is the latest.
    const apply = (update: (previous: Catalog) => Catalog) => {
      if (current) setCatalog(update)
    }
    setCatalog((previous) => startCatalog(previous, catalogKey))
    let pending = 2
    const settled = () => {
      pending--
      if (pending === 0) apply(loaded)
    }
    for (const kind of ["commands", "skills"] as const) {
      loadCatalogKind(baseUrl, agentId, kind, apply).finally(settled)
    }
    return () => { current = false }
  }, [agentId, baseUrl, catalogKey, catalogAttempt])

  // Fetch macros eagerly so numbered shortcuts are ready when the menu opens.
  useEffect(() => {
    fetchMacros(baseUrl, setMacros)
  }, [baseUrl])

  const slashItems = useMemo(() => slashItemsOf(catalog, catalogKey), [catalog, catalogKey])
  const retryCatalog = useCallback(() => setCatalogAttempt((attempt) => attempt + 1), [])

  // Re-fetches session lists that may have populated after mount (for example,
  // an ACP session whose session/new finishes after the panel opens), coalesced
  // per microtask so a burst of startup events triggers one fetch per list.
  const refreshCatalog = useCallback((options: CatalogRefreshOptions = {}) => {
    const wantModels = options.models ?? true
    const wantModes = options.modes ?? true
    const wantEmptyCommands = options.emptyCommands ?? true
    const onlyIfEmpty = options.onlyIfEmpty ?? false
    if (!wantModels && !wantModes && !wantEmptyCommands) return

    const existing = pendingRefreshRef.current
    if (existing) {
      existing.models ||= wantModels
      existing.modes ||= wantModes
      existing.emptyCommands ||= wantEmptyCommands
      existing.onlyIfEmpty &&= onlyIfEmpty
      return
    }
    const key = catalogKey
    pendingRefreshRef.current = { models: wantModels, modes: wantModes, emptyCommands: wantEmptyCommands, onlyIfEmpty }
    queueMicrotask(() => {
      const request = pendingRefreshRef.current
      pendingRefreshRef.current = null
      if (!request || activeKeyRef.current !== key) return
      if (request.models && (!request.onlyIfEmpty || (!modelsTrackRef.current.inFlight && modelsTrackRef.current.count === 0))) {
        loadModels()
      }
      if (request.modes && (!request.onlyIfEmpty || (!modesTrackRef.current.inFlight && modesTrackRef.current.count === 0))) {
        loadModes()
      }
      if (request.emptyCommands && commandsEmptyRef.current && !catalogLoadingRef.current) {
        retryCatalog()
      }
    })
  }, [catalogKey, loadModels, loadModes, retryCatalog])

  return { modes, models, macros, catalogKey, catalog: catalogStatus(catalog, catalogKey), slashItems, retryCatalog, refreshCatalog }
}
