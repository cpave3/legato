// pageInFront says whether this Legato page is the window the operator has in
// front of them: shown, and with the focus.
export function pageInFront(): boolean {
  return !document.hidden && document.hasFocus()
}
