import type { Learning } from "../../lib/learning"

// LearningSummary is the learning as the server has it now, above the
// operator's draft of it.
export function LearningSummary({ learning }: { learning: Learning }) {
  return <section className="rounded-xl border border-zinc-800 bg-zinc-900/40 p-4">
    <div className="flex flex-wrap gap-2 text-xs">
      <span className="rounded bg-indigo-500/15 px-2 py-1 text-indigo-300">{learning.status}</span>
      <span className="rounded bg-zinc-800 px-2 py-1">{learning.scope}</span>
      <span className="rounded bg-zinc-800 px-2 py-1">{learning.kind}</span>
      <span className="ml-auto text-zinc-500">Revision {learning.revision}</span>
    </div>
    <p className="mt-4 text-lg text-zinc-100">{learning.claim}</p>
    {learning.rationale && <p className="mt-2 text-sm text-zinc-400">{learning.rationale}</p>}
    {learning.project_key && <p className="mt-3 text-xs text-zinc-500">Project: {learning.project_key}</p>}
  </section>
}
