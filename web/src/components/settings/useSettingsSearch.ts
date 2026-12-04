import { useEffect, useMemo, useRef, useState, type KeyboardEvent } from "react"
import { useNavigate } from "react-router-dom"
import type { ConfigList, ConfigSetting } from "../../lib/configSettings"
import { search as searchSettings } from "../../lib/settingsSearch"
import { catalogEntries, type SettingsCatalogData } from "./settingsPageParts"

// isField says a key was typed into a field, where `/` is text and not
// the search shortcut.
function isField(target: EventTarget | null): boolean {
  const element = target as HTMLElement | null
  if (!element) return false
  return ["INPUT", "TEXTAREA", "SELECT"].includes(element.tagName) || element.isContentEditable
}

// useSettingsSearch is the page's search: the query, what it found, the
// result the arrow keys are on, and `/` to focus the box from anywhere.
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

  useEffect(() => {
    const onKey = (e: globalThis.KeyboardEvent) => {
      if (e.key !== "/" || e.metaKey || e.ctrlKey || e.altKey || isField(e.target)) return
      e.preventDefault()
      box.current?.focus()
    }
    window.addEventListener("keydown", onKey)
    return () => window.removeEventListener("keydown", onKey)
  }, [])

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
