import { useCallback, useEffect, useRef } from "react"
import { useToast } from "../../hooks/useToast"
import type { WSMessage } from "../../lib/agentWire"

// The prefix of the request IDs of messages sent from a terminal agent's
// message box, which keeps them apart from the native panel's ("message-"):
// both read the same socket.
const TERMINAL_MESSAGE_REQUEST = "terminal-message-"

// Messages to the selected agent's terminal. submit answers whether the
// message went out; hear says why the agent never got one that did (LEG-151).
export function useTerminalMessages(selectedId: string | null, send: (message: WSMessage) => unknown, onSent: () => void) {
  const { addToast } = useToast()
  // Messages the server has not answered yet, by request ID.
  const unanswered = useRef(new Set<string>())
  // Read when the answer comes, so the subscription does not follow it.
  const addToastRef = useRef(addToast)
  useEffect(() => { addToastRef.current = addToast }, [addToast])

  const submit = useCallback((content: string): boolean => {
    if (!selectedId) return true
    const requestId = `${TERMINAL_MESSAGE_REQUEST}${crypto.randomUUID()}`
    unanswered.current.add(requestId)
    if (send({ type: "agent_message", agent_id: selectedId, content, request_id: requestId }) === false) {
      unanswered.current.delete(requestId)
      addToast("Not connected to Legato: the message was not sent. It is still in the box.", "error")
      return false
    }
    onSent()
    return true
  }, [selectedId, send, addToast, onSent])

  const hear = useCallback((msg: WSMessage) => {
    if (!msg.request_id) return
    if (msg.type === "agent_message_sent") unanswered.current.delete(msg.request_id)
    if (msg.type === "error" && unanswered.current.delete(msg.request_id)) {
      addToastRef.current(msg.error || "The message could not be sent", "error")
    }
  }, [])

  return { submit, hear }
}
