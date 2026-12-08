import { useMemo, useRef, useState, type KeyboardEvent } from "react"
import { useNavigate } from "react-router-dom"
import type { ConfigList, ConfigSetting } from "../../lib/configSettings"
import { search as searchSettings } from "../../lib/settingsSearch"
import { catalogEntries, type SettingsCatalogData } from "./settingsPageParts"

// useSettingsSearch is the page's inline search: the query, what it found,
// and keyboard navigation inside the box. Global `/` belongs to the command
// palette so `/` behaves uniformly on every route.
export function useSettingsSearch({ registry, catalog, lists, hotReload }: {
  registry: ConfigSetting[]; catalog: SettingsCatalogData; lists: ConfigList[] | undefined; hotReload: boolean
}) {
  const [query, setQuery] = useState("")
  const [active, setActive] = useState(0)
  const box = useRef<HTMLInputElement>(null)
  const navigate = useNavigate()
  const found = useMemo(() => searchSettings(catalogEntries(registry, catalog, lists, hotReload), query),
    [registry, catalog, lists, hotReload, query])
  const flat = found.groups.flatMap((g) => g.results)
  const change = (value: string) => { setQuery(value); setActive(0) }
  const clear = () => change("")

  const onKeyDown = (e: KeyboardEvent<HTMLInputElement>) => {
    switch (e.key) {
      case "ArrowDown":
        if (!flat.length) return
        e.preventDefault()
        setActive((a) => Math.min(a + 1, flat.length - 1))
        return
      case "ArrowUp":
        if (!flat.length) return
        e.preventDefault()
        setActive((a) => Math.max(a - 1, 0))
        return
      case "Enter": {
        const result = flat[active]
        if (!result) return
        e.preventDefault()
        clear()
        navigate(`#${result.id}`)
        return
      }
      case "Escape":
        e.preventDefault()
        clear()
    }
  }

  return { query, searching: query.trim() !== "", found, active, box, change, clear, onKeyDown }
}
