import { afterEach, describe, expect, it, vi } from "vitest"
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { MemoryRouter } from "react-router-dom"
import type { CredentialGrant } from "../../../lib/credentials"
import { StandingGrants } from "../StandingGrants"

const mockList = vi.fn()
const mockEnd = vi.fn()
vi.mock("../../../lib/credentials", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../../lib/credentials")>()),
  listCredentialGrants: (...args: unknown[]) => mockList(...args),
  endCredentialGrant: (...args: unknown[]) => mockEnd(...args),
}))

afterEach(() => {
  cleanup()
  mockList.mockReset()
  mockEnd.mockReset()
})

function grant(extra: Partial<CredentialGrant>): CredentialGrant {
  return { id: "cg-1", credential: "jira", task_id: "task-9", execution_id: "ex-1", operations: ["write"], resources: [], mode: "session", created_at: "", ...extra }
}

describe("StandingGrants", () => {
  it("says in words what a grant on a pattern covers, and names one resource as it is", async () => {
    mockList.mockResolvedValue([
      grant({ id: "cg-any", resources: ["**"], broader: true }),
      grant({ id: "cg-within", resources: ["acme.atlassian.net/issue/**"], broader: true }),
      grant({ id: "cg-one", resources: ["acme.atlassian.net/issue/AG-1"] }),
    ])
    render(<MemoryRouter><StandingGrants baseUrl="http://legato" onRevoked={() => {}} /></MemoryRouter>)
    const rows = await screen.findAllByRole("listitem")
    expect(rows[0].textContent).toContain("jira: write on any resource")
    expect(rows[1].textContent).toContain("jira: write on any resource within acme.atlassian.net/issue/**")
    expect(rows[2].textContent).toContain("jira: write on acme.atlassian.net/issue/AG-1")
    expect(rows[2].textContent).not.toContain("any resource")
  })

  it("revokes a wide grant", async () => {
    mockList.mockResolvedValue([grant({ id: "cg-any", resources: ["**"], broader: true })])
    mockEnd.mockResolvedValue(undefined)
    const onRevoked = vi.fn()
    render(<MemoryRouter><StandingGrants baseUrl="http://legato" onRevoked={onRevoked} /></MemoryRouter>)
    const row = await screen.findByRole("listitem")
    fireEvent.click(within(row).getByRole("button", { name: "Revoke" }))
    await waitFor(() => expect(mockEnd).toHaveBeenCalledWith("http://legato", "cg-any"))
    await waitFor(() => expect(onRevoked).toHaveBeenCalled())
  })
})
