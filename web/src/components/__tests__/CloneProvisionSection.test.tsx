import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { CloneProvisionSection } from "../CloneProvisionSection"

vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "http://legato" }) }))

const fetchMock = vi.fn()
const given = {
  file: ".yggdrasil.toml", at: "2026-11-30T03:00:00Z", copied: [".env.local", "apps/web/.env.local"], linked: ["local.settings.json"],
  skipped: [{ name: "notes.txt", why: "git would track it" }],
}

function answer(view: object, status = 200) {
  fetchMock.mockImplementation(() => Promise.resolve(new Response(JSON.stringify(view), { status, headers: { "Content-Type": "application/json" } })))
}

beforeEach(() => {
  fetchMock.mockReset()
  vi.stubGlobal("fetch", fetchMock)
})
afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

describe("CloneProvisionSection", () => {
  it("names what the clone was given, what it was not, and a failed command", async () => {
    answer({ clone_id: 3, mode: "on", provision: given, commands: "failed" })
    render(<CloneProvisionSection clone={{ id: 3 }} />)

    expect(await screen.findByText("apps/web/.env.local")).toBeTruthy()
    expect(screen.getByLabelText("Linked").textContent).toBe("local.settings.json")
    expect(screen.getByLabelText("Not given").textContent).toContain("notes.txt: git would track it")
    expect(screen.getByLabelText("Commands").textContent).toContain("Failed")
    expect(screen.getByLabelText("Commands").textContent).toContain(".git/legato-setup.log")
  })

  it("provisions the clone again and says whose agent was told", async () => {
    answer({ clone_id: 3, mode: "strict" })
    render(<CloneProvisionSection clone={{ id: 3 }} />)
    const button = await screen.findByRole("button", { name: "Provision" })

    answer({ clone_id: 3, mode: "strict", provision: given, commands: "running", told: ["TASK-1"] })
    fireEvent.click(button)

    expect(await screen.findByText(".env.local")).toBeTruthy()
    expect(screen.getByRole("status").textContent).toBe("Told TASK-1 to run the commands.")
    expect(fetchMock.mock.lastCall?.[0]).toContain("/api/job-clones/3/provision")
    expect(fetchMock.mock.lastCall?.[1]).toMatchObject({ method: "POST" })
    expect(screen.getByRole("button", { name: "Provision again" })).toBeTruthy()
  })

  it("says why it could not", async () => {
    answer({ clone_id: 3, mode: "on", provision: given })
    render(<CloneProvisionSection clone={{ id: 3 }} />)
    const button = await screen.findByRole("button", { name: "Provision again" })

    answer({ error: "turned off" }, 409)
    fireEvent.click(button)

    expect((await screen.findByRole("alert")).textContent).toContain("turned off")
  })

  it("says when it cannot be read", async () => {
    answer({ error: "database is closed" }, 500)
    render(<CloneProvisionSection clone={{ id: 3 }} />)
    expect((await screen.findByRole("alert")).textContent).toContain("database is closed")
  })

  it("is not there for an agent in no clone", () => {
    const { container } = render(<CloneProvisionSection />)
    expect(container.textContent).toBe("")
    expect(fetchMock).not.toHaveBeenCalled()
  })

  it("is not there for a repository that is off", async () => {
    answer({ clone_id: 3, mode: "" })
    const { container } = render(<CloneProvisionSection clone={{ id: 3 }} />)
    await waitFor(() => expect(fetchMock).toHaveBeenCalled())
    expect(container.textContent).toBe("")
  })

  it("still names the files of a clone whose repository was turned off since", async () => {
    answer({ clone_id: 3, mode: "", provision: given })
    render(<CloneProvisionSection clone={{ id: 3 }} />)
    expect(await screen.findByText(".env.local")).toBeTruthy()
    expect(screen.queryByRole("button")).toBeNull()
  })
})
