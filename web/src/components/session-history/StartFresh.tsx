import { useQuery } from "@tanstack/react-query"
import { useState } from "react"
import { Button } from "../ui/Button"
import { useServer } from "../../hooks/useServer"
import type { SessionEntry } from "../../lib/sessionHistory"
import { fetchDirectorySuggestions } from "../../lib/spawnDirectories"
import { useDebounced } from "../../hooks/useDebounced"

// StartFresh starts a new conversation in place of one that cannot be
// restored, in a folder the operator picks (its old one when it is there),
// handed what Legato knows of the old conversation.
export function StartFresh({ entry, busy, onStart }: { entry: SessionEntry; busy: boolean; onStart: (workingDir: string) => void }) {
  const { baseUrl } = useServer()
  const [folder, setFolder] = useState(entry.cwd)
  const typed = useDebounced(folder.trim(), 250)
  const suggestions = useQuery({
    queryKey: [baseUrl, "directories", typed],
    queryFn: ({ signal }) => fetchDirectorySuggestions(baseUrl, typed, signal),
    enabled: typed !== "",
  })
  return <section aria-label="Start fresh" className="flex flex-col gap-2 border-t border-lw-line pt-3">
    <p className="m-0 text-xs text-lw-text-2">Start a new conversation in its place. Its first message hands over what Legato knows of this one: where it ran, how it ended, its first prompt and last message.</p>
    <label className="flex flex-col gap-1 text-xs">
      Folder
      <input aria-label="Folder to start in" list="start-fresh-folders" value={folder} onChange={(event) => setFolder(event.target.value)}
        className="min-h-9 rounded-md border border-lw-line bg-lw-canvas px-2 font-lw-mono text-xs" />
      <datalist id="start-fresh-folders">
        {(suggestions.data?.items ?? []).map((item) => <option key={item.path} value={item.path} />)}
      </datalist>
    </label>
    <Button variant="outline" size="sm" disabled={busy || folder.trim() === ""} onClick={() => onStart(folder.trim())}>Start fresh</Button>
  </section>
}
