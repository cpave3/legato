// A step's trace on the run page (LEG-910): each attempt, the latest first,
// with what it did and cost. Every signal says how much of it is known; one
// that is not known says why in words and never shows a 0.
import { useContext, useId, type ReactNode } from "react"
import { RunTraceContext } from "../../hooks/useRunTrace"
import { costText, countText, coverageText, durationText, type AttemptTrace, type SessionTrace, type Signal, type TraceToolCalls, type TraceTokens } from "../../lib/evalTrace"

// SignalValue is a signal's value, and under it what its coverage means
// when it is not all captured.
function SignalValue<T>({ signal, show }: { signal: Signal<T>; show: (value: T) => ReactNode }) {
  const note = coverageText(signal.coverage)
  return <>
    {signal.value !== null && signal.value !== undefined && <span className="font-lw-mono tabular-nums text-lw-text">{show(signal.value)}</span>}
    {note && <span className="block text-lw-text-2">{note}</span>}
  </>
}

const count = (n: number) => countText(n)
const tier = (t: string) => t || "base"

function tokensValue(tokens: TraceTokens) {
  const models = tokens.models ?? []
  return <>
    {countText(tokens.total)} tokens, {countText(tokens.requests)} {tokens.requests === 1 ? "request" : "requests"}
    {models.length > 1 && <span className="block">{models.map(m => `${m.model} ${countText(m.total)}${m.cost_usd === null ? "" : ` ${costText(m.cost_usd)}`}`).join(", ")}</span>}
  </>
}

function toolCallsValue(calls: TraceToolCalls) {
  const names = Object.entries(calls.by_name ?? {}).sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]))
  return <>
    {countText(calls.total)}{calls.errors > 0 && `, ${countText(calls.errors)} failed`}
    {names.length > 0 && <span className="block break-words text-lw-text-2">{names.map(([name, n]) => `${name} ${n}`).join(", ")}</span>}
  </>
}

// agentTool is the agent tool with its version, or why either is not known.
function AgentTool({ attempt }: { attempt: AttemptTrace }) {
  const { agent_tool: tool, tool_version: version } = attempt
  if (tool.value === null || tool.value === undefined) return <SignalValue signal={tool} show={v => v} />
  const versionNote = coverageText(version.coverage)
  return <>
    <span className="font-lw-mono text-lw-text">{tool.value}{version.value ? ` ${version.value}` : ""}</span>
    {coverageText(tool.coverage) && <span className="block text-lw-text-2">{coverageText(tool.coverage)}</span>}
    {versionNote && <span className="block text-lw-text-2">Version {versionNote.charAt(0).toLowerCase()}{versionNote.slice(1)}</span>}
  </>
}

function Row({ label, children }: { label: string; children: ReactNode }) {
  return <><dt className="text-lw-text-2">{label}</dt><dd className="min-w-0">{children}</dd></>
}

function SessionRows({ session }: { session: SessionTrace }) {
  const size = (value: SessionTrace["compactions"][number]["before"]) =>
    value ? `${value.tokens} ${value.source}` : "unavailable"
  return <>
    <Row label="Context window">{session.requested_window ?? "Default"} requested · {session.observed_window} observed · {session.capacity} capacity · {session.reserve} reserved</Row>
    <Row label="Session">{session.turns} turns · {session.reopens} reopens · {session.compactions.length} compactions</Row>
    {session.compactions.map((c, i) =>
      <Row key={i} label={`Compaction ${i + 1}`}>{c.duration_ms} ms · {size(c.before)} → {size(c.after)} tokens · next input {size(c.next_input)}</Row>)}
    {session.verified !== null && <Row label="Verification">
      {session.verified ? "Passed" : "Failed"} · {session.first_verified_ms === null ? "no verified edit" : `first verified edit at ${session.first_verified_ms} ms`}
    </Row>}
  </>
}

function AttemptBlock({ attempt }: { attempt: AttemptTrace }) {
  const id = useId()
  // A step that ran no agent has its wall time and nothing else.
  const noAgent = attempt.agent_tool.coverage.state === "not_applicable"
  return <article aria-labelledby={id} className="rounded-lg border border-lw-line p-2.5">
    <h4 id={id} className="mb-1.5 text-lw-text">Attempt {attempt.number} · {attempt.status.replaceAll("_", " ")}</h4>
    <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-1">
      <Row label="Wall"><SignalValue signal={attempt.wall_ms} show={durationText} /></Row>
      {!noAgent && <>
        {attempt.session && <SessionRows session={attempt.session} />}
        <Row label="Working"><SignalValue signal={attempt.working_ms} show={durationText} /></Row>
        <Row label="Waiting"><SignalValue signal={attempt.waiting_ms} show={durationText} /></Row>
        <Row label="Error"><SignalValue signal={attempt.error_ms} show={durationText} /></Row>
        <Row label="Tokens"><SignalValue signal={attempt.tokens} show={tokensValue} /></Row>
        <Row label="Cost"><SignalValue signal={attempt.cost_usd} show={costText} /></Row>
        <Row label="Agent tool"><AgentTool attempt={attempt} /></Row>
        <Row label="Tier"><SignalValue signal={attempt.tier} show={tier} /></Row>
        <Row label="Models"><SignalValue signal={attempt.models} show={models => models.length ? models.join(", ") : "none"} /></Row>
        <Row label="Tool calls"><SignalValue signal={attempt.tool_calls} show={toolCallsValue} /></Row>
        <Row label="Permission prompts"><SignalValue signal={attempt.permission_prompts} show={count} /></Row>
        <Row label="Hook blocks"><SignalValue signal={attempt.hook_blocks} show={count} /></Row>
        <Row label="Broker refusals"><SignalValue signal={attempt.broker_refusals} show={count} /></Row>
        <Row label="Plans"><SignalValue signal={attempt.plans} show={count} /></Row>
        <Row label="Stalls"><SignalValue signal={attempt.stalls} show={count} /></Row>
        <Row label="Heals"><SignalValue signal={attempt.heals} show={count} /></Row>
        <Row label="Nudges"><SignalValue signal={attempt.nudges} show={count} /></Row>
      </>}
    </dl>
    {noAgent && <p className="mt-1.5 text-lw-text-2">{coverageText(attempt.agent_tool.coverage)}</p>}
  </article>
}

// StepTraceSection is a step's trace, for its row in the list and its panel
// beside the graph. It shows nothing for a step that has not started.
export function StepTraceSection({ path }: { path: string }) {
  const trace = useContext(RunTraceContext)
  if (!trace) return null
  if (trace.error) return <p role="alert" className="text-lw-error">Could not load the trace: {trace.error}</p>
  if (trace.loading) return <p role="status" className="text-lw-text-2">Loading the trace…</p>
  const step = trace.steps.get(path)
  const attempts = [...(step?.attempts ?? [])].sort((a, b) => b.number - a.number)
  if (!step || attempts.length === 0) return null
  const retries = step.retries.value ?? 0
  return <section aria-label="Trace">
    <h3 className="mb-1 text-xs text-lw-text-2">Trace{retries > 0 && <> · {retries} {retries === 1 ? "retry" : "retries"}</>}</h3>
    <div className="space-y-2">{attempts.map(attempt => <AttemptBlock key={attempt.id} attempt={attempt} />)}</div>
  </section>
}
