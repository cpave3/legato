import { useState } from "react"
import type { EditorMode } from "./EditorLayouts"

const MODE_KEY = "legato:workflow-editor-mode"

function storedMode(): EditorMode {
  // codeeval-ignore lost-errors/error-to-success: storage can throw (a private window, blocked site data); Visual is the default then
  try { return localStorage.getItem(MODE_KEY) === "yaml" ? "yaml" : "visual" } catch { return "visual" }
}

// useEditorMode is Visual or YAML, remembered in this browser.
export function useEditorMode() {
  const [editorMode, setEditorMode] = useState<EditorMode>(storedMode)
  const switchMode = (next: EditorMode) => {
    setEditorMode(next)
    // codeeval-ignore lost-errors/empty-handler: storage can throw; the choice is then only not remembered
    try { localStorage.setItem(MODE_KEY, next) } catch { /* only remembered where storage works */ }
  }
  const toggleMode = () => switchMode(editorMode === "yaml" ? "visual" : "yaml")
  return { editorMode, switchMode, toggleMode }
}
