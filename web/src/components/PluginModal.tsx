import { useQuery } from "@tanstack/react-query"
import { useEffect, useMemo, useRef, type RefObject } from "react"
import { useServer } from "../hooks/useServer"
import { answerPlugin, buildPluginDocument, fetchPluginPage, type AgentPlugin } from "../lib/plugins"
import { queryKeys } from "../lib/query"
import { webLink } from "../lib/webLink"
import { Dialog, DialogClose, DialogHeader, DialogPanel, DialogTitle } from "./ui/Dialog"
import { LoadingState } from "./ui/LoadingState"

interface PluginModalProps {
  agentId: string
  // The agent's task, beside the plugin's name.
  title: string
  plugin: AgentPlugin
  onClose: () => void
}

interface PageRequest {
  id: number
  method: string
  params: Record<string, unknown>
}

// A request of a plugin's page; null for any other message.
function pageRequest(data: unknown): PageRequest | null {
  const { jsonrpc, id, method, params } = (data ?? {}) as Record<string, unknown>
  if (jsonrpc !== "2.0" || typeof id !== "number" || typeof method !== "string") return null
  return { id, method, params: params && typeof params === "object" ? params as Record<string, unknown> : {} }
}

// The person decides, and sees where the link really goes.
function openLink(url: string | null, label: string) {
  if (url && window.confirm(`Open this link from the plugin ${label}?\n\n${url}`)) window.open(url, "_blank", "noopener,noreferrer")
  return null
}

const messageOf = (reason: unknown) => (reason instanceof Error ? reason.message : String(reason))

// usePageAnswers answers what a plugin's page asks, from its own frame's
// window only. Closing it stops an action that still runs.
function usePageAnswers(frameRef: RefObject<HTMLIFrameElement | null>, agentId: string, plugin: AgentPlugin, onClose: () => void) {
  const { baseUrl } = useServer()
  const close = useRef(onClose)
  useEffect(() => {
    close.current = onClose
  })
  const { name, label } = plugin
  useEffect(() => {
    const open = new AbortController()
    async function answer({ method, params }: PageRequest): Promise<unknown> {
      if (method === "close") return close.current()
      if (method === "open-link") return openLink(webLink(params.url), label)
      return answerPlugin(baseUrl, agentId, name, method, params, open.signal)
    }
    function onMessage(event: MessageEvent) {
      const frame = frameRef.current?.contentWindow
      const request = pageRequest(event.data)
      if (!frame || event.source !== frame || !request) return
      // The frame's origin is its own and has no name to address.
      const reply = (body: object) => { if (!open.signal.aborted) frame.postMessage({ jsonrpc: "2.0", id: request.id, ...body }, "*") }
      answer(request).then((result) => reply({ result }), (reason: unknown) => reply({ error: { message: messageOf(reason) } }))
    }
    window.addEventListener("message", onMessage)
    return () => {
      window.removeEventListener("message", onMessage)
      open.abort()
    }
  }, [agentId, baseUrl, frameRef, label, name])
}

// PluginFrame draws a plugin's page. The frame may run scripts and nothing
// else: it has an origin of its own and no network (see buildPluginDocument),
// so all it can reach is what usePageAnswers answers.
function PluginFrame({ agentId, plugin, html, onClose }: { agentId: string; plugin: AgentPlugin; html: string; onClose: () => void }) {
  const frameRef = useRef<HTMLIFrameElement>(null)
  const document = useMemo(() => buildPluginDocument(html), [html])
  usePageAnswers(frameRef, agentId, plugin, onClose)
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
