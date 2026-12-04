import type { ReactNode } from "react"
import type { PlanRevision } from "../../lib/plan"
import { textFileDiff } from "../../lib/textDiff"
import { DiffView } from "../DiffView"
import { InlineNotice } from "../ui/InlineNotice"
import { LoadingState } from "../ui/LoadingState"
import type { RevisionParam } from "./useRevisionParams"

const select = "rounded border border-zinc-700 bg-zinc-900 px-1 py-0.5 text-zinc-200"

// RevisionControls choose the revision read and the one compared with it.
export function RevisionControls({ latest, shown, compareWith, status, onChange }: { latest: number; shown: number; compareWith?: number; status: string; onChange: (name: RevisionParam, value?: number) => void }) {
  const numbers = Array.from({ length: latest }, (_, index) => latest - index)
  const statusLabel = <span>· {status.replace("_", " ")}</span>
  if (latest <= 1) return <div className="flex flex-wrap items-center gap-2 text-xs text-zinc-500"><span>revision {shown}</span>{statusLabel}</div>
  // The latest revision is the one read without ?revision=.
  const choose = (value: number) => onChange("revision", value === latest ? undefined : value)
  return <div className="flex flex-wrap items-center gap-2 text-xs text-zinc-500">
    <label className="flex items-center gap-1">Revision<select aria-label="Revision" value={shown} onChange={event => choose(Number(event.target.value))} className={select}>{numbers.map(number => <option key={number} value={number}>{number}{number === latest ? " (latest)" : ""}</option>)}</select></label>
    <label className="flex items-center gap-1">Compare with<select aria-label="Compare with revision" value={compareWith ?? ""} onChange={event => onChange("compare", Number(event.target.value) || undefined)} className={select}><option value="">none</option>{numbers.filter(number => number !== shown).map(number => <option key={number} value={number}>{number}</option>)}</select></label>
    {statusLabel}
  </div>
}

function DiffBody({ shown, markdown, compared }: { shown: number; markdown: string; compared: PlanRevision }) {
  const older = compared.revision < shown
  const [from, to] = older ? [compared.markdown, markdown] : [markdown, compared.markdown]
  const diff = textFileDiff(`revision ${Math.min(shown, compared.revision)} → ${Math.max(shown, compared.revision)}`, from, to)
  if (!diff.hunks.length) return <p className="text-sm text-zinc-500">The two revisions have the same text.</p>
  return <DiffView files={[diff]}/>
}

// RevisionDiff is what changed between the revision read and another,
// the older first.
export function RevisionDiff({ shown, markdown, compareWith, revisions, error }: { shown: number; markdown: string; compareWith: number; revisions: PlanRevision[] | null; error: string | null }) {
  const compared = revisions?.find(item => item.revision === compareWith)
  let body: ReactNode
  if (error) body = <InlineNotice variant="error">{error}</InlineNotice>
  else if (!compared) body = <LoadingState label="Loading the revisions…" />
  else body = <DiffBody shown={shown} markdown={markdown} compared={compared}/>
  return <main data-plan-diff className="overflow-y-auto p-3 md:p-6"><div className="mx-auto max-w-5xl">
    <h2 className="mb-3 text-sm font-semibold text-zinc-300">Changes from revision {compareWith} to revision {shown}</h2>
    {body}
  </div></main>
}
