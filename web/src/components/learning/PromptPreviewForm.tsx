import { InlineNotice } from "../ui/InlineNotice"
import { learningInputClass } from "./learningStyles"
import type { usePromptPreview } from "./usePromptPreview"

// PromptPreviewForm shows what a task's next agent would be given of the
// enabled learnings.
export function PromptPreviewForm({ preview }: { preview: ReturnType<typeof usePromptPreview> }) {
  const { task, changeTask, result, error, loading, load } = preview
  return <form onSubmit={load} className="mt-3 flex flex-wrap gap-2 rounded-lg border border-zinc-800 p-3">
    <input aria-label="Prompt preview task" className={`${learningInputClass} min-w-56 flex-1`} value={task} onChange={e => changeTask(e.target.value)} placeholder="Task ID for effective prompt preview" required />
    <button disabled={loading} className="rounded-lg border border-indigo-700 px-4 text-sm text-indigo-200 disabled:opacity-50">{loading ? "Loading preview…" : "Preview prompt"}</button>
    {error && <InlineNotice variant="error" className="w-full">{error} Try Preview prompt again.</InlineNotice>}
    {result && <div className="w-full">
      <p className="text-xs text-zinc-500">Repository: {result.project_key || "user scope only"} · {result.included.length} enabled learning(s)</p>
      <pre className="mt-2 whitespace-pre-wrap rounded bg-zinc-950 p-3 text-xs text-zinc-300">{result.rendered || "No enabled learnings would be injected."}</pre>
    </div>}
  </form>
}
