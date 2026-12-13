import { useId, useState } from "react"
import { useQuery } from "@tanstack/react-query"
import { useServer } from "../hooks/useServer"
import { queryKeys } from "../lib/query"
import { fetchReviewPassGiven, type ReviewPresetChange, type ReviewRepeatedNit, type ReviewRunPass, type ReviewSizeTier } from "../lib/workflow"
import { DisclosureIcon } from "./ui/DisclosureIcon"

// What each pass of a review loop was given (LEG-1076): the review preset
// the loop froze, each pass's digest with a mark when it differs from its
// baseline pass's, and, opened, the pass's manifest and the full prompt its
// reviewer got (GET /api/review-loops/{loop}/passes/{n}). See
// docs/ai/web-ui.md, the run page under Workflows.

// shortDigest is a digest's first 12 hex digits, the way a commit is shown.
function shortDigest(digest?: string): string {
  return (digest ?? "").replace(/^sha256:/, "").slice(0, 12)
}

// presetChangeWords says how a pass's preset differs from its baseline
// pass's: each module whose version changed, else the digest it had.
function presetChangeWords(change: ReviewPresetChange): string {
  const modules = change.modules ?? []
  if (modules.length === 0) return `Preset changed since its baseline pass (was ${shortDigest(change.from)})`
  const each = modules.map(m => m.from === 0 ? `${m.module} v${m.to} added` : m.to === 0 ? `${m.module} v${m.from} removed` : `${m.module} v${m.from} → v${m.to}`)
  return `Preset changed since its baseline pass: ${each.join(", ")}`
}

// SIZE_TIER_WORDS name a pass's size tier, as the size-tier Prompt section
// put the change (LEG-1083).
const SIZE_TIER_WORDS: Record<ReviewSizeTier, string> = { normal: "Normal-size change", large: "Large change", huge: "Huge change" }

// PresetLine names the loop's review preset and its digest.
export function PresetLine({ preset, digest }: { preset?: string; digest?: string }) {
  if (!preset) return null
  return <p>Preset: <span className="text-lw-text">{preset}</span>{digest && <> <span className="font-lw-mono text-xs" title={digest}>{shortDigest(digest)}</span></>}</p>
}

// The states after which a pass's manifest and prompt no longer change.
const FINISHED_PASS = new Set(["posted", "discarded", "unable"])

// Given is a pass's manifest and prompt, read when opened. A pass that has
// not finished still gains refusals, dropped findings and its prompt, so
// opening it again reads it again; a finished one is kept.
function Given({ loopId, pass, id }: { loopId: string; pass: number; id: string }) {
  const { baseUrl } = useServer()
  const { data, error, isPending } = useQuery({ queryKey: queryKeys.reviewPassGiven(baseUrl, loopId, pass), queryFn: () => fetchReviewPassGiven(baseUrl, loopId, pass),
    staleTime: query => FINISHED_PASS.has(query.state.data?.state ?? "") ? Infinity : 0 })
  const block = "mt-1 max-h-80 overflow-auto whitespace-pre-wrap break-words rounded-md border border-lw-line bg-lw-ground p-2 font-lw-mono text-xs text-lw-text"
  if (error) return <p id={id} role="alert" className="text-lw-error">Could not read pass {pass}: {error instanceof Error ? error.message : String(error)}</p>
  if (isPending || !data) return <p id={id} role="status">Reading pass {pass}…</p>
  return <div id={id} className="mt-1 space-y-2">
    <section aria-label={`Pass ${pass} manifest`}>
      <h4 className="text-xs font-medium text-lw-text-2">Manifest</h4>
      {data.manifest ? <pre className={block}>{JSON.stringify(data.manifest, null, 2)}</pre> : <p>Not recorded: this pass ran before Legato kept manifests.</p>}
    </section>
    <section aria-label={`Pass ${pass} prompt`}>
      <h4 className="text-xs font-medium text-lw-text-2">Prompt</h4>
      {data.prompt != null ? <pre className={block}>{data.prompt}</pre> : <p>Not recorded yet.</p>}
    </section>
  </div>
}

// nitPlace is where a repeated nit is: its path and lines.
function nitPlace(nit: ReviewRepeatedNit): string {
  if (!nit.path) return ""
  if (!nit.line) return nit.path
  return nit.start_line && nit.start_line !== nit.line ? `${nit.path}:${nit.start_line}–${nit.line}` : `${nit.path}:${nit.line}`
}

// RepeatedNits lists the nits a pass left out as repeats of earlier
// findings of the loop (repeat-nit, LEG-1101): kept, never posted.
function RepeatedNits({ pass, nits }: { pass: number; nits?: ReviewRepeatedNit[] }) {
  if (!nits || nits.length === 0) return null
  return <div className="ml-4 text-xs text-lw-text-2">
    <p>{nits.length} repeated {nits.length === 1 ? "nit" : "nits"} left out, not posted</p>
    <ul aria-label={`Pass ${pass} repeated nits`} className="space-y-0.5">
      {nits.map((nit, i) => <li key={`${nit.repeats}-${i}`} className="flex flex-wrap items-baseline gap-x-1.5">
        <span className="text-lw-text">{nit.title}</span>
        {nitPlace(nit) && <span className="font-lw-mono">{nitPlace(nit)}</span>}
        <span aria-hidden="true">·</span>
        <span>{nit.repeats_pass ? `Repeats pass ${nit.repeats_pass}: ${nit.repeats_title ?? nit.repeats}` : `Repeats ${nit.repeats}`}</span>
      </li>)}
    </ul>
  </div>
}

function PassGiven({ loopId, pass }: { loopId: string; pass: ReviewRunPass }) {
  const [open, setOpen] = useState(false)
  const id = useId()
  return <li className="space-y-0.5">
    <p className="flex flex-wrap items-baseline gap-x-1.5">
      <span className="text-lw-text">Pass {pass.pass}</span>
      {pass.digest && <><span aria-hidden="true">·</span><span className="font-lw-mono text-xs" title={pass.digest}>{shortDigest(pass.digest)}</span></>}
      {pass.size_tier && <><span aria-hidden="true">·</span><span>{SIZE_TIER_WORDS[pass.size_tier] ?? pass.size_tier}</span></>}
      {pass.preset_changed && <><span aria-hidden="true">·</span><span role="note" className="text-lw-needs">{presetChangeWords(pass.preset_changed)}</span></>}
    </p>
    {pass.given && <button type="button" aria-expanded={open} aria-controls={open ? id : undefined} aria-label={`What this pass was given: pass ${pass.pass}`} onClick={() => setOpen(was => !was)}
      className="inline-flex min-h-7 items-center gap-1 text-xs text-lw-link hover:underline max-md:min-h-11">
      <DisclosureIcon open={open} />What this pass was given
    </button>}
    <RepeatedNits pass={pass.pass} nits={pass.repeated} />
    {open && <Given loopId={loopId} pass={pass.pass} id={id} />}
  </li>
}

// ReviewPassesGiven lists a loop's passes with what each was given.
export function ReviewPassesGiven({ loopId, passes }: { loopId: string; passes?: ReviewRunPass[] }) {
  if (!passes || passes.length === 0) return null
  return <ul aria-label="Passes" className="space-y-1">
    {passes.map(pass => <PassGiven key={pass.pass} loopId={loopId} pass={pass} />)}
  </ul>
}
