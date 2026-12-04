import type { Learning } from "../../lib/learning"
import { Button } from "../ui/Button"
import { promptReach } from "./learningParts"

interface PromptActivationProps {
  learning: Learning
  disabled: boolean
  onToggle: (enabled: boolean) => void
}

// PromptActivation switches an accepted learning in or out of new agents'
// prompts.
export function PromptActivation({ learning, disabled, onToggle }: PromptActivationProps) {
  return <section className="space-y-3 rounded-xl border border-indigo-900/60 bg-indigo-950/20 p-4">
    <div className="flex items-center justify-between gap-4">
      <div>
        <h2 className="font-medium">Agent prompt activation</h2>
        <p className="mt-1 text-sm text-zinc-400">{promptReach(learning)} Existing sessions are unchanged.</p>
      </div>
      <Button variant={learning.prompt_enabled ? "success" : "secondary"} type="button" role="switch" aria-checked={learning.prompt_enabled} disabled={disabled} onClick={() => onToggle(!learning.prompt_enabled)}>{learning.prompt_enabled ? "Enabled" : "Disabled"}</Button>
    </div>
    {!learning.prompt_decided && <p className="text-xs text-amber-300">Newly accepted learnings start disabled. Choose whether to enable this one.</p>}
  </section>
}
