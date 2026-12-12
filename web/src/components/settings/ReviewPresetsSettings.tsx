import { useState } from "react"
import { useQuery, useQueryClient } from "@tanstack/react-query"
import { Layers, Lock, TriangleAlert } from "lucide-react"
import { deleteReviewPreset, listReviewPresets, saveReviewPreset, shortDigest, type ReviewPreset } from "../../lib/reviewPresets"
import { queryKeys } from "../../lib/query"
import { couldNot } from "../../lib/couldNot"
import { Button } from "../ui/Button"
import { Chip } from "../ui/Chip"
import { fieldFocus } from "../ui/fieldFocus"
import { useConfirm } from "../ui/useConfirm"
import { SettingsCard } from "./SettingsUI"

// Settings › Review passes › Review presets (LEG-1079): every preset a
// review loop can open with, built in, from config.yaml or saved here, each
// with where it comes from, its digest, and why it cannot be used. A saved
// preset is written as YAML and checked when it is saved; the others are
// read-only. There is no form for the stages.

const fieldClass = `min-h-9 w-full rounded-md border border-lw-line-strong bg-lw-ground px-2.5 py-1 text-sm text-lw-text outline-none placeholder:text-lw-faint ${fieldFocus}`

// A new preset's first text: legato-v1 with nothing changed.
const starter = "extends: legato-v1\nstages:\n"

export function ReviewPresetsSettings({ baseUrl }: { baseUrl: string }) {
  const queryClient = useQueryClient()
  const query = useQuery({ queryKey: queryKeys.reviewPresets(baseUrl), queryFn: () => listReviewPresets(baseUrl), retry: false })
  // The preset being edited by name; "" for a new one.
  const [editing, setEditing] = useState<string | null>(null)
  const [notice, setNotice] = useState("")
  const [error, setError] = useState("")
  const { confirm, dialog } = useConfirm()
  const refresh = () => queryClient.invalidateQueries({ queryKey: queryKeys.reviewPresets(baseUrl) })

  const saved = async (name: string) => {
    setEditing(null)
    setNotice(`Saved ${name}. Loops opened from now on can use it.`)
    await refresh()
  }
  const remove = async (name: string) => {
    if (!await confirm({ title: `Remove ${name}?`, message: `The review preset ${name} is removed. Open loops keep the preset they opened with.`, confirmLabel: "Remove", destructive: true })) return
    setError("")
    setNotice("")
    try {
      await deleteReviewPreset(baseUrl, name)
      setNotice(`Removed ${name}.`)
      await refresh()
    } catch (reason) {
      setError(couldNot(`remove ${name}`, reason))
    }
  }
  const startEditing = (name: string) => { setNotice(""); setError(""); setEditing(name) }
  const listing = query.data

  return (
    <SettingsCard id="review-presets" icon={Layers} title="Review presets"
      description="The presets a review loop can open with. A loop keeps the preset it opened with until it closes. Built-in presets and those in config.yaml are read-only; yours are written as YAML and checked when saved.">
      <div id="list-review_passes.presets" className="flex flex-col gap-3">
        {query.isPending && <p role="status" className="text-sm text-lw-text-2">Loading review presets…</p>}
        {query.isError && <div className="flex flex-col items-start gap-2">
          <p role="alert" className="text-sm text-lw-error">{couldNot("list the review presets", query.error)}</p>
          <Button variant="outline" size="sm" disabled={query.isFetching} onClick={() => void query.refetch()}>Retry</Button>
        </div>}
        {listing && <ul className="divide-y divide-lw-line overflow-hidden rounded-lg border border-lw-line" aria-label="Review presets">
          {listing.presets.map((preset) => <PresetRow key={preset.name} preset={preset} baseUrl={baseUrl}
            isDefault={preset.name.toLowerCase() === listing.default.toLowerCase()} editing={editing === preset.name}
            onEdit={() => startEditing(preset.name)} onCancel={() => setEditing(null)} onSaved={() => void saved(preset.name)} onRemove={() => void remove(preset.name)} />)}
        </ul>}
        {notice && <p role="status" className="text-xs text-lw-text-2">{notice}</p>}
        {error && <p role="alert" className="text-xs text-lw-error">{error}</p>}
        {editing === ""
          ? <NewPreset baseUrl={baseUrl} onCancel={() => setEditing(null)} onSaved={(name) => void saved(name)} />
          : listing && <Button variant="outline" size="sm" className="self-start" onClick={() => startEditing("")}>Add a review preset</Button>}
      </div>
      {dialog}
    </SettingsCard>
  )
}

// PresetRow is one preset: its name and marks, description, digest or why
// it cannot be used; its YAML shown, or edited when it is saved here.
function PresetRow({ preset, baseUrl, isDefault, editing, onEdit, onCancel, onSaved, onRemove }: {
  preset: ReviewPreset; baseUrl: string; isDefault: boolean; editing: boolean
  onEdit: () => void; onCancel: () => void; onSaved: () => void; onRemove: () => void
}) {
  const [shown, setShown] = useState(false)
  const saved = preset.source === "saved"
  return <li aria-label={preset.name} className="px-3 py-2.5">
    <div className="flex flex-wrap items-center gap-2">
      <span className="text-sm font-medium text-lw-text">{preset.name}</span>
      <SourceChip source={preset.source} />
      {isDefault && <Chip tone="live">Default</Chip>}
      {!preset.valid && <Chip tone="error" icon={TriangleAlert}>Invalid</Chip>}
      {!editing && <span className="ml-auto flex gap-1">
        {saved
          ? <>
            <Button variant="outline" size="sm" onClick={onEdit} aria-label={`Edit ${preset.name}`}>Edit</Button>
            <Button variant="danger-outline" size="sm" onClick={onRemove} aria-label={`Remove ${preset.name}`}>Remove</Button>
          </>
          : preset.yaml && <Button variant="ghost" size="sm" aria-expanded={shown} onClick={() => setShown(!shown)} aria-label={`${shown ? "Hide" : "Show"} YAML of ${preset.name}`}>{shown ? "Hide YAML" : "Show YAML"}</Button>}
      </span>}
    </div>
    {preset.description && <p className="mt-0.5 text-xs text-lw-text-2">{preset.description}</p>}
    {preset.valid
      ? <p className="mt-0.5 text-xs text-lw-faint">Digest <code className="font-lw-mono" title={preset.digest}>{shortDigest(preset.digest)}</code></p>
      : <p className="mt-0.5 text-xs text-lw-error">{preset.reason}</p>}
    {shown && !editing && <pre className="mt-2 overflow-x-auto rounded-md bg-lw-raised p-2 font-lw-mono text-xs text-lw-text">{preset.yaml}</pre>}
    {editing && <PresetEditor baseUrl={baseUrl} name={preset.name} label={`${preset.name} as YAML`} initial={preset.yaml} onCancel={onCancel} onSaved={onSaved} />}
  </li>
}

function SourceChip({ source }: { source: ReviewPreset["source"] }) {
  if (source === "config") return <span aria-label="Pinned by config.yaml"><Chip icon={Lock}>config.yaml</Chip></span>
  if (source === "saved") return <Chip className="bg-lw-accent-soft text-lw-accent-text">Set here</Chip>
  return <Chip>Built in</Chip>
}

// NewPreset is a preset's name and YAML, saved here.
function NewPreset({ baseUrl, onCancel, onSaved }: { baseUrl: string; onCancel: () => void; onSaved: (name: string) => void }) {
  const [name, setName] = useState("")
  return <div className="flex flex-col gap-2 rounded-lg border border-lw-line p-3">
    <label className="block text-xs text-lw-text-2">Name
      <input aria-label="Name" value={name} onChange={(e) => setName(e.target.value)} className={`mt-1 ${fieldClass}`} placeholder="strict" />
    </label>
    <PresetEditor baseUrl={baseUrl} name={name.trim()} label="New preset as YAML" initial={starter} create onCancel={onCancel} onSaved={() => onSaved(name.trim())} />
  </div>
}

// PresetEditor is a preset's YAML and Save: a refusal shows the server's
// reason, and the text stays to be fixed. A new preset (create) never
// replaces a saved one of its name.
function PresetEditor({ baseUrl, name, label, initial, create = false, onCancel, onSaved }: {
  baseUrl: string; name: string; label: string; initial: string; create?: boolean; onCancel: () => void; onSaved: () => void
}) {
  const [text, setText] = useState(initial)
  const [error, setError] = useState("")
  const [saving, setSaving] = useState(false)
  const save = async () => {
    setSaving(true)
    setError("")
    try {
      await saveReviewPreset(baseUrl, name, text, { create })
      onSaved()
    } catch (reason) {
      setError(couldNot(`save ${name}`, reason))
    } finally {
      setSaving(false)
    }
  }
  return <div className="mt-2 flex flex-col gap-2">
    <label className="block text-xs text-lw-text-2">Description, extends and stages, as in config.yaml
      <textarea aria-label={label} rows={8} value={text} onChange={(e) => { setText(e.target.value); setError("") }} spellCheck={false} className={`mt-1 font-lw-mono text-xs ${fieldClass}`} />
    </label>
    {error && <p role="alert" className="text-xs text-lw-error">{error}</p>}
    <div className="flex gap-2">
      <Button size="sm" onClick={() => void save()} disabled={saving || !name}>{saving ? "Saving…" : "Save"}</Button>
      <Button variant="ghost" size="sm" onClick={onCancel}>Cancel</Button>
    </div>
  </div>
}
