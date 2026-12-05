import { fetchAdapters } from "../lib/adapters"
import { useState } from "react"
import { useQuery, useQueryClient } from "@tanstack/react-query"
import { Lock, Plus, Star, Zap } from "lucide-react"
import { MacroForm } from "../components/MacroForm"
import { ListRow, ListRows, ListSection } from "../components/shell/ListParts"
import { ListPage } from "../components/shell/PageFrame"
import { PageHeader } from "../components/shell/PageHeader"
import { Button } from "../components/ui/Button"
import { Chip } from "../components/ui/Chip"
import { EmptyState } from "../components/ui/EmptyState"
import { InlineNotice } from "../components/ui/InlineNotice"
import { LoadingState } from "../components/ui/LoadingState"
import { useServer } from "../hooks/useServer"
import { agentKindLabel } from "../lib/agentKind"
import { appliesLabel, deleteMacro, fetchMacroList, macroAgentLine, resetMacro, setMacroFavorite, type Macro } from "../lib/macros"
import { queryKeys } from "../lib/query"
import { cn } from "../lib/utils"

const DOCS = "https://cpave3.github.io/legato/using/agents/#macros"
const PLACES: { label: string; code?: string }[] = [
  { label: "Card menu" },
  { label: "Pull request line" },
  { label: "Spawn dialog" },
  { label: "Agents page · M" },
  { label: "TUI · m" },
  { label: "", code: "legato macro run" },
  { label: "Workflows · ", code: "with.macro" },
]

export type { Adapters } from "../lib/adapters"

// The macro being made (null name) or edited, or none.
type Editing = { macro: Macro | null } | null

export function MacrosPage() {
  const { baseUrl } = useServer()
  const client = useQueryClient()
  const list = useQuery({ queryKey: queryKeys.macros(baseUrl), queryFn: () => fetchMacroList(baseUrl) })
  const adapters = useQuery({ queryKey: queryKeys.adapters(baseUrl), queryFn: () => fetchAdapters(baseUrl) })
  const [editing, setEditing] = useState<Editing>(null)
  const [deleting, setDeleting] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState("")
  const refresh = () => client.invalidateQueries({ queryKey: queryKeys.macros(baseUrl) })
  const act = async (work: () => Promise<void>) => {
    if (busy) return
    setBusy(true)
    setError("")
    try {
      await work()
      setDeleting(null)
      await refresh()
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : String(reason))
    } finally {
      setBusy(false)
    }
  }
  const macros = list.data?.macros ?? []
  const builtins = macros.filter((macro) => macro.builtin)
  const yours = macros.filter((macro) => !macro.builtin)
  const newMacro = () => { setError(""); setEditing({ macro: null }) }

  const row = (macro: Macro) => {
    const agentLine = macroAgentLine(macro, agentKindLabel)
    const confirming = deleting === macro.name
    return (
      <ListRow key={macro.name} label={macro.name} selected={confirming}
        leading={<button
          type="button"
          aria-label={`Favourite: ${macro.name}`}
          aria-pressed={Boolean(macro.favorite)}
          title={macro.pinned ? "Star it in config.yaml (favorite: true)" : macro.favorite ? "Favourite: listed first in macro pickers" : "Star to list it first in macro pickers"}
          disabled={busy || macro.pinned}
          onClick={() => void act(() => setMacroFavorite(baseUrl, macro.name, !macro.favorite))}
          className={cn("-my-2 -ml-2 inline-flex size-10 items-center justify-center rounded-md transition-colors hover:bg-lw-raised disabled:hover:bg-transparent", macro.favorite ? "text-lw-accent-text" : "text-lw-text-2", macro.pinned && "opacity-60")}
        >
          <Star size={16} aria-hidden fill={macro.favorite ? "currentColor" : "none"} />
        </button>}
        title={<span className="flex flex-wrap items-center gap-2">
          {macro.name}
          {macro.overridden && !macro.pinned && <Chip tone="needs">Edited</Chip>}
          {macro.pinned && <Chip icon={Lock}>config.yaml</Chip>}
        </span>}
        meta={<>
          <span>{appliesLabel(macro)}</span>
          {agentLine && <span className="font-medium text-lw-text">{agentLine}</span>}
        </>}
        summary={confirming
          ? <span className="text-lw-text">Delete {macro.name}? Workflows that use it will fail.</span>
          : <span className="block truncate font-lw-mono text-xs">{macro.keys}</span>}
        actions={macro.pinned
          ? <span className="text-xs text-lw-text-2">Edit in config.yaml</span>
          : confirming
            ? <>
              <Button variant="danger-outline" size="sm" disabled={busy} onClick={() => void act(() => deleteMacro(baseUrl, macro.name))}>Delete</Button>
              <Button variant="outline" size="sm" onClick={() => setDeleting(null)}>Cancel</Button>
            </>
            : <>
              <Button variant="outline" size="sm" aria-label={`Edit ${macro.name}`} onClick={() => { setError(""); setEditing({ macro }) }}>Edit</Button>
              {macro.builtin
                ? macro.overridden && <Button variant="outline" size="sm" aria-label={`Reset ${macro.name}`} disabled={busy} onClick={() => void act(() => resetMacro(baseUrl, macro.name))}>Reset</Button>
                : <Button variant="danger-outline" size="sm" aria-label={`Delete ${macro.name}`} onClick={() => { setError(""); setDeleting(macro.name) }}>Delete</Button>}
            </>} />
    )
  }

  return (
    <ListPage header={<PageHeader title="Macros" actions={<Button size="sm" onClick={newMacro}><Plus size={14} aria-hidden />New macro</Button>} />}>
      <section aria-label="What a macro is" className="flex flex-col gap-2 text-sm">
        <p className="m-0 max-w-[65ch] text-lw-text">A saved message for an agent. Run on a task, it starts the task’s agent with it, or becomes the running agent’s next message.</p>
        <div className="flex flex-wrap items-center gap-1.5">
          <ul aria-label="Where to run one" className="m-0 flex list-none flex-wrap gap-1.5 p-0">
            {PLACES.map((place) => <li key={place.label + (place.code ?? "")} className="rounded-sm bg-lw-raised px-1.5 py-0.5 text-xs text-lw-text-2">{place.label}{place.code && <code className="font-lw-mono text-lw-accent-text">{place.code}</code>}</li>)}
          </ul>
          <a href={DOCS} target="_blank" rel="noreferrer" className="ml-1 text-xs text-lw-link hover:underline">Docs</a>
        </div>
      </section>
      {error && <InlineNotice variant="error" className="mt-4">{error}</InlineNotice>}
      {list.isPending && <LoadingState label="Loading macros…" />}
      {list.isError && <InlineNotice variant="error" className="mt-4">
        Could not load macros: {list.error.message}
        <Button variant="outline" size="sm" className="ml-3" onClick={() => void list.refetch()}>Retry</Button>
      </InlineNotice>}
      {list.data && <div className="mt-8 flex flex-col gap-8">
        <ListSection title="Built in" count={builtins.length}>
          {builtins.length > 0 && <ListRows label="Built in">{builtins.map(row)}</ListRows>}
        </ListSection>
        <ListSection title="Yours" count={yours.length}>
          {yours.length > 0
            ? <ListRows label="Yours">{yours.map(row)}</ListRows>
            : <EmptyState level={3} icon={Zap} title="No macros of your own" className="rounded-xl border border-dashed border-lw-line-strong"
              action={<Button variant="outline" size="sm" onClick={newMacro}><Plus size={14} aria-hidden />New macro</Button>} />}
        </ListSection>
      </div>}
      {editing && <MacroForm
        baseUrl={baseUrl}
        macro={editing.macro}
        macros={macros}
        adapters={adapters.data ?? { adapters: [], default: "" }}
        tiers={list.data?.tiers ?? {}}
        onClose={() => setEditing(null)}
        onSaved={async () => { setEditing(null); await refresh() }}
      />}
    </ListPage>
  )
}
