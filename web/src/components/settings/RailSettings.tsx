import { useState } from "react"
import { useQueryClient } from "@tanstack/react-query"
import { Bot, CircleHelp, GitMerge, GitPullRequest, Hand, ListChecks, Settings2, ShieldCheck, Workflow, type LucideIcon } from "lucide-react"
import { setConfigSetting, type ConfigSetting } from "../../lib/configSettings"
import { queryKeys } from "../../lib/query"
import { SettingsRow, SettingsRows, Toggle } from "./SettingsUI"
import { SourceChip } from "./RegistrySettings"
import { SectionLabel } from "../ui/SectionLabel"

type RailSwitch = { group: string; title: string; description: string; icon: LucideIcon }

// What agents post for the operator with for_operator, by kind.
const fromAgents: RailSwitch[] = [
  { group: "actions", title: "Actions", description: "Something only you can do: a command, a test in a browser, a merge.", icon: Hand },
  { group: "questions", title: "Questions", description: "A question an agent asked you in plain words.", icon: CircleHelp },
]

const fromLegato: RailSwitch[] = [
  { group: "approvals", title: "Approvals", description: "Requests that hold an agent mid-turn, and paired instances' change sets.", icon: ShieldCheck },
  { group: "agents", title: "Agents", description: "Agents that ask you at their own prompt, and cards away that ask you.", icon: Bot },
  { group: "workflows", title: "Workflows", description: "Gates and manual steps, review briefs, reviews that stopped, stalls, triggers, and work tied to no card.", icon: Workflow },
  { group: "plans", title: "Plans", description: "Plans waiting for your decision.", icon: ListChecks },
  { group: "review", title: "Ready for review", description: "Cards a worker is done with, to bring home.", icon: GitPullRequest },
  { group: "merge", title: "Merge blockers", description: "Pull requests to merge or to review, and Argus's cases that need you.", icon: GitMerge },
  { group: "legato", title: "Legato", description: "Security incidents, a restart rolled back, and workers that cannot be reached or refuse this Legato.", icon: Settings2 },
]

// RailSettings switches what the Attention rail shows, one switch per kind
// of item (the web.rail.* settings, kept by Legato so every client agrees).
export function RailSettings({ baseUrl, settings }: { baseUrl: string; settings: ConfigSetting[] }) {
  const queryClient = useQueryClient()
  const [error, setError] = useState("")
  const [busy, setBusy] = useState("")
  const setting = (group: string) => settings.find((s) => s.key === `web.rail.${group}`)
  const flip = async (key: string, on: boolean) => {
    setBusy(key)
    setError("")
    try {
      await setConfigSetting(baseUrl, key, !on)
      await queryClient.invalidateQueries({ queryKey: queryKeys.configSettings(baseUrl) })
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : String(reason))
    } finally {
      setBusy("")
    }
  }
  const switches = (label: string, list: RailSwitch[]) => (
    <section role="group" aria-label={label} className="flex flex-col gap-2">
      <SectionLabel as="h4">{label}</SectionLabel>
      <SettingsRows>
        {list.map((item) => {
          const current = setting(item.group)
          if (!current) return null
          const on = current.value === true
          return (
            <div key={item.group} id={`setting-${current.key}`} tabIndex={-1} className="scroll-mt-40">
              <SettingsRow icon={item.icon} title={item.title} description={item.description}
                chip={<SourceChip setting={current} />}
                control={<Toggle label={item.title} on={on} disabled={current.pinned || busy === current.key} onChange={() => void flip(current.key, on)} />} />
            </div>
          )
        })}
      </SettingsRows>
    </section>
  )
  if (!settings.some((s) => s.key.startsWith("web.rail."))) return null
  return (
    <div id="needs-you-rail" className="flex flex-col gap-3">
      <p className="text-body-dense text-lw-text-2">What Attention, the rail on the right of every page, shows: what agents ask now first, then the decisions of your work as Mission Control ranks them, then alerts. A kind switched off here is off the rail only: Mission Control and the list of every item still have it.</p>
      <div className="grid gap-4 lg:grid-cols-2">
        {switches("From agents", fromAgents)}
        {switches("From Legato", fromLegato)}
      </div>
      {error && <p role="alert" className="text-xs text-lw-error">{error}</p>}
    </div>
  )
}
