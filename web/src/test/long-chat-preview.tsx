// Isolated browser fixture: a conversation of ?messages= (50,000 unless
// given) read in windows as Legato's server gives them out, with no live
// Legato backend or agent session. ?whole sends it in one piece.
import { createRoot } from "react-dom/client"
import { NativeAgentPanel } from "../components/NativeAgentPanel"
import { useServerProvider } from "../hooks/useServer"
import { useWebSocketProvider } from "../hooks/useWebSocket"
import type { WSMessage } from "../lib/agentWire"
import type { NativeSnapshotMessage, NativeSnapshotToolCall } from "../lib/nativeAgentSync"
import "@fontsource/geist-sans/latin.css"
import "@fontsource/geist-mono/latin.css"
import "../index.css"

const query = new URLSearchParams(location.search)
const listeners = new Set<(event: WSMessage) => void>()
const messages: NativeSnapshotMessage[] = []
const callsOf: NativeSnapshotToolCall[][] = []

function add(role: string, text: string, calls: NativeSnapshotToolCall[] = []) {
  messages.push({ role, content: calls.length ? [{ type: "text", text }, ...calls.map(() => ({ type: "tool-call" }))] : text })
  callsOf.push(calls)
}
for (let index = 0; index < Number(query.get("messages") ?? 50_000); index++) {
  if (index % 5 === 0) add("user", `Message ${index}: please look at part ${index} of the work.`)
  else if (index % 5 === 1) add("assistant", `Message ${index}\n\n${"A paragraph of the reply, long enough to wrap over a line or two in the column. ".repeat(1 + index % 7)}\n\n- one\n- two\n\n\`\`\`go\nfmt.Println(${index})\n\`\`\``)
  else add("assistant", `Message ${index}`, Array.from({ length: index % 4 }, (_, at) => ({
    callId: `c${index}-${at}`, name: at % 2 ? "read" : "bash", args: { command: `go test ./part${index}`, path: `part${index}.go` },
    result: { stdout: `line of output ${index}\n`.repeat(20), exit_code: 0 }, startedAt: index, endedAt: index + 5,
  })))
}

const fetchResource = window.fetch.bind(window)
window.fetch = async (input, init) => {
  const url = new URL(String(input), location.href)
  if (!url.pathname.startsWith("/api/")) return fetchResource(input, init)
  if (!url.pathname.endsWith("/snapshot")) return new Response("[]")
  const before = parseInt(url.searchParams.get("before") ?? "")
  const after = parseInt(url.searchParams.get("after") ?? "")
  const end = before || messages.length
  const start = query.has("whole") ? 0 : after || Math.max(0, end - 100)
  const body = JSON.stringify({
    id: "long", status: "idle", messages: messages.slice(start, end), toolCalls: callsOf.slice(start, end).flat(),
    ...(query.has("whole") ? {} : { window: { start, total: messages.length, continues: Boolean(after), before: start ? `${start}:h` : undefined, after: before ? undefined : `${messages.length - 1}:h` } }),
  })
  document.body.dataset.asked = `${document.body.dataset.asked ?? ""}${url.search} ${body.length}\n`
  await new Promise((resolve) => setTimeout(resolve, 60))
  return new Response(body)
}

function emit(event: object) {
  for (const listener of listeners) listener({ type: "chimera_event", agent_id: "long", content: JSON.stringify(event) })
}
let streamed = 0
function stream() {
  const id = `live-${++streamed}`
  let text = ""
  const timer = setInterval(() => {
    text += "Another few words of the reply as it is written. "
    emit({ eventId: `${id}-${text.length}`, type: "assistant_text_delta", id, delta: "Another few words of the reply as it is written. " })
    if (text.length < 3000) return
    clearInterval(timer)
    emit({ eventId: `${id}-done`, type: "assistant_text_done", id, text })
    add("assistant", text)
    emit({ eventId: `${id}-finish`, type: "run_finished" })
  }, 30)
}

export function Preview() {
  const server = useServerProvider()
  const ws = useWebSocketProvider(`ws://${location.host}/scratch-long-ws`)
  return <server.Provider value={server}><ws.Provider value={{ ...ws, connected: true, send: () => true, subscribe: handler => {
    listeners.add(handler)
    return () => { listeners.delete(handler) }
  } }}>
    <main className="flex h-dvh w-full flex-col bg-lw-ground font-lw text-lw-text">
      <button onClick={stream}>Stream a reply</button>
      <NativeAgentPanel agentId="long" agentKind="claude-code" title="Long conversation" />
    </main>
  </ws.Provider></server.Provider>
}
createRoot(document.getElementById("root")!).render(<Preview />)
