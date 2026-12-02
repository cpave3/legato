import type { ManagedHookRequirement } from "../../lib/managedHooks"

// HostRequirements is what a hook or a plugin needs from the host, each found
// or missing; missing says what that means.
export function HostRequirements({ of, requirements, missing }: { of: string; requirements: ManagedHookRequirement[]; missing: string }) {
  if (requirements.length === 0) return null
  return (
    <div className="mt-1.5 text-xs">
      <ul aria-label={`What ${of} requires`} className="flex flex-col gap-0.5">
        {requirements.map((need) => (
          <li key={`${need.kind}:${need.name}`} className="flex flex-wrap items-baseline gap-x-1.5 text-lw-faint">
            <span>Requires {need.kind}</span>
            <span className="min-w-0 break-all font-lw-mono text-lw-text-2">{need.path ?? need.name}</span>
            <span className={need.met ? "text-lw-faint" : "text-lw-error"}>{need.met ? "found" : "missing"}</span>
          </li>
        ))}
      </ul>
      {requirements.some((need) => !need.met) && <p className="mt-0.5 text-lw-error">{missing}</p>}
      {requirements.some((need) => need.kind === "resource") && (
        <p className="mt-0.5 text-lw-needs">resources in HOOK.yaml is deprecated: name the files under requires.paths.</p>
      )}
    </div>
  )
}
