import { ArrowRight } from "lucide-react"

import type { Learning } from "../../lib/learning"
import { ListRow } from "../shell/ListParts"
import { Chip } from "../ui/Chip"
import { offersPrompt } from "./learningParts"
import { statusTone } from "./learningStyles"

export function LearningRow({ item }: { item: Learning }) {
  return <ListRow to={`/learning/${encodeURIComponent(item.id)}`} title={item.claim}
    meta={<>
      <Chip tone={statusTone(item.status)}>{item.status}</Chip>
      <Chip>{item.scope}{item.project_key ? ` · ${item.project_key}` : ""}</Chip>
      <Chip>{item.kind}</Chip>
      {item.category && <Chip>{item.category}</Chip>}
      {item.tags?.map(tag => <span key={tag}>#{tag}</span>)}
      {offersPrompt(item.status) && <PromptChip enabled={item.prompt_enabled} />}
    </>}
    trailing={<><span className="tabular-nums">Revision {item.revision}</span><ArrowRight size={16} aria-hidden="true" /></>} />
}

function PromptChip({ enabled }: { enabled: boolean }) {
  if (enabled) return <Chip tone="done">prompt enabled</Chip>
  return <Chip tone="idle">prompt disabled</Chip>
}
