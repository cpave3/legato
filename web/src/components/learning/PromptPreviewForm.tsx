import { useId, useState } from "react"
import { Button } from "../ui/Button"
import { DisclosureIcon } from "../ui/DisclosureIcon"
import { InlineNotice } from "../ui/InlineNotice"
import { learningInputClass } from "./learningStyles"
import type { usePromptPreview } from "./usePromptPreview"

// PromptPreviewForm shows what a task's next agent would be given of the
// enabled learnings.
export function PromptPreviewForm({ preview }: { preview: ReturnType<typeof usePromptPreview> }) {
  const [open, setOpen] = useState(false)
  const id = useId()
  return <div>
    <Button variant="ghost" size="sm" aria-expanded={open} aria-controls={id} onClick={() => setOpen(value => !value)}>
      <DisclosureIcon open={open} />Preview a task's prompt
    </Button>
    <div id={id} hidden={!open} className="mt-2">{open && <PreviewForm preview={preview} />}</div>
  </div>
}

function PreviewForm({ preview }: { preview: ReturnType<typeof usePromptPreview> }) {
  const { task, changeTask, result, error, loading, load } = preview
  return <form onSubmit={load} aria-label="Preview a prompt" className="flex flex-wrap items-end gap-3 rounded-xl border border-lw-line bg-lw-surface p-4">
    <label className="flex min-w-56 flex-1 flex-col gap-1 text-xs font-medium text-lw-text-2">What a task's next agent is given
      <input aria-label="Prompt preview task" className={`${learningInputClass} w-full`} value={task} onChange={e => changeTask(e.target.value)} placeholder="A task ID, such as LEG-778" required />
    </label>
    <Button type="submit" variant="outline" size="sm" className="min-h-11 sm:min-h-9" disabled={loading}>{loading ? "Loading preview…" : "Preview prompt"}</Button>
    {error && <InlineNotice variant="error" className="w-full">{error} Try Preview prompt again.</InlineNotice>}
    {result && <div className="w-full">
      <p className="m-0 text-xs text-lw-text-2">Repository: {result.project_key || "user scope only"}, {result.included.length} enabled {result.included.length === 1 ? "learning" : "learnings"}</p>
      <pre className="mt-2 whitespace-pre-wrap rounded-md bg-lw-ground p-3 font-lw-mono text-xs text-lw-text">{result.rendered || "No enabled learnings would be injected."}</pre>
    </div>}
  </form>
}
