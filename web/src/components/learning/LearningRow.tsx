import { Link } from "react-router-dom"
import type { Learning } from "../../lib/learning"
import { offersPrompt } from "./learningParts"

export function LearningRow({ item }: { item: Learning }) {
  return <li>
    <Link to={`/learning/${encodeURIComponent(item.id)}`} className="block px-4 py-4 hover:bg-zinc-800/40 sm:px-6">
      <div className="flex flex-wrap gap-2 text-xs">
        <span className="rounded bg-indigo-500/15 px-2 py-0.5 text-indigo-300">{item.status}</span>
        <span className="rounded bg-zinc-800 px-2 py-0.5 text-zinc-400">{item.scope}{item.project_key ? ` · ${item.project_key}` : ""}</span>
        <span className="rounded bg-zinc-800 px-2 py-0.5 text-zinc-400">{item.kind}</span>
        {item.category && <span className="rounded bg-sky-500/15 px-2 py-0.5 text-sky-300">{item.category}</span>}
        {item.tags?.map(tag => <span key={tag} className="rounded bg-zinc-800 px-2 py-0.5 text-zinc-500">#{tag}</span>)}
        {offersPrompt(item.status) && <PromptChip enabled={item.prompt_enabled} />}
        <span className="ml-auto text-zinc-600">rev {item.revision}</span>
      </div>
      <p className="mt-2 text-sm text-zinc-200">{item.claim}</p>
    </Link>
  </li>
}

function PromptChip({ enabled }: { enabled: boolean }) {
  if (enabled) return <span className="rounded bg-emerald-500/15 px-2 py-0.5 text-emerald-300">prompt enabled</span>
  return <span className="rounded bg-zinc-800 px-2 py-0.5 text-zinc-500">prompt disabled</span>
}
