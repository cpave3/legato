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

function PluginRow({ plugin, busy, onToggle }: { plugin: Plugin; busy: boolean; onToggle: () => void }) {
  return (
    <FolderItemRow name={plugin.name} error={plugin.error} path={plugin.path} enabled={plugin.enabled} busy={busy} onToggle={onToggle} toggleLabel={`Use ${plugin.name}`}>
      <p className="mt-0.5 text-xs text-lw-text-2">{plugin.description}</p>
      <p className="mt-0.5 text-xs text-lw-faint">Adds the button {plugin.label} · {actionsInWords(plugin)}</p>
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
      description={<>Plugins from {folder}, one folder each with a PLUGIN.yaml. Each adds a button to an agent's view. A plugin runs an action only when you press something in its page.</>}>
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
