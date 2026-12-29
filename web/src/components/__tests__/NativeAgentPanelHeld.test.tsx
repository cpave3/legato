import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"
import { NativeAgentPanel } from "../NativeAgentPanel"

let websocketHandler: ((message: unknown) => void) | undefined

vi.mock("../../hooks/useWebSocket", () => ({
  useWebSocket: () => ({
    connected: true,
    send: () => true,
    subscribe: (handler: (message: unknown) => void) => {
      websocketHandler = handler
      return () => { websocketHandler = undefined }
    },
  }),
}))

vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "" }) }))

const NOTICE = "Held: this session was stopped. Your next message will start it again."

async function panel(heldMessages: string[]) {
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => String(input).includes("/snapshot")
    ? new Response(JSON.stringify({ id: "session-1", status: "idle", messages: [], toolCalls: [], heldMessages }), { status: 200 })
    : new Response("[]", { status: 200 }))
  render(<NativeAgentPanel agentId="task-1" agentKind="claude-code" />)
  await screen.findByText("Session ready — send a message to start")
}

function held(messages: string[]) {
  act(() => websocketHandler?.({ type: "chimera_event", agent_id: "task-1", content: JSON.stringify({ type: "messages_held", messages }) }))
}

describe("messages a stopped session holds", () => {
  afterEach(() => { cleanup(); vi.restoreAllMocks() })

  it("says what waits and what starts the session again, on opening the panel", async () => {
    await panel(["[legato peer LEG-9] The build is green", "[legato review pass] Two findings"])
    const notice = await screen.findByRole("status", { name: "Held messages" })

    expect(within(notice).getByText(NOTICE)).toBeTruthy()
    expect(within(notice).getAllByRole("listitem").map((item) => item.textContent)).toEqual([
      "peer LEG-9The build is green", "review passTwo findings",
    ])
  })

  it("follows them as they come and go, and lists the operator's own once", async () => {
    await panel([])
    expect(screen.queryByText(NOTICE)).toBeNull()
    const box = screen.getByRole("textbox", { name: "Message" })
    fireEvent.change(box, { target: { value: "and the docs" } })
    fireEvent.keyDown(box, { key: "Enter" })
    await screen.findByRole("list", { name: "Queued messages" })

    held(["and the docs"])
    await screen.findByText(NOTICE)
    expect(screen.getAllByText("and the docs")).toHaveLength(1)

    held([])
    await waitFor(() => expect(screen.queryByText(NOTICE)).toBeNull())
  })
})
