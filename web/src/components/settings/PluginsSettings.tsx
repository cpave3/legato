import { useCallback } from "react"
import { Puzzle } from "lucide-react"
import { SettingsCard } from "./SettingsUI"
import { FolderItemRow } from "./FolderItemRow"
import { listPlugins, setPluginEnabled, type Plugin } from "../../lib/plugins"
import { useFolderToggles } from "./useFolderToggles"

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
            {list.items.map((plugin) => (
              <FolderItemRow key={plugin.name} name={plugin.name} error={plugin.error} path={plugin.path} enabled={plugin.enabled}
                busy={busy === plugin.name} onToggle={() => void toggle(plugin.name, !plugin.enabled)} toggleLabel={`Use ${plugin.name}`}>
                <p className="mt-0.5 text-xs text-lw-text-2">{plugin.description}</p>
                <p className="mt-0.5 text-xs text-lw-faint">
                  Adds the button {plugin.label} · {plugin.actions.length === 0 ? "no actions" : `actions: ${plugin.actions.map((action) => `${action.name} (${action.timeout} s)`).join(", ")}`}
                </p>
                {plugin.requirements.length > 0 && (
                  <ul aria-label={`What ${plugin.name} requires`} className="mt-1 flex flex-col gap-0.5 text-xs">
                    {plugin.requirements.map((need) => (
                      <li key={`${need.kind}:${need.name}`} className="flex flex-wrap items-baseline gap-x-1.5 text-lw-faint">
                        <span>Requires {need.kind}</span>
                        <span className="min-w-0 break-all font-lw-mono text-lw-text-2">{need.path ?? need.name}</span>
                        <span className={need.met ? "text-lw-faint" : "text-lw-error"}>{need.met ? "found" : "missing"}</span>
                      </li>
                    ))}
                  </ul>
                )}
                {plugin.requirements.some((need) => !need.met) && <p className="mt-0.5 text-xs text-lw-error">Its actions do not run until what is missing is there.</p>}
              </FolderItemRow>
            ))}
          </ul>
        )}
      </div>
    </SettingsCard>
  )
}
