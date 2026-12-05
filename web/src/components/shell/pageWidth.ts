import { createContext, useContext } from "react"

// The width of a page's content column, by its archetype (DESIGN.md §
// Layout, Page archetypes): reading for an item's document, list for a
// list of items, wide for an overview of figures and tables, full for a
// workspace that uses the whole window (the board, a canvas).
//
// reading-aside is a detail page with a side panel: the reading column and
// the 25rem panel beside it, centred together.
export type PageWidth = "reading" | "list" | "wide" | "full" | "reading-aside"

export const pageWidths: Record<PageWidth, string> = {
  reading: "max-w-[960px]",
  list: "max-w-[1080px]",
  wide: "max-w-[1280px]",
  full: "",
  "reading-aside": "max-w-[calc(960px+25rem)]",
}

// The gutters every page keeps between its column and the window's edge:
// 16px on a phone, 24px from sm, 32px from lg. Past the column's width the
// gutters grow, so the column stays centred. A workspace, which uses the
// whole window, keeps 16px and 24px, as the board's columns do.
export const pageGutters = "px-4 sm:px-6 lg:px-8"
const workspaceGutters = "px-4 sm:px-6"

export function guttersFor(width: PageWidth): string {
  return width === "full" ? workspaceGutters : pageGutters
}

// The width the frame a component is in gives it: a PageHeader inside a
// ListPage takes the list's width without being told.
export const PageWidthContext = createContext<PageWidth>("full")

export function usePageWidth(): PageWidth {
  return useContext(PageWidthContext)
}
