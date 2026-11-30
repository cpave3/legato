// The managed hooks a workflow turns off for its agents (LEG-727): a step's
// hooks_off and the workflow's managed_hooks.off are all, a list of names,
// or, on a step, a reference.
import { keyValueText } from "./workflowGraph"

// hooksOffText is the value as text to edit: names with commas.
export function hooksOffText(value: unknown): string {
  if (Array.isArray(value)) return value.map(String).join(", ")
  return typeof value === "string" ? value : ""
}

// hooksOffValue is what edited text writes: all, a reference as it is, the
// names, or nothing.
export function hooksOffValue(text: string): string | string[] | undefined {
  const trimmed = text.trim()
  if (trimmed === "") return undefined
  if (trimmed === "all" || trimmed.includes("${{")) return trimmed
  const names = trimmed.split(",").map((name) => name.trim()).filter((name) => name !== "")
  return names.length > 0 ? [...new Set(names)] : undefined
}

// hooksOffLabel says it in words; "" when nothing is off.
export function hooksOffLabel(value: unknown): string {
  if (value === "all" || (Array.isArray(value) && value.includes("all"))) return "managed hooks off"
  const text = keyValueText(hooksOffText(value))
  return text ? `hooks off: ${text}` : ""
}
