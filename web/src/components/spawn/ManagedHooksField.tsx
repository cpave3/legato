import { Checkbox } from "../ui/Checkbox"
import { fieldLabel } from "./styles"

// What the field shows: the hooks, which are on, and turning one on or off.
export interface ManagedHooksFieldChoice {
  hooks: { name: string; description?: string }[]
  isOn: (name: string) => boolean
  toggle: (name: string) => void
}

// The managed hooks the agent would be given, each a check row; unticking
// one starts this agent without it. Nothing when none would be.
export function ManagedHooksField({ choice }: { choice: ManagedHooksFieldChoice }) {
  if (choice.hooks.length === 0) return null
  return (
    <fieldset className="flex flex-col gap-1.5">
      <legend className={`${fieldLabel} mb-1.5`}>Managed hooks</legend>
      <div className="overflow-hidden rounded-md border border-lw-line-strong bg-lw-ground">
        {choice.hooks.map((hook) => (
          <Checkbox
            key={hook.name}
            ariaLabel={hook.name}
            checked={choice.isOn(hook.name)}
            onChange={() => choice.toggle(hook.name)}
            label={hook.name}
            sub={hook.description}
            layout="center"
            className="border-b border-lw-line px-3 last:border-b-0"
          />
        ))}
      </div>
    </fieldset>
  )
}
