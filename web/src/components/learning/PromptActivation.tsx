import type { Learning } from "../../lib/learning"
import { Button } from "../ui/Button"
import { InlineNotice } from "../ui/InlineNotice"
import { promptReach } from "./learningParts"

interface PromptActivationProps {
  learning: Learning
  disabled: boolean
  onToggle: (enabled: boolean) => void
}

// PromptActivation switches an accepted learning in or out of new agents'
// prompts.
export function PromptActivation({ learning, disabled, onToggle }: PromptActivationProps) {
  return <section aria-label="Agent prompt activation" className="space-y-3 rounded-xl border border-lw-line bg-lw-surface p-4">
    <div className="flex items-center justify-between gap-4">
      <div>
        <h2 className="m-0 text-base font-semibold text-lw-text">Agent prompt activation</h2>
        <p className="m-0 mt-1 text-sm text-lw-text-2">{promptReach(learning)} Existing sessions are unchanged.</p>
      </div>
      <Button variant={learning.prompt_enabled ? "primary" : "outline"} type="button" role="switch" aria-checked={learning.prompt_enabled} disabled={disabled} onClick={() => onToggle(!learning.prompt_enabled)}>{learning.prompt_enabled ? "Enabled" : "Disabled"}</Button>
    </div>
    {!learning.prompt_decided && <InlineNotice variant="warning">Newly accepted learnings start disabled. Choose whether to enable this one.</InlineNotice>}
  </section>
}
