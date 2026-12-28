import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import "@testing-library/jest-dom/vitest"
import { cleanup, fireEvent, render, screen } from "@testing-library/react"
import type { Server } from "../api"

const invoked: { cmd: string; args?: unknown }[] = []
let answers: Record<string, (args: never) => unknown> = {}
vi.mock("@tauri-apps/api/core", () => ({
  invoke: async (cmd: string, args?: unknown) => {
    invoked.push({ cmd, args })
    return answers[cmd]?.(args as never) ?? null
  },
}))
vi.mock("@tauri-apps/api/event", () => ({ listen: () => Promise.resolve(() => {}) }))
// The panel's other sections ask the app for things of their own.
vi.mock("../theme", () => ({ ThemeSection: () => null }))
vi.mock("./VoiceSection", () => ({ VoiceSection: () => null }))
vi.mock("./importTarget", () => ({ ImportTargetSection: () => null }))
vi.mock("./Updates", () => ({ UpdatesSection: () => null }))

const { ApprovalSheet } = await import("./ApprovalSheet")
const { ServersPanel } = await import("./ServersPanel")

const server = { id: "s1", name: "tessitura", url: "https://t.local", pinned: true, tint: null } as unknown as Server
const request = {
  approval: "ap-1", server: "srv-1", source: "credential", title: "Push to main", summary: "git push",
  options: [{ id: "once", label: "Allow once", kind: "allow" }], details: {},
}
const calls = (cmd: string) => invoked.filter((c) => c.cmd === cmd).map((c) => c.args)

beforeEach(() => { invoked.length = 0; answers = {} })
afterEach(cleanup)

describe("the approval sheet with an immurok", () => {
  it("shows the request, waits for the finger, and seals it", async () => {
    let touch = (_: unknown) => {}
    answers = {
      prepare: () => ({ request, device: "dev-i", with: "immurok", others: [] }),
      sign: () => new Promise((done) => { touch = done }),
    }
    render(<ApprovalSheet server={server} approvalId="ap-1" onClose={() => {}} />)
    expect(await screen.findByText("Push to main")).toBeInTheDocument()
    expect(screen.getByText(/Signs with a touch of your immurok/)).toBeInTheDocument()
    fireEvent.click(screen.getByRole("button", { name: /Allow once/ }))
    expect(await screen.findByText("Touch your immurok when it blinks")).toBeInTheDocument()
    touch({ device: "dev-i", message_sha256: "ab".repeat(32), signature: "cd".repeat(32), verified: false, counter: null })
    expect(await screen.findByText("SIGNED")).toBeInTheDocument()
  })

  it("can sign with another key in reach instead", async () => {
    answers = {
      prepare: ({ key }: { key?: string }) => key === "k-y"
        ? { request, device: "dev-y", with: "security-key", others: [{ id: "k-i", name: "immurok" }] }
        : { request, device: "dev-i", with: "immurok", others: [{ id: "k-y", name: "YubiKey" }] },
    }
    render(<ApprovalSheet server={server} approvalId="ap-1" onClose={() => {}} />)
    fireEvent.click(await screen.findByRole("button", { name: "Use YubiKey" }))
    expect(await screen.findByText(/Signs with a touch of your security key/)).toBeInTheDocument()
    expect(calls("prepare")).toContainEqual({ server: "s1", approval: "ap-1", key: "k-y" })
  })
})

describe("adding an immurok", () => {
  const panel = () => render(<ServersPanel servers={[server]} statuses={{}} startPairing={false} updates={{} as never} onChanged={() => {}} onClose={() => {}} />)

  it("lists the keys on it, adds the one chosen, and says so", async () => {
    answers = {
      keys: () => [],
      touch_id: () => ({ mac: false, available: false }),
      immurok_keys: () => [
        { name: "git", key: "R0lU", fingerprint: "SHA256:git" },
        { name: "legato", key: "TEVH", fingerprint: "SHA256:leg" },
      ],
      add_immurok: () => ({ key: "k-i", servers: { s1: { status: "pending" } } }),
    }
    panel()
    fireEvent.click(screen.getByRole("button", { name: /Add an immurok/ }))
    const choice = await screen.findByLabelText("Key on the immurok")
    // The key made for Legato is offered first.
    expect(choice).toHaveValue("TEVH")
    fireEvent.click(screen.getByRole("button", { name: "Add" }))
    expect(await screen.findByText(/immurok is added\. 1 server will ask for a signature/)).toBeInTheDocument()
    expect(calls("add_immurok")).toEqual([{ name: "immurok", key: "TEVH" }])
  })

  it("says how to make a key when the immurok has none", async () => {
    answers = { keys: () => [], touch_id: () => ({ mac: false, available: false }), immurok_keys: () => [] }
    panel()
    fireEvent.click(screen.getByRole("button", { name: /Add an immurok/ }))
    expect(await screen.findByText(/immurok-cli key generate-ssh legato/)).toBeInTheDocument()
  })

  it("says why when the immurok's software does not answer", async () => {
    answers = { keys: () => [], touch_id: () => ({ mac: false, available: false }), immurok_keys: () => { throw "The immurok's software does not answer." } }
    panel()
    fireEvent.click(screen.getByRole("button", { name: /Add an immurok/ }))
    expect(await screen.findByRole("alert")).toHaveTextContent("does not answer")
  })
})
