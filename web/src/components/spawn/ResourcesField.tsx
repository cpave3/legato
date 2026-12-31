import { Checkbox } from "../ui/Checkbox"
import { fieldLabel } from "./styles"
import type { ResourceChoice } from "./useResources"

// The resources to give the agent, as check rows in one panel divided by
// hairlines. A row names its paths in its sub-line, and says write when
// any path is writable.
export function ResourcesField({ choice }: { choice: ResourceChoice }) {
  return (
    <fieldset className="flex flex-col gap-1.5">
      <legend className={`${fieldLabel} mb-1.5`}>Resources</legend>
      <div className="overflow-hidden rounded-md border border-lw-line-strong bg-lw-ground">
        {choice.resources.map((resource) => {
          const on = choice.picked.includes(resource.name)
          return (
            <Checkbox
              key={resource.name}
              ariaLabel={resource.name}
              checked={on}
              onChange={() => choice.toggle(resource.name)}
              label={resource.name}
              sub={`${resource.paths.some((p) => p.access === "write") ? "Write" : "Read"} access · ${resource.paths.length} path${resource.paths.length === 1 ? "" : "s"}`}
              layout="center"
              className="border-b border-lw-line px-3 last:border-b-0"
            />
          )
        })}
      </div>
    </fieldset>
  )
}
