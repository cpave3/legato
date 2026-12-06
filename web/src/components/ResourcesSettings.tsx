import { useCallback, useEffect, useId, useState } from "react"
import { SettingsCard } from "./settings/SettingsUI"
import { Button } from "./ui/Button"
import { Chip } from "./ui/Chip"
import { InlineNotice } from "./ui/InlineNotice"
import { fieldFocus, fieldFocusWithin } from "./ui/fieldFocus"
import { couldNot } from "../lib/couldNot"
import { FolderLock, Pencil, Plus, Trash2, X } from "lucide-react"
import { accessLabel, deleteResource, listResources, saveResource, type Resource, type ResourcePath } from "../lib/resources"

interface Draft {
  id?: number
  name: string
  paths: ResourcePath[]
}

const emptyDraft = (): Draft => ({ name: "", paths: [{ path: "", access: "read" }] })

// ResourcesSettings is where the person keeps the files and folders they give
// agents often, such as a notes vault, so they never type the path again. A
// resource named in config.yaml is listed but changed there.
export function ResourcesSettings({ baseUrl }: { baseUrl: string }) {
  const [resources, setResources] = useState<Resource[] | null>(null)
  const [draft, setDraft] = useState<Draft | null>(null)
  const [confirming, setConfirming] = useState<number | null>(null)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const load = useCallback(async () => {
    try {
      setResources(await listResources(baseUrl))
    } catch (reason) {
      setResources([])
      setError(couldNot("load resources", reason))
    }
  }, [baseUrl])

  useEffect(() => { void load() }, [load])

  // The status bar of an agent links here; come into view once the list is in.
  useEffect(() => {
    if (resources !== null && window.location.hash === "#resources") {
      document.getElementById("resources")?.scrollIntoView?.({ block: "start" })
    }
  }, [resources])

  const save = async () => {
    if (!draft) return
    setSaving(true)
    setError(null)
    try {
      await saveResource(baseUrl, { id: draft.id, name: draft.name.trim(), paths: draft.paths.filter((p) => p.path.trim() !== "") })
      setDraft(null)
      await load()
    } catch (reason) {
      setError(couldNot("save the resource", reason))
    } finally {
      setSaving(false)
    }
  }

  const remove = async (id: number) => {
    setError(null)
    try {
      await deleteResource(baseUrl, id)
      setConfirming(null)
      await load()
    } catch (reason) {
      setError(couldNot("remove the resource", reason))
    }
  }

  return (
    <SettingsCard id="resources" icon={FolderLock} title="Resources" description="Files and folders you give agents often. Pick them when you start an agent, or add them to one that is running from its status bar.">
      <div className="flex flex-col gap-3">
        <p className="text-xs text-lw-text-2">
          Chimera is granted each path, to read or to write. Claude Code and Codex are told about them.
        </p>
        {error && <InlineNotice variant="error">{error}</InlineNotice>}

        {resources && resources.length > 0 && (
          <ul className="divide-y divide-lw-line rounded-lg border border-lw-line">
            {resources.map((resource) => (
              <li key={resource.name} aria-label={resource.name} className="flex flex-col gap-1 px-3 py-2">
                <div className="flex items-center gap-2">
                  <span className="text-sm text-lw-text">{resource.name}</span>
                  {resource.configured && <span title="Defined in the configuration file"><Chip>config.yaml</Chip></span>}
                  {!resource.configured && resource.id ? (
                    <span className="ml-auto flex items-center gap-1">
                      <Button variant="ghost" size="icon-sm" aria-label={`Edit ${resource.name}`} onClick={() => setDraft({ id: resource.id, name: resource.name, paths: resource.paths.map((p) => ({ ...p })) })}>
                        <Pencil size={14} aria-hidden />
                      </Button>
                      {confirming === resource.id ? (
                        <>
                          <Button variant="danger-outline" size="sm" onClick={() => void remove(resource.id!)}>Remove</Button>
                          <Button variant="ghost" size="sm" onClick={() => setConfirming(null)}>Keep</Button>
                        </>
                      ) : (
                        <Button variant="ghost" size="icon-sm" aria-label={`Remove ${resource.name}`} onClick={() => setConfirming(resource.id!)}>
                          <Trash2 size={14} aria-hidden />
                        </Button>
                      )}
                    </span>
                  ) : null}
                </div>
                {resource.paths.map((path) => (
                  <div key={path.path} className="flex min-w-0 items-baseline gap-2 text-xs text-lw-text-2">
                    <span className="truncate font-lw-mono" title={path.path}>{path.path}</span>
                    <span className="shrink-0">{accessLabel(path.access)}</span>
                  </div>
                ))}
              </li>
            ))}
          </ul>
        )}

        {draft ? (
          <ResourceForm draft={draft} onChange={setDraft} onSave={() => void save()} onCancel={() => { setDraft(null); setError(null) }} saving={saving} />
        ) : (
          <Button size="sm" className="w-fit" onClick={() => { setDraft(emptyDraft()); setError(null) }}>
            <Plus size={14} aria-hidden /> New resource
          </Button>
        )}
      </div>
    </SettingsCard>
  )
}

function ResourceForm({ draft, onChange, onSave, onCancel, saving }: {
  draft: Draft
  onChange: (draft: Draft) => void
  onSave: () => void
  onCancel: () => void
  saving: boolean
}) {
  const id = useId()
  const setPath = (index: number, change: Partial<ResourcePath>) =>
    onChange({ ...draft, paths: draft.paths.map((path, i) => (i === index ? { ...path, ...change } : path)) })
  const canSave = draft.name.trim() !== "" && draft.paths.some((p) => p.path.trim() !== "") && !saving

  return (
    <form
      className="flex flex-col gap-3 rounded-lg border border-lw-line p-3"
      onSubmit={(event) => { event.preventDefault(); if (canSave) onSave() }}
    >
      <label className="flex flex-col gap-1 text-xs text-lw-text">
        Name
        <input value={draft.name} onChange={(event) => onChange({ ...draft, name: event.target.value })} placeholder="Obsidian vault"
          className={`min-h-9 rounded-md border border-lw-line-strong bg-lw-ground px-3 text-sm text-lw-text focus:outline-none ${fieldFocus}`} />
      </label>
      {draft.paths.map((path, index) => (
        <fieldset key={index} className="flex flex-col gap-2">
          <legend className="sr-only">Path {index + 1}</legend>
          <div className="flex items-center gap-2">
            <input aria-label={`Path ${index + 1}`} value={path.path} onChange={(event) => setPath(index, { path: event.target.value })}
              placeholder="~/Documents/My Vault" spellCheck={false} autoCapitalize="off" autoCorrect="off"
              className={`min-h-9 min-w-0 flex-1 rounded-md border border-lw-line-strong bg-lw-ground px-3 font-lw-mono text-sm text-lw-text focus:outline-none ${fieldFocus}`} />
            {draft.paths.length > 1 && (
              <Button variant="ghost" size="icon-sm" aria-label={`Remove path ${index + 1}`} onClick={() => onChange({ ...draft, paths: draft.paths.filter((_, i) => i !== index) })}>
                <X size={14} aria-hidden />
              </Button>
            )}
          </div>
          <div role="radiogroup" aria-label={`Access for path ${index + 1}`} className="flex gap-1 text-xs">
            {(["read", "write"] as const).map((access) => (
              <label key={access} className={`relative flex min-h-9 cursor-pointer items-center gap-1.5 rounded-md border px-3 transition-colors ${fieldFocusWithin} ` + (path.access === access ? "border-lw-accent bg-lw-accent-soft text-lw-accent-text" : "border-lw-line-strong text-lw-text-2 hover:bg-lw-raised")}>
                <input type="radio" name={`${id}-access-${index}`} value={access} checked={path.access === access} onChange={() => setPath(index, { access })} className="sr-only" />
                {access === "read" ? "Read" : "Write"}
              </label>
            ))}
          </div>
        </fieldset>
      ))}
      <Button variant="ghost" size="sm" className="w-fit" onClick={() => onChange({ ...draft, paths: [...draft.paths, { path: "", access: "read" }] })}>
        <Plus size={14} aria-hidden /> Add a path
      </Button>
      <div className="flex justify-end gap-2">
        <Button variant="ghost" size="sm" onClick={onCancel}>Cancel</Button>
        <Button type="submit" size="sm" disabled={!canSave}>
          {saving ? "Saving…" : "Save"}
        </Button>
      </div>
    </form>
  )
}
