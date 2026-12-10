import { useQuery } from "@tanstack/react-query"
import { useEffect, useMemo, useRef, type ReactNode, type RefObject } from "react"
import { useServer } from "../hooks/useServer"
import { useWebSocket } from "../hooks/useWebSocket"
import { answerPlugin, buildPluginDocument, fetchPluginPage, mediaSource, type AgentPlugin, type PluginEntry } from "../lib/plugins"
import { queryKeys } from "../lib/query"
import { webLink } from "../lib/webLink"
import { Dialog, DialogClose, DialogHeader, DialogPanel, DialogTitle } from "./ui/Dialog"
import { LoadingState } from "./ui/LoadingState"
import { useConfirm, type ConfirmOptions } from "./ui/useConfirm"

interface PluginModalProps {
  agentId: string
  // The agent's task, beside the plugin's name.
  title: string
  plugin: AgentPlugin
  // The menu entry it was opened from: its page and view.
  entry: PluginEntry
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

type Confirm = (options: ConfirmOptions) => Promise<boolean>

// The person decides, and sees where the link really goes.
async function openLink(url: string | null, label: string, confirm: Confirm) {
  if (url && await confirm(linkQuestion(url, label))) window.open(url, "_blank", "noopener,noreferrer")
  return null
}

function linkQuestion(url: string, label: string): ConfirmOptions {
  const message: ReactNode = <>
    The plugin {label} asks to open
    <span className="mt-1 block break-all font-lw-mono text-xs text-lw-text">{url}</span>
  </>
  return { title: "Open this link?", message, confirmLabel: "Open link" }
}

const messageOf = (reason: unknown) => (reason instanceof Error ? reason.message : String(reason))

// usePageAnswers answers what a plugin's page asks, from its own frame's
// window only. Closing it stops an action that still runs.
function usePageAnswers(frameRef: RefObject<HTMLIFrameElement | null>, agentId: string, plugin: AgentPlugin, onClose: () => void, confirm: Confirm) {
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
      if (method === "open-link") return openLink(webLink(params.url), label, confirm)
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
  }, [agentId, baseUrl, confirm, frameRef, label, name])
}

// usePageEvents tells the page when its plugin keeps a record for this
// agent, which it hears with legato.on("records").
function usePageEvents(frameRef: RefObject<HTMLIFrameElement | null>, agentId: string, name: string) {
  const subscribe = useWebSocket()?.subscribe
  useEffect(() => {
    if (!subscribe) return
    return subscribe((message) => {
      if (message.type !== "plugin_records_changed" || message.plugin !== name || message.task_id !== agentId) return
      frameRef.current?.contentWindow?.postMessage({ jsonrpc: "2.0", method: "event", params: { name: "records" } }, "*")
    })
  }, [agentId, frameRef, name, subscribe])
}

// PluginFrame draws a plugin's page. The frame may run scripts and nothing
// else: it has an origin of its own and no network (see buildPluginDocument),
// so all it can reach is what usePageAnswers answers.
// A link the page asks to open is confirmed in the app's own dialog, over
// the plugin's.
function PluginFrame({ agentId, plugin, entry, html, onClose }: { agentId: string; plugin: AgentPlugin; entry: PluginEntry; html: string; onClose: () => void }) {
  const frameRef = useRef<HTMLIFrameElement>(null)
  const { baseUrl } = useServer()
  const document = useMemo(() => buildPluginDocument(html, entry.view, mediaSource(baseUrl)), [baseUrl, entry.view, html])
  const { confirm, dialog } = useConfirm()
  usePageAnswers(frameRef, agentId, plugin, onClose, confirm)
  usePageEvents(frameRef, agentId, plugin.name)
  return <>
    <iframe ref={frameRef} title={`Plugin: ${entry.label}`} sandbox="allow-scripts" referrerPolicy="no-referrer" srcDoc={document}
      className="block min-h-0 w-full flex-1 border-0 bg-lw-ground" />
    {dialog}
  </>
}

// PluginModal shows a plugin's page over most of the window.
export function PluginModal({ agentId, title, plugin, entry, onClose }: PluginModalProps) {
  const { baseUrl } = useServer()
  const page = useQuery<string, Error>({
    queryKey: queryKeys.pluginPage(baseUrl, agentId, plugin.name, entry.page),
    queryFn: () => fetchPluginPage(baseUrl, agentId, plugin.name, entry.page),
    // The page is a file on disk: each opening reads it again.
    gcTime: 0,
    refetchOnWindowFocus: false,
  })
  return (
    <Dialog open onClose={onClose} className="p-2 sm:p-6">
      <DialogPanel className="h-full max-h-none max-w-[1600px]">
        <DialogHeader className="py-2">
          <div className="flex min-w-0 items-baseline gap-3">
            <DialogTitle>{entry.label}</DialogTitle>
            <span className="min-w-0 truncate text-xs text-lw-text-2">{title}</span>
          </div>
          <div className="flex items-center gap-2">
            <span className="text-xs text-lw-text-2">{entry.label === plugin.label ? "Plugin" : `Plugin ${plugin.label}`}</span>
            <DialogClose />
          </div>
        </DialogHeader>
        {plugin.missing.length > 0 && (
          <p className="m-0 border-b border-lw-line px-5 py-2 text-xs text-lw-needs">Its actions cannot run: missing {plugin.missing.join(", ")}.</p>
        )}
        {page.error && <p role="alert" className="m-0 p-5 text-sm text-lw-error">Could not read the plugin's page: {page.error.message}</p>}
        {page.isPending && <LoadingState label={`Opening ${entry.label}…`} />}
        {page.data !== undefined && <PluginFrame agentId={agentId} plugin={plugin} entry={entry} html={page.data} onClose={onClose} />}
      </DialogPanel>
    </Dialog>
  )
}
