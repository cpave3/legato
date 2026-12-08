function isEditableTarget(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) return false
  if (["INPUT", "TEXTAREA", "SELECT"].includes(target.tagName)) return true
  return target.isContentEditable || target.closest('[contenteditable]:not([contenteditable="false"])') !== null
}

function isTerminalTarget(target: EventTarget | null): boolean {
  return target instanceof HTMLElement && target.closest(".xterm") !== null
}

function isEditorTarget(target: EventTarget | null): boolean {
  return target instanceof HTMLElement && target.closest(".cm-editor") !== null
}

// shouldOpenCommandPalette decides whether a keydown event should open the
// global command palette:
// - `/` opens from any non-editable surface (never inside inputs, textareas,
//   selects, contenteditable, CodeMirror, or xterm) when no modal is open.
// - `Cmd+K` / `Ctrl+K` opens as a secondary alias anywhere outside xterm
//   (preserving terminal kill-line Ctrl+K) when no modal is open.
export function shouldOpenCommandPalette(event: KeyboardEvent, hasOpenModal: boolean): boolean {
  if (event.defaultPrevented || event.repeat || hasOpenModal) return false

  if (event.key === "/" && !event.ctrlKey && !event.metaKey && !event.altKey) {
    if (isEditableTarget(event.target) || isTerminalTarget(event.target) || isEditorTarget(event.target)) return false
    return true
  }

  if (event.key.toLowerCase() === "k" && (event.metaKey || event.ctrlKey) && !event.altKey && !event.shiftKey) {
    if (isTerminalTarget(event.target)) return false
    return true
  }

  return false
}
