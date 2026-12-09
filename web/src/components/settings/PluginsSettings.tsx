import { useCallback } from "react"
import { Puzzle } from "lucide-react"
import { SettingsCard } from "./SettingsUI"
import { HostRequirements } from "./HostRequirements"
import { FolderItemRow } from "./FolderItemRow"
import { listPlugins, setPluginEnabled, type Plugin } from "../../lib/plugins"
import { useFolderToggles } from "./useFolderToggles"

function actionsInWords({ actions }: Plugin): string {
  if (actions.length === 0) return "no actions"
  return `actions: ${actions.map((action) => `${action.name} (${action.timeout} s)`).join(", ")}`
}

// What a plugin adds: its menu entries and its tools for agents.
function addsInWords(plugin: Plugin): string {
  const entries = plugin.entries ?? (plugin.label ? [{ label: plugin.label }] : [])
  const parts: string[] = []
  if (entries.length > 0) parts.push(`Adds ${entries.length === 1 ? "the menu entry" : "the menu entries"} ${entries.map((entry) => entry.label).join(", ")}`)
  const tools = plugin.tools ?? []
  if (tools.length > 0) parts.push(`${parts.length > 0 ? "the" : "Adds the"} ${tools.length === 1 ? "tool" : "tools"} ${tools.map((tool) => `${tool.name} (${tool.handler})`).join(", ")}`)
  return parts.join(" and ")
}

function PluginRow({ plugin, busy, onToggle }: { plugin: Plugin; busy: boolean; onToggle: () => void }) {
  return (
    <FolderItemRow name={plugin.name} error={plugin.error} path={plugin.path} enabled={plugin.enabled} busy={busy} onToggle={onToggle} toggleLabel={`Use ${plugin.name}`}>
      {(plugin.builtin || plugin.overrides_builtin) && (
        <p className="mt-0.5 text-xs text-lw-text-2">
          {plugin.builtin ? <span className="rounded-sm bg-lw-raised px-1.5 text-lw-text">Built in</span> : null}
          {plugin.builtin ? " Ships with Legato and starts off." : "Hides the built-in plugin of the same name."}
        </p>
      )}
      <p className="mt-0.5 text-xs text-lw-text-2">{plugin.description}</p>
      <p className="mt-0.5 text-xs text-lw-faint">{addsInWords(plugin)} · {actionsInWords(plugin)}</p>
      <HostRequirements of={plugin.name} requirements={plugin.requirements} missing="Its actions do not run until what is missing is there." />
    </FolderItemRow>
  )
}

// PluginsSettings lists the plugins in Legato's plugins folder and turns each
// on or off. Plugins are added, changed and removed in the folder itself.
export function PluginsSettings({ baseUrl }: { baseUrl: string }) {
  const read = useCallback(async () => {
    const { dir, plugins } = await listPlugins(baseUrl)
    return { dir, items: plugins }
  }, [baseUrl])
  const save = useCallback((name: string, enabled: boolean) => setPluginEnabled(baseUrl, name, enabled), [baseUrl])
  const { list, busy, error, toggle } = useFolderToggles<Plugin>(read, save)

  const folder = list?.dir ? <code className="font-lw-mono text-lw-text">{list.dir}</code> : "the plugins folder"

  return (
    <SettingsCard id="plugins" icon={Puzzle} title="Plugins"
      description={<>Plugins from {folder}, one folder each with a PLUGIN.yaml, and those built into Legato, which start off. A plugin adds entries to the Plugins menu of an agent's view, and tools that agents can call. Its page runs an action only when you press something in it. Only turn on plugins you trust: a tool's description is shown to every agent, so a plugin can steer what agents do.</>}>
      <div className="flex flex-col gap-3">
        {error && <p role="alert" className="text-sm text-lw-error">{error}</p>}
        {list && list.items.length === 0 && (
          <p className="text-sm text-lw-text-2">No plugins yet. Add a folder with a PLUGIN.yaml to {folder}.</p>
        )}
        {list && list.items.length > 0 && (
          <ul className="divide-y divide-lw-line overflow-hidden rounded-lg border border-lw-line">
            {list.items.map((plugin) => <PluginRow key={plugin.name} plugin={plugin} busy={busy === plugin.name} onToggle={() => void toggle(plugin.name, !plugin.enabled)} />)}
          </ul>
        )}
      </div>
    </SettingsCard>
  )
}
