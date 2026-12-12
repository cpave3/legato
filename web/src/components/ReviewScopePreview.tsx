import { useId, useState } from "react"
import { useQuery } from "@tanstack/react-query"
import { useServer } from "../hooks/useServer"
import { queryKeys } from "../lib/query"
import { listReviewPresets, shortDigest, usablePresets } from "../lib/reviewPresets"
import { fetchReviewScope, reviewScopeKey, stageLines, type ReviewScopeTarget } from "../lib/reviewScope"
import { cn } from "../lib/utils"
import { fieldFocus } from "./ui/fieldFocus"
import { DisclosureIcon } from "./ui/DisclosureIcon"
import { Dialog, DialogBody, DialogClose, DialogHeader, DialogPanel, DialogTitle } from "./ui/Dialog"

// The review scope preview (LEG-1078): a pass as it would start now, from
// the deterministic review stages only, with what each decided, its
// manifest and the full prompt its reviewer would get. It starts no
// reviewer and records nothing. On the run page it previews the loop's
// next pass; from a pull request in the card menu, a first pass of its
// stack. See docs/ai/web-ui.md, the run page under Workflows.

const block = "mt-1 max-h-80 overflow-auto whitespace-pre-wrap break-words rounded-md border border-lw-line bg-lw-ground p-2 font-lw-mono text-xs text-lw-text"
const select = cn("min-h-9 rounded-md border border-lw-line-strong bg-lw-ground px-2 text-xs text-lw-text max-md:min-h-11", fieldFocus)

// PresetPicker chooses the preset to preview under: "" is the loop's own
// (or, for a first pass, the default). A list that fails to load is said:
// the picker then offers only the own preset.
function PresetPicker({ value, onChange, own }: { value: string; onChange: (preset: string) => void; own: string }) {
  const { baseUrl } = useServer()
  const { data, error } = useQuery({ queryKey: queryKeys.reviewPresets(baseUrl), queryFn: () => listReviewPresets(baseUrl) })
  const id = useId()
  const presets = data ? usablePresets(data) : []
  return <>
    <p className="flex flex-wrap items-center gap-2">
      <label htmlFor={id}>Preset</label>
      <select id={id} className={select} value={value} onChange={event => onChange(event.target.value)}>
        <option value="">{own}</option>
        {presets.map(p => <option key={p.name} value={p.name}>{p.name}</option>)}
      </select>
    </p>
    {error && <p role="alert" className="text-lw-error">Could not list the review presets: {error instanceof Error ? error.message : String(error)}</p>}
  </>
}

// ReviewScopeBody reads the preview of target and shows it.
export function ReviewScopeBody({ target, id }: { target: ReviewScopeTarget; id?: string }) {
  const { baseUrl } = useServer()
  const [preset, setPreset] = useState("")
  const { data, error, isFetching } = useQuery({
    queryKey: queryKeys.reviewScope(baseUrl, reviewScopeKey(target), preset),
    queryFn: () => fetchReviewScope(baseUrl, target, preset),
    // Each open reads the heads again; the preview is never kept for long.
    staleTime: 0,
    retry: false,
  })
  const own = target.kind === "loop" ? "The loop's preset" : "The default preset"
  return <div id={id} className="mt-1 space-y-2">
    <PresetPicker value={preset} onChange={setPreset} own={own} />
    {error && <p role="alert" className="text-lw-error">Could not preview the pass: {error instanceof Error ? error.message : String(error)}</p>}
    {!error && (isFetching || !data) && <p role="status">Running the review stages…</p>}
    {!error && !isFetching && data && <>
      <p>
        Pass {data.pass} of {data.repo}{(data.prs ?? []).map(pr => ` #${pr.number}`).join(",")}
        {" · "}<span className="text-lw-text">{data.preset}</span> <span className="font-lw-mono text-xs" title={data.preset_digest}>{shortDigest(data.preset_digest)}</span>
      </p>
      <ul aria-label="What the review stages decided" className="space-y-0.5">
        {stageLines(data).map(line => <li key={line}>{line}</li>)}
      </ul>
      <section aria-label="Manifest">
        <h4 className="text-xs font-medium text-lw-text-2">Manifest</h4>
        <pre className={block}>{JSON.stringify(data.manifest, null, 2)}</pre>
      </section>
      {data.prompt != null && data.prompt !== "" && <section aria-label="Prompt">
        <h4 className="text-xs font-medium text-lw-text-2">Prompt</h4>
        <pre className={block}>{data.prompt}</pre>
      </section>}
    </>}
  </div>
}

// ReviewScopeDisclosure is the run page's preview of a loop's next pass,
// read only once opened.
export function ReviewScopeDisclosure({ loopId }: { loopId: string }) {
  const [open, setOpen] = useState(false)
  const id = useId()
  return <div>
    <button type="button" aria-expanded={open} aria-controls={open ? id : undefined} onClick={() => setOpen(was => !was)}
      className="inline-flex min-h-7 items-center gap-1 text-xs text-lw-link hover:underline max-md:min-h-11">
      <DisclosureIcon open={open} />Preview the next pass
    </button>
    {open && <ReviewScopeBody target={{ kind: "loop", loopId }} id={id} />}
  </div>
}

// ReviewScopeDialog is the preview of a pull request's first pass, from the
// card menu.
export function ReviewScopeDialog({ repo, pr, scope, onClose }: { repo: string; pr: number; scope?: "stack" | "pr"; onClose: () => void }) {
  return <Dialog open onClose={onClose}>
    <DialogPanel className="max-w-2xl">
      <DialogHeader>
        <DialogTitle>Preview review · {repo}#{pr}</DialogTitle>
        <DialogClose />
      </DialogHeader>
      <DialogBody className="text-sm text-lw-text-2">
        <p>A first pass{scope === "pr" ? " of this pull request alone" : " of its stack"}, as it would start now. No reviewer starts and nothing is recorded.</p>
        <ReviewScopeBody target={{ kind: "pr", repo, pr, scope }} />
      </DialogBody>
    </DialogPanel>
  </Dialog>
}
