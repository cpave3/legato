import { apiFetch } from "./api"
import { okJSON } from "./responseBody"

// The hook, plugin or skill of CodeEval as linked into Legato's folders
// (service.CodeEvalPart).
export interface CodeEvalPart {
  name: "hook" | "plugin" | "skill"
  path: string
  target: string
  // linked: Legato's link; missing; manual: something else is there;
  // absent: the version in use has none.
  state: "linked" | "missing" | "manual" | "absent"
  leads?: string
}

// Where CodeEval stands on this server (GET /api/codeeval,
// service.CodeEvalStatus).
export interface CodeEvalStatus {
  state: "missing" | "managed" | "manual" | "pinned" | "unsupported"
  mode: "auto" | "ask" | "off"
  platform: string
  root: string
  path?: string
  version?: string
  latest?: string
  latest_url?: string
  available: boolean
  checked_at?: string
  check_error?: string
  error?: string
  error_version?: string
  error_at?: string
  previous?: string
  can_rollback: boolean
  held?: string
  pinned?: string
  installing: boolean
  installed_at?: string
  // What was put there by hand, one line each.
  manual?: string[]
  parts: CodeEvalPart[]
}

export function getCodeEval(baseUrl: string): Promise<CodeEvalStatus> {
  return apiFetch(baseUrl, "/api/codeeval").then(okJSON<CodeEvalStatus>)
}

// post runs an action and returns the status it answers with: an install
// answers at once, already installing.
async function post(baseUrl: string, path: string, body?: unknown): Promise<CodeEvalStatus> {
  const response = await apiFetch(baseUrl, path, {
    method: "POST",
    ...(body === undefined ? {} : { headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) }),
  })
  return okJSON<CodeEvalStatus>(response)
}

export const checkCodeEval = (baseUrl: string) => post(baseUrl, "/api/codeeval/check")
// installCodeEval starts installing the latest release (or version); the
// status says how it goes.
export const installCodeEval = (baseUrl: string, version?: string) => post(baseUrl, "/api/codeeval/install", version ? { version } : {})
// manageCodeEval lets Legato manage a CodeEval installed by hand.
export const manageCodeEval = (baseUrl: string) => post(baseUrl, "/api/codeeval/manage")
export const rollbackCodeEval = (baseUrl: string) => post(baseUrl, "/api/codeeval/rollback")
export const unpinCodeEval = (baseUrl: string) => post(baseUrl, "/api/codeeval/unpin")
