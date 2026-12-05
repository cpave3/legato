import { cleanup, fireEvent, render, screen, within } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"
import { NativeAgentPanel } from "../NativeAgentPanel"

vi.mock("../../hooks/useWebSocket", () => ({
  useWebSocket: () => ({ connected: true, send: vi.fn(), subscribe: () => () => {} }),
}))

vi.mock("../../hooks/useServer", () => ({
  useServer: () => ({ baseUrl: "" }),
}))

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

function session(messages: unknown[], toolCalls: unknown[] = []) {
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => String(input).includes("/snapshot")
    ? new Response(JSON.stringify({ id: "s", status: "idle", messages: [{ role: "user", content: "system" }, ...messages], toolCalls }), { status: 200 })
    : new Response("[]", { status: 200 }))
  return render(<NativeAgentPanel agentId="task-1" />)
}

const conversation = () => screen.findByRole("region", { name: "Conversation" })

// Text glyphs standing in for icons (DESIGN.md § Components).
const glyphs = /[▶▼◈]/u

describe("NativeAgentPanel's rows that open", () => {
  it("say whether they are open on their buttons, with no glyph for the arrow", async () => {
    const calls = Array.from({ length: 8 }, (_, i) => ({ callId: `g${i}`, name: "grep", args: { pattern: `p${i}` }, result: {} }))
    session([
      { role: "assistant", content: [{ type: "reasoning", text: "Looking around." }, { type: "text", text: "Found it." }] },
      { role: "assistant", content: calls.map((call) => ({ type: "tool-call", toolCallId: call.callId })) },
      { role: "user", content: "[legato restart] Legato restarted." },
    ], calls)
    const feed = await conversation()

    const earlier = await within(feed).findByRole("button", { name: /earlier tool calls/ })
    const thought = await within(feed).findByRole("button", { name: /^Thinking/ })
    const event = await within(feed).findByRole("button", { name: /^Legato · restart/ })
    for (const row of [earlier, thought, event]) {
      expect(row.getAttribute("aria-expanded")).toBe("false")
      fireEvent.click(row)
      expect(row.getAttribute("aria-expanded")).toBe("true")
    }
    expect(feed.textContent).not.toMatch(glyphs)
  })
})

describe("NativeAgentPanel's messages from others", () => {
  it("names who wrote each in sentence case, with no glyph", async () => {
    session([
      { role: "user", content: "[legato peer abc123] Can you look at the tests?" },
      { role: "user", content: "[legato review] Question on step 2: why?" },
    ])
    const feed = await conversation()

    const peer = await within(feed).findByLabelText("Message from agent abc123")
    expect(peer.textContent).toContain("Agent abc123")
    const legato = within(feed).getByLabelText(/^Message from Legato/)
    expect(legato.textContent).toMatch(/^Legato/)
    expect(feed.textContent).not.toMatch(glyphs)
  })
})
