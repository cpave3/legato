import { useState } from "react"
import { useQueryClient } from "@tanstack/react-query"
import { Bot, Eye, BellRing, CircleHelp, GitMerge, GitPullRequest, Hand, ListChecks, Settings2, ShieldCheck, Workflow, type LucideIcon } from "lucide-react"
import { setConfigSetting, type ConfigSetting } from "../../lib/configSettings"
import { queryKeys } from "../../lib/query"
import { SettingsRow, SettingsRows, Toggle } from "./SettingsUI"
import { RegistrySettingRow, SourceChip } from "./RegistrySettings"
import { useAutoOpen, writeAutoOpen, type AutoOpen } from "../../lib/railAutoOpen"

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
  // When the phone's sheet opens by itself: kept in this browser.
  const autoOpen = useAutoOpen(baseUrl)
  const flipDevice = (key: keyof AutoOpen) => writeAutoOpen(baseUrl, { ...autoOpen, [key]: !autoOpen[key] })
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
      <h4 className="font-lw-mono text-[10.5px] uppercase tracking-wider text-lw-text-2">{label}</h4>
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
  // How long the phone's sheet, which opens by itself, stays closed.
  const snooze = settings.find((s) => s.key === "web.rail.snooze")
  return (
    <div id="needs-you-rail" className="flex flex-col gap-3">
      <p className="text-[13px] text-lw-text-2">What Attention, the rail on the right of every page, shows: what agents ask now first, then the decisions of your work as Mission Control ranks them, then alerts. A kind switched off here is off the rail only: Mission Control and the list of every item still have it.</p>
      <div className="grid gap-4 lg:grid-cols-2">
        {switches("From agents", fromAgents)}
        {switches("From Legato", fromLegato)}
      </div>
      <section role="group" aria-label="On a phone" className="flex flex-col gap-2">
        <h4 className="font-lw-mono text-[10.5px] uppercase tracking-wider text-lw-text-2">On a phone</h4>
        <p className="text-[13px] text-lw-text-2">The rail is a sheet that opens by itself when something waits. It never opens while you type, in focus mode or on the list of every item.</p>
        {snooze && <SettingsRows><RegistrySettingRow setting={snooze} baseUrl={baseUrl} /></SettingsRows>}
        <p className="text-[13px] text-lw-text-2">These two apply to this device only, and each phone or browser keeps its own:</p>
        <SettingsRows>
          <SettingsRow icon={Eye} title="For the agent in view" browser
            description="An approval, question, plan, gate or stopped review from the agent whose page you have open opens the sheet too."
            control={<Toggle label="For the agent in view" on={autoOpen.agentInView} onChange={() => flipDevice("agentInView")} />} />
          <SettingsRow icon={BellRing} title="For items that don't hold work" browser
            description="A pull request to merge or to review, an alert and the like open the sheet. Off, only approvals, questions, plans, gates and stopped reviews do."
            control={<Toggle label="For items that don't hold work" on={autoOpen.everything} onChange={() => flipDevice("everything")} />} />
        </SettingsRows>
      </section>
      {error && <p role="alert" className="text-xs text-lw-error">{error}</p>}
    </div>
  )
}
