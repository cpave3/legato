import { useEffect, useLayoutEffect, useRef } from "react"

const typingIn = (target: EventTarget | null): boolean => {
  const element = target as HTMLElement | null
  return Boolean(element && (["INPUT", "TEXTAREA", "SELECT"].includes(element.tagName) || element.isContentEditable))
}

// Mod-s saves anywhere; y switches between Visual and YAML outside text
// fields.
function editorKey(event: KeyboardEvent): "save" | "toggle" | null {
  if ((event.metaKey || event.ctrlKey) && !event.altKey && event.key.toLowerCase() === "s") return "save"
  if (event.metaKey || event.ctrlKey || event.altKey || event.key !== "y" || typingIn(event.target)) return null
  return "toggle"
}

export function useEditorKeys(actions: { save: () => void; canSave: boolean; toggle: () => void }) {
  const keys = useRef(actions)
  useLayoutEffect(() => { keys.current = actions })
  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      const key = editorKey(event)
      if (key) event.preventDefault()
      if (key === "save" && keys.current.canSave) keys.current.save()
      if (key === "toggle") keys.current.toggle()
    }
    window.addEventListener("keydown", onKey)
    return () => window.removeEventListener("keydown", onKey)
  }, [])
}
