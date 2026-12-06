import { useState } from "react"
import { useQuery } from "@tanstack/react-query"
import { Folder } from "lucide-react"
import { apiFetch } from "../../lib/api"
import { saveDirectoryPreset, type DirectoryPresets } from "../../lib/spawnDirectories"
import { couldNot } from "../../lib/couldNot"
import { Button } from "../ui/Button"
import { fieldFocus } from "../ui/fieldFocus"
import { SettingsCard } from "./SettingsUI"

export function DirectorySettings({ baseUrl }: { baseUrl: string }) {
  const directories = useQuery({ queryKey: [baseUrl, "settings-directory-presets"], queryFn: async () => {
    const response = await apiFetch(baseUrl, "/api/directories/presets")
    if (!response.ok) throw new Error("Could not load directory presets.")
    return response.json() as Promise<DirectoryPresets>
  }, retry: false })
  const [path, setPath] = useState("")
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState("")
  const [saved, setSaved] = useState(false)
  const save = async () => {
    setBusy(true)
    setError("")
    setSaved(false)
    try {
      await saveDirectoryPreset(baseUrl, path.trim())
      setPath("")
      setSaved(true)
      await directories.refetch()
    } catch (reason) { setError(couldNot("save the directory", reason)) }
    finally { setBusy(false) }
  }
  return <SettingsCard id="directory-presets" icon={Folder} title="Directory presets" description="Saved folders offered when starting agents. Configured repository folders are pinned by config.yaml.">
    {directories.isPending && <p role="status">Loading directory presets…</p>}
    {directories.error && <div className="flex flex-col items-start gap-2"><p role="alert" className="text-sm text-lw-error">{directories.error.message}{directories.data ? " Showing last loaded folders." : ""}</p><Button variant="outline" size="sm" onClick={() => void directories.refetch()}>Retry directories</Button></div>}
    <ul className="divide-y divide-lw-line">{directories.data?.presets.map((preset) => <li key={preset.path} className="py-2 text-sm"><span>{preset.name}</span><code className="block break-all text-xs text-lw-text-2">{preset.display}</code><span className="text-xs text-lw-text-2">{preset.saved ? "Set here" : "Pinned by config.yaml"}</span></li>)}</ul>
    <label className="mt-3 flex flex-col gap-1 text-sm">Directory path<input value={path} onChange={(event) => { setPath(event.target.value); setSaved(false) }} disabled={busy} className={`min-h-9 rounded-md border border-lw-line-strong bg-lw-ground px-3 outline-none ${fieldFocus}`} /></label>
    <div className="mt-2 flex gap-2"><Button size="sm" disabled={busy || !path.trim()} onClick={() => void save()}>{busy ? "Saving…" : "Save directory"}</Button><Button variant="ghost" size="sm" disabled={busy || !path} onClick={() => setPath("")}>Cancel</Button></div>
    {error && <p role="alert" className="mt-2 text-sm text-lw-error">{error}</p>}
    {saved && <p role="status" className="mt-2 text-sm text-lw-text-2">Directory saved.</p>}
  </SettingsCard>
}
