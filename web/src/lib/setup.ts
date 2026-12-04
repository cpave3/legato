import { apiFetch } from "./api"
import { okJSON } from "./responseBody"

// One thing on the setup checklist (service.SetupItem).
export interface SetupItem {
  id: string
  title: string
  done: boolean
  // Listed but not counted, such as a ticket tracker.
  optional?: boolean
  // The part of Settings that does it (#<settings>).
  settings?: string
}

// A "More setup" card: an optional feature (service.SetupFeature).
export interface SetupFeature {
  id: string
  title: string
  state: "on" | "off" | "needs"
  // What it needs, when state is "needs".
  detail?: string
  // Where it is set up in the web UI.
  link: string
  // Its page on the user site.
  docs: string
}

// The setup checklist (GET /api/setup, service.SetupStatus).
export interface SetupStatus {
  items: SetupItem[]
  done: number
  total: number
  dismissed: boolean
  show: boolean
  // The optional features, not counted; absent from an older server.
  more?: SetupFeature[]
}

// The chip's part of it, carried by /api/settings.
export interface SetupSummary {
  show: boolean
  done: number
  total: number
}


export async function fetchSetup(baseUrl: string): Promise<SetupStatus> {
  return okJSON<SetupStatus>(await apiFetch(baseUrl, "/api/setup"))
}

// setSetupDismissed hides the chip on every device of this Legato, or
// brings it back.
export async function setSetupDismissed(baseUrl: string, dismissed: boolean): Promise<SetupStatus> {
  return okJSON<SetupStatus>(await apiFetch(baseUrl, "/api/setup/dismissed", {
    method: "PUT",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ dismissed }),
  }))
}
