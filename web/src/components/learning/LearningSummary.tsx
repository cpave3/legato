import type { Learning } from "../../lib/learning"

// LearningSummary is the learning's rationale and project as the server
// has them now, above the operator's draft. Its claim is the page's h2, and
// its status, scope, kind and revision are beside it in the header band.
export function LearningSummary({ learning }: { learning: Learning }) {
  if (!learning.rationale && !learning.project_key) return null
  return <section aria-label="The learning now" className="rounded-xl border border-lw-line bg-lw-surface p-4">
    {learning.rationale && <p className="m-0 max-w-[65ch] text-sm text-lw-text">{learning.rationale}</p>}
    {learning.project_key && <p className="m-0 mt-2 text-xs text-lw-text-2 first:mt-0">Project: {learning.project_key}</p>}
  </section>
}
