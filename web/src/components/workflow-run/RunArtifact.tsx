// A file a run kept: its name, kind and size, Download, and a preview of
// Markdown.
import { useState } from "react"
import { Download, FileText } from "lucide-react"
import { useServer } from "../../hooks/useServer"
import { fetchWorkflowArtifact, type WorkflowArtifact } from "../../lib/workflow"
import { saveBlob } from "../../lib/saveFile"
import { workflowArtifactFilename } from "../../lib/workflow-artifact"
import { Button } from "../ui/Button"
import { LoadingState } from "../ui/LoadingState"
import { WorkflowMarkdownPreview } from "../WorkflowMarkdownPreview"
import { useAction } from "../../hooks/useAction"
import { formatBytes } from "./runParts"

// ArtifactPreview reads a Markdown artifact the first time it is opened.
function ArtifactPreview({ artifact }: { artifact: WorkflowArtifact }) {
  const { baseUrl } = useServer()
  const [text, setText] = useState<string | null>(null)
  const { run, busy: loading, error } = useAction()
  const load = () => run(async () => { const blob = await fetchWorkflowArtifact(baseUrl, artifact.id); setText(await blob.text()) })
  let body = <div className="overflow-x-auto px-4 pb-4 sm:px-6"><WorkflowMarkdownPreview markdown={text ?? ""} /></div>
  if (loading) body = <LoadingState label="Loading preview…" size="inline" className="px-3 pb-3" />
  else if (error) body = <div role="alert" className="space-y-2 px-3 pb-3 text-sm text-lw-error"><p>{error}</p><Button variant="outline" size="sm" onClick={() => { void load() }}>Retry preview</Button></div>
  return <details className="border-t border-lw-line" onToggle={event => { if (event.currentTarget.open && text === null && !loading) void load() }}>
    <summary className="min-h-11 cursor-pointer content-center px-3 text-sm text-lw-link">Preview</summary>
    {body}
  </details>
}

export function Artifact({ artifact, step }: { artifact: WorkflowArtifact; step?: string }) {
  const { baseUrl } = useServer()
  const { run, busy: downloading, error: downloadError } = useAction()
  const filename = workflowArtifactFilename(artifact.original_path, artifact.output_key)
  const download = () => run(async () => saveBlob(await fetchWorkflowArtifact(baseUrl, artifact.id), filename))
  const markdown = artifact.media_type === "text/markdown"
  return <div className="rounded-lg border border-lw-line bg-lw-surface">
    <div className="flex flex-wrap items-center gap-3 px-3 py-2.5">
      <FileText size={16} aria-hidden="true" className="shrink-0 text-lw-text-2" />
      <div className="min-w-0 flex-1 basis-40"><p className="break-all font-medium">{filename}</p><p className="text-xs text-lw-faint">{step && `from ${step} · `}{markdown ? "Markdown" : artifact.media_type} · {formatBytes(artifact.size_bytes)}</p></div>
      <Button variant="outline" size="sm" disabled={downloading} onClick={() => { void download() }}><Download size={14} />Download</Button>
    </div>
    {markdown && <ArtifactPreview artifact={artifact} />}
    {downloadError && <p role="alert" className="px-3 pb-3 text-sm text-lw-error">Download failed: {downloadError}</p>}
  </div>
}
