import type { ReactNode } from "react"
import type { LearningEvidence, LearningIncorporation } from "../../lib/learning"

function RecordSection({ title, empty, items }: { title: string; empty: string; items: ReactNode[] }) {
  return <section className="rounded-xl border border-zinc-800 p-4">
    <h2 className="font-medium">{title}</h2>
    {items.length === 0
      ? <p className="mt-3 text-sm text-zinc-500">{empty}</p>
      : <ul className="mt-3 space-y-3">{items}</ul>}
  </section>
}

// LearningProvenance is where a learning came from and where it has been
// put to use.
export function LearningProvenance({ evidence, incorporations }: { evidence: LearningEvidence[]; incorporations: LearningIncorporation[] }) {
  return <>
    <RecordSection title="Evidence provenance" empty="No evidence linked." items={evidence.map(item => <EvidenceItem key={item.id} item={item} />)} />
    <RecordSection title="Incorporation history" empty="No incorporations yet." items={incorporations.map(item => <IncorporationItem key={item.id} item={item} />)} />
  </>
}

function EvidenceItem({ item }: { item: LearningEvidence }) {
  return <li className="rounded-lg bg-zinc-900 p-3">
    <p className="text-sm">{item.content}</p>
    <dl className="mt-2 grid gap-1 text-xs text-zinc-500 sm:grid-cols-2">
      <div><dt className="inline text-zinc-400">Source: </dt><dd className="inline">{item.source_kind} · {item.source_ref}</dd></div>
      <div><dt className="inline text-zinc-400">Author: </dt><dd className="inline">{item.author}</dd></div>
      {item.task_id && <div><dt className="inline text-zinc-400">Task: </dt><dd className="inline">{item.task_id}</dd></div>}
      <div className="break-all"><dt className="inline text-zinc-400">Digest: </dt><dd className="inline">{item.content_digest}</dd></div>
    </dl>
  </li>
}

function IncorporationItem({ item }: { item: LearningIncorporation }) {
  return <li className="rounded-lg bg-zinc-900 p-3">
    <div className="flex gap-2 text-sm"><strong>{item.destination}</strong><span className="rounded bg-zinc-800 px-2 text-xs leading-5 text-zinc-400">{item.status}</span></div>
    {item.target && <p className="mt-1 text-sm text-zinc-400">{item.action ? `${item.action} · ` : ""}{item.target}</p>}
    {item.verification_result && <p className="mt-2 text-xs text-zinc-500">Verification: {item.verification_result}</p>}
  </li>
}
