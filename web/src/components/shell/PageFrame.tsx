import type { ReactNode, Ref } from "react"

import { cn } from "../../lib/utils"
import { guttersFor, pageWidths, PageWidthContext, type PageWidth } from "./pageWidth"


interface PageColumnProps {
  width?: PageWidth
  className?: string
  children?: ReactNode
}

// PageColumn is a page's content column: centred at its archetype's width,
// inside the page's gutters (DESIGN.md § Page archetypes).
export function PageColumn({ width = "list", className, children }: PageColumnProps) {
  return <div data-page-column={width} className={cn("mx-auto w-full min-w-0", pageWidths[width], guttersFor(width), className)}>{children}</div>
}

interface PageBodyProps extends PageColumnProps {
  // The scrolling region, for a page that moves its rows into view.
  scrollRef?: Ref<HTMLDivElement>
  // On the column: the space above and below the content.
  columnClassName?: string
}

// PageBody is the scrolling region under a page's header band, holding one
// column.
export function PageBody({ width = "list", className, columnClassName, scrollRef, children }: PageBodyProps) {
  return <div ref={scrollRef} data-page-body className={cn("min-h-0 flex-1 overflow-y-auto", className)}>
    <PageColumn width={width} className={cn("py-4 md:py-6", columnClassName)}>{children}</PageColumn>
  </div>
}

interface PageFrameProps {
  width: PageWidth
  // The page's PageHeader; it takes the frame's width.
  header: ReactNode
  children?: ReactNode
  // Dialogs, toasts and anything else that sits outside the column.
  overlays?: ReactNode
  scrollRef?: Ref<HTMLDivElement>
  columnClassName?: string
  className?: string
}

// PageFrame is a routed page: the header band, then the body scrolling under
// it on one centred column. The header's row sits on the same column, so the
// h1 and the content share one left edge.
export function PageFrame({ width, header, children, overlays, scrollRef, columnClassName, className }: PageFrameProps) {
  return <PageWidthContext.Provider value={width}>
    <div className={cn("flex h-full min-h-0 min-w-0 flex-1 flex-col overflow-hidden bg-lw-ground font-lw text-lw-text", className)}>
      {header}
      <PageBody width={width} scrollRef={scrollRef} columnClassName={columnClassName}>{children}</PageBody>
      {overlays}
    </div>
  </PageWidthContext.Provider>
}

type ArchetypeProps = Omit<PageFrameProps, "width">

// ListPage is the list archetype: rows of items in groups, on the list
// column, each opening its item's page.
export function ListPage(props: ArchetypeProps) {
  return <PageFrame width="list" {...props} />
}

interface DetailPageProps {
  header: ReactNode
  // Notices about the item (an error, an older revision), at the top of the
  // column above the document.
  notices?: ReactNode
  // A side panel that docks at the right from lg (feedback, questions); it
  // brings its own phone sheet.
  aside?: ReactNode
  // The column: reading unless the document is wider (a list of cards).
  width?: PageWidth
  children?: ReactNode
  overlays?: ReactNode
  columnClassName?: string
}

// DetailPage is the detail archetype: an item's document centred in the
// reading column. A side panel (feedback, questions) docks beside the
// column from lg, the two centred together, and the header's row spans
// both, so the h1 shares the document's left edge.
export function DetailPage({ header, notices, aside, width = "reading", children, overlays, columnClassName }: DetailPageProps) {
  const content = <>
    {notices && <div data-page-notices className="mb-4 flex flex-col gap-2 empty:hidden">{notices}</div>}
    {children}
  </>
  return <PageWidthContext.Provider value={aside ? "reading-aside" : width}>
    <div className="flex h-full min-h-0 min-w-0 flex-1 flex-col overflow-hidden bg-lw-ground font-lw text-lw-text">
      {header}
      {aside
        ? <div className={cn("mx-auto grid min-h-0 w-full flex-1 grid-cols-1 lg:grid-cols-[minmax(0,1fr)_25rem]", pageWidths["reading-aside"])}>
          <div data-page-body className="min-h-0 min-w-0 overflow-y-auto">
            <div data-page-column="reading" className={cn("w-full min-w-0 py-4 md:py-6", guttersFor("reading"), columnClassName)}>{content}</div>
          </div>
          {aside}
        </div>
        : <div data-page-body className="min-h-0 min-w-0 flex-1 overflow-y-auto">
          <PageColumn width={width} className={cn("py-4 md:py-6", columnClassName)}>{content}</PageColumn>
        </div>}
      {overlays}
    </div>
  </PageWidthContext.Provider>
}
