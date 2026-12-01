import { useQuery } from "@tanstack/react-query"
import { useEffect, useMemo, useRef } from "react"
import { useServer } from "../hooks/useServer"
import { answerPlugin, buildPluginDocument, fetchPluginPage, type AgentPlugin } from "../lib/plugins"
import { queryKeys } from "../lib/query"
import { Dialog, DialogClose, DialogHeader, DialogPanel, DialogTitle } from "./ui/Dialog"
import { LoadingState } from "./ui/LoadingState"

interface PluginModalProps {
  agentId: string
  // The agent's task, beside the plugin's name.
  title: string
  plugin: AgentPlugin
  onClose: () => void
}

function webLink(value: unknown): string | null {
  if (typeof value !== "string") return null
  try {
    const url = new URL(value)
    return url.protocol === "https:" || url.protocol === "http:" ? url.href : null
  } catch {
    return null
  }
}

// PluginFrame draws a plugin's page and answers what it asks. The frame may
// run scripts and nothing else: it has an origin of its own and no network
// (see buildPluginDocument), so all it can reach is what is answered here,
// and only messages from its own window count. Closing it stops an action
// that still runs.
function PluginFrame({ agentId, plugin, html, onClose }: { agentId: string; plugin: AgentPlugin; html: string; onClose: () => void }) {
  const { baseUrl } = useServer()
  const frameRef = useRef<HTMLIFrameElement>(null)
  const document = useMemo(() => buildPluginDocument(html), [html])
  const close = useRef(onClose)
  useEffect(() => {
    close.current = onClose
  })

  useEffect(() => {
    const open = new AbortController()
    async function answer(method: string, params: Record<string, unknown>): Promise<unknown> {
      if (method === "close") {
        close.current()
        return null
      }
      if (method === "open-link") {
        const url = webLink(params.url)
        if (url && window.confirm(`Open this link from the plugin ${plugin.label}?\n\n${url}`)) window.open(url, "_blank", "noopener,noreferrer")
        return null
      }
      return answerPlugin(baseUrl, agentId, plugin.name, method, params, open.signal)
    }
    function onMessage(event: MessageEvent) {
      const frame = frameRef.current?.contentWindow
      if (!frame || event.source !== frame) return
      const data = event.data as { jsonrpc?: unknown; id?: unknown; method?: unknown; params?: unknown } | null
      if (!data || data.jsonrpc !== "2.0" || typeof data.id !== "number" || typeof data.method !== "string") return
      const { id, method } = data
      const params = data.params && typeof data.params === "object" ? data.params as Record<string, unknown> : {}
      // The frame's origin is its own and has no name to address.
      const reply = (body: object) => { if (!open.signal.aborted) frame.postMessage({ jsonrpc: "2.0", id, ...body }, "*") }
      answer(method, params).then(
        (result) => reply({ result }),
        (reason: unknown) => reply({ error: { message: reason instanceof Error ? reason.message : String(reason) } }),
      )
    }
    window.addEventListener("message", onMessage)
    return () => {
      window.removeEventListener("message", onMessage)
      open.abort()
    }
  }, [agentId, baseUrl, plugin.label, plugin.name])

  return (
    <iframe ref={frameRef} title={`Plugin: ${plugin.label}`} sandbox="allow-scripts" referrerPolicy="no-referrer" srcDoc={document}
      className="block min-h-0 w-full flex-1 border-0 bg-lw-ground" />
  )
}

// PluginModal shows a plugin's page over most of the window.
export function PluginModal({ agentId, title, plugin, onClose }: PluginModalProps) {
  const { baseUrl } = useServer()
  const page = useQuery<string, Error>({
    queryKey: queryKeys.pluginPage(baseUrl, agentId, plugin.name),
    queryFn: () => fetchPluginPage(baseUrl, agentId, plugin.name),
    // The page is a file on disk: each opening reads it again.
    gcTime: 0,
    refetchOnWindowFocus: false,
  })
  return (
    <Dialog open onClose={onClose} className="p-2 sm:p-6">
      <DialogPanel className="h-full max-h-none max-w-[1600px]">
        <DialogHeader className="py-2">
          <div className="flex min-w-0 items-baseline gap-3">
            <DialogTitle>{plugin.label}</DialogTitle>
            <span className="min-w-0 truncate text-xs text-lw-text-2">{title}</span>
          </div>
          <div className="flex items-center gap-2">
            <span className="text-xs text-lw-text-2">Plugin</span>
            <DialogClose />
          </div>
        </DialogHeader>
        {plugin.missing.length > 0 && (
          <p className="m-0 border-b border-lw-line px-5 py-2 text-xs text-lw-needs">Its actions cannot run: missing {plugin.missing.join(", ")}.</p>
        )}
        {page.error && <p role="alert" className="m-0 p-5 text-sm text-lw-error">Could not read the plugin's page: {page.error.message}</p>}
        {page.isPending && <LoadingState label={`Opening ${plugin.label}…`} />}
        {page.data !== undefined && <PluginFrame agentId={agentId} plugin={plugin} html={page.data} onClose={onClose} />}
      </DialogPanel>
    </Dialog>
  )
}
