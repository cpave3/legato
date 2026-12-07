import { AlertTriangle, CircleCheck, CircleX } from "lucide-react"
import type { EvalDiagnostic, EvalSummary } from "../../lib/evals"
import { sourceLabel } from "../../lib/workflowView"
import { Chip } from "../ui/Chip"
import { ListRow, ListRows, ListSection } from "../shell/ListParts"

const plural = (n: number, word: string) => `${n} ${word}${n === 1 ? "" : "s"}`

// EvalState is an eval's state chip: it loads, or how many problems stop
// it, with its warnings beside.
function EvalState({ item }: { item: EvalSummary }) {
  if (!item.valid) return <Chip tone="error" icon={CircleX}>{item.errors.length > 0 ? plural(item.errors.length, "error") : "Does not load"}</Chip>
  if (item.warnings.length > 0) return <Chip tone="needs" icon={AlertTriangle}>{plural(item.warnings.length, "warning")}</Chip>
  return <Chip tone="done" icon={CircleCheck}>Loads</Chip>
}

const kinds = { live: "Live", pure: "Pure" }
const modes = { rotate: "Rotate", shadow: "Shadow" }

// Subject names what the eval measures: its workflow and the step
// variants change, or a pure eval's own steps. The row is the link to the
// eval's page, which links the workflow.
function Subject({ item }: { item: EvalSummary }) {
  const step = item.subject.step ? <> · step <span className="font-lw-mono">{item.subject.step}</span></> : null
  if (item.subject.inline) return <>Its own steps{step}</>
  if (!item.subject.workflow) return null
  return <>Measures <span className="font-lw-mono">{item.subject.workflow}</span>{step}</>
}

// Problems lists an eval's errors, then its warnings, each where it is in
// the file.
function Problems({ item }: { item: EvalSummary }) {
  const all: EvalDiagnostic[] = [...item.errors, ...item.warnings]
  if (all.length === 0) return null
  return <ul aria-label={`Problems of ${item.name}`} className="m-0 flex list-none flex-col gap-1 px-4 pb-3 pt-0 text-sm">
    {all.map((d, i) => <li key={i} className="flex flex-wrap items-baseline gap-x-2">
      <span className={d.severity === "error" ? "text-lw-error" : "text-lw-needs"}>{d.severity === "error" ? "Error" : "Warning"}</span>
      <span className="text-xs text-lw-text-2">line {d.line}</span>
      {d.path && <span className="font-lw-mono text-xs text-lw-text-2">{d.path}</span>}
      <span className="min-w-0 break-words text-lw-text">{d.message}</span>
    </li>)}
  </ul>
}

function EvalRow({ item }: { item: EvalSummary }) {
  const variants = item.variants ?? []
  return <ListRow label={item.name} to={`/workflows/evals/${encodeURIComponent(item.name)}`}
    meta={<>
      {item.kind && <Chip>{kinds[item.kind]}</Chip>}
      {item.mode && <Chip>{modes[item.mode]}</Chip>}
      <EvalState item={item} />
      {(item.tags ?? []).map(tag => <Chip key={tag}>{tag}</Chip>)}
      <span title={item.path} className="font-lw-mono">{sourceLabel(item.path)}</span>
    </>}
    title={item.name}
    summary={<>
      <Subject item={item} />
      {variants.length > 0 && <>{item.subject.workflow || item.subject.inline ? "; " : ""}variants {variants.join(", ")}</>}
      {item.kind && <>{"; "}{plural(item.scorers, "scorer")}</>}
      {item.cases ? <>{"; "}{plural(item.cases, "case")}</> : null}
      {item.schedule && <>{"; "}{item.schedule}</>}
    </>}
    footer={<Problems item={item} />} />
}

// EvalList is the Evals tab's list (LEG-911), each row a link to the
// eval's page (LEG-914): the evals that do not load
// first, then the live and the pure ones, each with its kind, subject,
// variants and tags.
export function EvalList({ evals }: { evals: EvalSummary[] }) {
  const broken = evals.filter(item => !item.valid)
  const live = evals.filter(item => item.valid && item.kind === "live")
  const pure = evals.filter(item => item.valid && item.kind === "pure")
  const group = (title: string, items: EvalSummary[], aside: string, tone?: "needs") => items.length > 0 &&
    <ListSection title={title} count={items.length} aside={aside} tone={tone}>
      <ListRows label={title} tone={tone}>{items.map(item => <EvalRow key={item.name} item={item} />)}</ListRows>
    </ListSection>
  return <div className="flex flex-col gap-8">
    {group("Do not load", broken, "Start no trials until fixed", "needs")}
    {group("Live", live, "Score the real runs of a workflow")}
    {group("Pure", pure, "Run their subject on their own cases")}
  </div>
}
