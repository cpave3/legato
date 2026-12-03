import { useEffect, useLayoutEffect, useRef } from "react"

// useWindowKeys calls onKey with each plain key pressed on the page while
// nothing is being typed (a checkbox aside) and no dialog or menu is open:
// the review pages' J/K and action keys. onKey returns true when it took
// the key, which is then kept from the browser.
export function useWindowKeys(onKey: (key: string) => boolean) {
  const latest = useRef(onKey)
  useLayoutEffect(() => { latest.current = onKey })
  useEffect(() => {
    function listen(event: KeyboardEvent) {
      if (event.defaultPrevented || event.metaKey || event.ctrlKey || event.altKey) return
      if (typing(event.target as HTMLElement | null)) return
      if (document.querySelector('[role="dialog"],[role="menu"]')) return
      if (latest.current(event.key)) event.preventDefault()
    }
    window.addEventListener("keydown", listen)
    return () => window.removeEventListener("keydown", listen)
  }, [])
}

function typing(el: HTMLElement | null): boolean {
  if (!el) return false
  if (el.tagName === "INPUT") return (el as HTMLInputElement).type !== "checkbox"
  return el.tagName === "TEXTAREA" || el.tagName === "SELECT" || el.isContentEditable
}
