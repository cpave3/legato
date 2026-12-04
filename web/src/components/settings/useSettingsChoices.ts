import { useQuery } from "@tanstack/react-query"
import { fetchAdapters } from "../../lib/adapters"
import type { ConfigList, ConfigSetting } from "../../lib/configSettings"
import { queryKeys } from "../../lib/query"
import { pickerData, type PickerData } from "../../lib/settingPickers"
import { listSkills } from "../../lib/skills"
import { catalogQualifiedMeters, fetchSubscriptionUsage } from "../../lib/usage"

// usePickerData is what the pickers choose from: the agent tools and the
// skills, beside the lists (tiers, models, columns, workspaces).
export function usePickerData(baseUrl: string, lists: ConfigList[], registry: ConfigSetting[]): PickerData {
  const adapters = useQuery({ queryKey: queryKeys.adapters(baseUrl), queryFn: () => fetchAdapters(baseUrl), retry: false })
  const skills = useQuery({ queryKey: [baseUrl, "settings-skills"], queryFn: () => listSkills(baseUrl), retry: false })
  const usable = (skills.data?.skills ?? []).filter((sk) => !sk.error).map((sk) => sk.name)
  return pickerData(lists, registry, { adapters: adapters.data?.adapters ?? [], default: adapters.data?.default ?? "" }, usable)
}

// useUsageMeters are the meters the usage rule form offers, read while
// Usage is open. They come from the server's provider table, not a list here.
export function useUsageMeters(baseUrl: string, open: boolean): string[] {
  const usage = useQuery({
    queryKey: queryKeys.subscriptionUsage(baseUrl),
    queryFn: () => fetchSubscriptionUsage(baseUrl),
    enabled: open,
    retry: false,
    staleTime: 5 * 60_000,
  })
  return catalogQualifiedMeters(usage.data?.catalog)
}
