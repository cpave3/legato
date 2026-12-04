import { agentKindLabel } from "../../lib/agentKind"
import { sessionStateLabel, type SessionDetail, type SessionRun } from "../../lib/sessionHistory"
import { runEnd, when, where } from "./sessionParts"

// SessionFacts is where and how a session ran, as a list of terms.
export function SessionFacts({ entry }: { entry: SessionDetail }) {
  return <dl className="m-0 grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-1 text-xs">
    <Fact term="Tool">{agentKindLabel(entry.agent_kind)}</Fact>
    <Fact term="State">{sessionStateLabel(entry)}</Fact>
    <Fact term="Task" className="break-all">{entry.task_id}{!entry.task_exists && " (deleted)"}{entry.task_archived && " (archived)"}</Fact>
    <Fact term="Folder" className="break-all font-lw-mono">{entry.cwd || "unknown"}</Fact>
    {entry.transcript_path && <Fact term="Transcript" className="break-all font-lw-mono">{entry.transcript_path}</Fact>}
    {entry.repo && <Fact term="Repository" className="break-all">{where(entry)}</Fact>}
    <Fact term="Last active">{when(entry.last_seen_at)}</Fact>
    {entry.source === "recovered" && <Fact term="Source">found by folder and time</Fact>}
  </dl>
}

function Fact({ term, className = "", children }: { term: string; className?: string; children: React.ReactNode }) {
  return <><dt className="text-lw-faint">{term}</dt><dd className={`m-0 ${className}`}>{children}</dd></>
}

// SessionMessages is what was said, as text: the first prompt and last
// message in full, and the transcript's newest messages when it is there.
export function SessionMessages({ entry }: { entry: SessionDetail }) {
  return <>
    {entry.first_message && <Section label="First prompt"><p className="m-0 whitespace-pre-wrap break-words text-sm">{entry.first_message}</p></Section>}
    {entry.last_message && <Section label="Last message"><p className="m-0 whitespace-pre-wrap break-words text-sm">{entry.last_message}</p></Section>}
    {entry.preview && entry.preview.length > 0 && <Section label="Recent messages">
      <ol className="m-0 flex list-none flex-col gap-1.5 p-0">
        {entry.preview.map((message, i) => <li key={i} className="text-xs">
          <span className="font-medium text-lw-faint">{message.role === "user" ? "Prompt" : "Agent"}</span>
          <p className="m-0 line-clamp-4 whitespace-pre-wrap break-words">{message.text}</p>
        </li>)}
      </ol>
    </Section>}
    {entry.transcript_state === "missing" && <p className="m-0 text-xs text-lw-text-2">Its transcript is gone from {agentKindLabel(entry.agent_kind)}'s folder.</p>}
  </>
}

export function SessionRuns({ runs }: { runs: SessionRun[] }) {
  return <Section label="Runs" title={`Runs · ${runs.length}`}>
    <ol className="m-0 flex list-none flex-col gap-1 p-0 text-xs">
      {runs.map((run) => <li key={run.execution_id} className="flex flex-wrap gap-x-2">
        <span>{when(run.started_at)}</span>
        <span className="text-lw-text-2">{runEnd(run)}</span>
        {run.sandboxed !== undefined && <span className="text-lw-faint">{run.sandboxed ? "sandboxed" : "not sandboxed"}</span>}
        {run.engram && <span className="text-lw-faint">engram {run.engram}</span>}
        {run.resources.length > 0 && <span className="text-lw-faint">{run.resources.join(", ")}</span>}
      </li>)}
    </ol>
  </Section>
}

function Section({ label, title = label, children }: { label: string; title?: string; children: React.ReactNode }) {
  return <section aria-label={label}>
    <h3 className="m-0 mb-1 text-[11px] font-semibold uppercase tracking-wide text-lw-faint">{title}</h3>
    {children}
  </section>
}
