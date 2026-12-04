// What the Settings page reads from the registry and the fragment: pure,
// so the nav, the header and the open section read them the same way.
import type { ConfigList, ConfigSetting } from "../../lib/configSettings"
import { groupElementId, groupHasContent, leadGroup, sectionGroups, type Destination, type SettingsSection } from "../../lib/settingsCatalog"
import { searchEntries } from "../../lib/settingsSearch"

// The state a section shows beside its name in the nav.
export interface SectionState { label?: string; on?: boolean; dot?: string; count?: number }

// Features with a switch of their own show On or Off.
const featureSwitches: Record<string, string> = {
  sandbox: "agents.sandbox.enabled",
  swarms: "swarm.enabled",
  "review-passes": "review_passes.enabled",
}

export function sectionStates(registry: ConfigSetting[], noDevice: boolean, waiting: number): Record<string, SectionState> {
  const states: Record<string, SectionState> = {}
  for (const [section, key] of Object.entries(featureSwitches)) {
    const setting = registry.find((s) => s.key === key)
    if (setting) states[section] = { on: setting.value === true, label: setting.value === true ? "On" : "Off" }
  }
  if (noDevice) states.security = { dot: "No approval device" }
  if (waiting > 0) states.system = { count: waiting, label: `${waiting} waiting` }
  return states
}

export type SettingsCatalogData = { file_only?: string[]; file_only_values?: Record<string, string> } | undefined

// catalogEntries is what search looks through. It reads the queries' data,
// which keeps its identity until a refetch, so a memo keyed on it holds;
// the page's fileOnly and lists are new each render while there is none.
export function catalogEntries(registry: ConfigSetting[], catalog: SettingsCatalogData, lists: ConfigList[] | undefined, hotReload: boolean) {
  return searchEntries(registry, catalog?.file_only ?? [], catalog?.file_only_values ?? {}, lists ?? [], hotReload)
}

// fragmentTarget is what the fragment names, decoded.
export function fragmentTarget(hash: string): string {
  const target = hash.slice(1)
  // codeeval-ignore lost-errors/error-to-success: an invalid fragment stays as typed, and the unavailable-target notice shows it
  try { return decodeURIComponent(target) } catch { return target }
}

// openSectionId is the section the page shows. With no fragment, a wide
// screen opens at Appearance; a phone's /settings is the list of sections.
export function openSectionId(destination: Destination | undefined, target: string, wide: boolean): string {
  if (destination) return destination.section
  return !target && wide ? "appearance" : ""
}

// focusTarget is the element a destination opens at: a row, a card, a
// group, or the section. A fragment the catalog does not know is looked
// for as it is.
export function focusTarget(destination: Destination | undefined, target: string): string {
  if (!destination) return target
  if (destination.element !== undefined) return destination.element
  if (destination.group) return groupElementId(destination.section, destination.group)
  return `section-${destination.section}`
}

// openGroups are the groups of the open section that the nav links to:
// those with something to draw, the feature's own switch left out.
export function openGroups(section: SettingsSection | undefined, content: { settings: ConfigSetting[]; fileOnly: string[]; lists: ConfigList[]; cardIds: string[] }): string[] {
  if (!section || section.href) return []
  return sectionGroups(section, content.settings).filter((g) => g !== leadGroup && groupHasContent(section.id, g, content))
}

// serverName is what the header calls the server in use.
export function serverName(servers: { name: string; url: string }[], baseUrl: string): string {
  return servers.find((s) => s.url === baseUrl)?.name ?? (baseUrl || "Local")
}
