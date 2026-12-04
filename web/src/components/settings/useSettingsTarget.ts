import { useEffect, useState, type RefObject } from "react"
import { useLocation } from "react-router-dom"
import type { ConfigSetting } from "../../lib/configSettings"
import { findSection, settingsDestination } from "../../lib/settingsCatalog"
import { focusTarget, fragmentTarget, openSectionId } from "./settingsPageParts"

// openAt focuses what the fragment names, clear of the sticky header. A
// whole section opens at the top of the page, with Back and its group
// links, so it is given the page's scroller; anything else is scrolled to.
function openAt(element: HTMLElement, header: HTMLElement | null, page: HTMLElement | null | undefined) {
  element.tabIndex = -1
  element.style.scrollMarginTop = `${(header?.getBoundingClientRect().height ?? 0) + 16}px`
  element.focus({ preventScroll: true })
  if (page === undefined) element.scrollIntoView?.({ block: "start" })
  else page?.scrollTo?.({ top: 0 })
}

// useSettingsTarget opens the page at what the fragment names: a row, a
// card, a group, or the section. The element may draw later (lists load
// after the registry), so it is looked for again as the page changes.
export function useSettingsTarget({ registry, fileOnly, wide, baseUrl, scroller, header }: {
  registry: ConfigSetting[]
  fileOnly: string[]
  wide: boolean
  baseUrl: string
  scroller: RefObject<HTMLDivElement | null>
  header: RefObject<HTMLElement | null>
}) {
  const { hash, key: revision } = useLocation()
  const target = fragmentTarget(hash)
  const destination = settingsDestination(target, registry, fileOnly)
  const currentId = openSectionId(destination, target, wide)
  const [found, setFound] = useState(true)
  const focusId = focusTarget(destination, target)
  const wholeSection = focusId === `section-${destination?.section}`

  useEffect(() => {
    if (!target) return
    let focused = false
    const resolve = () => {
      const element = document.getElementById(focusId)
      setFound(Boolean(element))
      if (!element || focused) return
      openAt(element, header.current, wholeSection ? scroller.current : undefined)
      focused = true
    }
    resolve()
    const observer = new MutationObserver(resolve)
    if (scroller.current) observer.observe(scroller.current, { childList: true, subtree: true })
    return () => observer.disconnect()
  }, [target, focusId, wholeSection, baseUrl, revision, header, scroller])

  return {
    target,
    destination,
    currentId,
    current: findSection(currentId),
    // The fragment names nothing this server draws.
    unavailable: target !== "" && (!destination || !found),
  }
}
