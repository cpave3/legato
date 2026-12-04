import { useLocation, useNavigate } from "react-router-dom"
import { addressOf, selectionOf, type Selection } from "../../lib/workflowAddress"

export type SheetSelection = ReturnType<typeof useSheetSelection>

// useSheetSelection: the row the inspector edits is the page's address
// (#steps/review), so a reload and Back keep it. On a phone it is the
// inspector's sheet: a row opened is a new entry, which Back closes.
export function useSheetSelection(narrow: boolean) {
  const navigate = useNavigate()
  const location = useLocation()
  const sheetPushed = Boolean((location.state as { sheet?: boolean } | null)?.sheet)
  const select = (next: Selection | null, how?: { open?: boolean }) => {
    const hash = next ? `#${addressOf(next)}` : ""
    if (hash === location.hash) return
    const push = narrow && how?.open && next !== null
    navigate({ pathname: location.pathname, search: location.search, hash }, { replace: !push, state: push ? { sheet: true } : location.state })
  }
  const closeSheet = () => {
    if (sheetPushed) navigate(-1)
    else navigate({ pathname: location.pathname, search: location.search, hash: "" }, { replace: true })
  }
  return { selection: selectionOf(location.hash), select, closeSheet }
}
