import type { ReactNode } from "react"
import { Link } from "react-router-dom"
import { ArrowLeft } from "lucide-react"
import { ItemHeading } from "../shell/ItemHeading"
import { PageHeader } from "../shell/PageHeader"

export type BackLink = { to: string; label: string }

// WorkflowItemHeader is the band of a page about one workflow, run or file
// (DESIGN.md § Layout, an item's page): the h1 is the rail word,
// Workflows; under it the way back, the item's name as an h2 and a line of
// facts. The item's actions are the band's. Without a title (a page
// that found no item) the band has only the way back.
export function WorkflowItemHeader({ back, title, facts, actions }: { back: BackLink; title?: string; facts?: ReactNode; actions?: ReactNode }) {
  return <PageHeader title="Workflows" actions={actions} tabs={title
    ? <ItemHeading back={back} title={title} meta={facts} />
    : <Link to={back.to} className="mb-3 inline-flex min-h-6 items-center gap-1 text-xs text-lw-text-2 hover:text-lw-text"><ArrowLeft size={14} aria-hidden="true" />{back.label}</Link>} />
}
