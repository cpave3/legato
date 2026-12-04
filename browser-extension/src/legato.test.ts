import { describe, expect, it, vi } from "vitest"
import { LegatoClient } from "./legato"

const discovery = { definitions: [], errors: [], repositories: [] }

describe("LegatoClient", () => {
  it("discovers workflows with worker-owned bearer authentication", async () => {
    const fetcher = vi.fn<typeof fetch>().mockResolvedValue(new Response(JSON.stringify(discovery), { status: 200 }))
    const client = new LegatoClient("http://localhost:3080", "top-secret", fetcher)

    await expect(client.discover()).resolves.toEqual(discovery)
    expect(fetcher).toHaveBeenCalledWith("http://localhost:3080/api/workflows", {
      headers: { authorization: "Bearer top-secret" },
    })
  })

  it("invokes a receiver-sensitive Fetch implementation as a plain function", async () => {
    const expectedReceiver = globalThis
    const fetcher = function (this: unknown) {
      if (this !== expectedReceiver) throw new TypeError("Illegal invocation")
      return Promise.resolve(new Response(JSON.stringify(discovery), { status: 200 }))
    } as typeof fetch
    const client = new LegatoClient("http://localhost:3080", "top-secret", fetcher)

    await expect(client.discover()).resolves.toEqual(discovery)
  })

  it("starts the selected workflow with the authenticated API contract", async () => {
    const fetcher = vi.fn<typeof fetch>().mockResolvedValue(new Response(JSON.stringify({ run: { id: "run-1" } }), { status: 201 }))
    const client = new LegatoClient("http://localhost:3080", "top-secret", fetcher)

    await expect(client.startWorkflow("review pr", { repo: "cpave3/legato", pr_number: "42" })).resolves.toEqual({ run: { id: "run-1" } })
    expect(fetcher).toHaveBeenCalledWith("http://localhost:3080/api/workflows/review%20pr/runs", {
      method: "POST",
      headers: { authorization: "Bearer top-secret", "content-type": "application/json" },
      body: JSON.stringify({ inputs: { repo: "cpave3/legato", pr_number: "42" } }),
    })
  })

  it("queries runs with configured workflow and encoded input filters", async () => {
    const fetcher = vi.fn<typeof fetch>().mockResolvedValue(new Response("[]", { status: 200 }))
    const client = new LegatoClient("http://localhost:3080", "top-secret", fetcher)

    await client.listWorkflowRuns("review-pr", { repo: "cpave3/legato", pr_number: "42" })
    expect(fetcher.mock.calls[0][0]).toBe("http://localhost:3080/api/workflow-runs?workflow_name=review-pr&limit=100&input.repo=cpave3%2Flegato&input.pr_number=42")
  })

  it("normalizes a null workflow run list to an empty collection", async () => {
    const fetcher = vi.fn<typeof fetch>().mockResolvedValue(new Response("null", { status: 200 }))
    const client = new LegatoClient("http://localhost:3080", "top-secret", fetcher)

    await expect(client.listWorkflowRuns("review-pr", {})).resolves.toEqual([])
  })

  it("fetches workflow details and artifact text with authentication", async () => {
    const fetcher = vi.fn<typeof fetch>()
      .mockResolvedValueOnce(new Response(JSON.stringify({ run: { id: "run-1" } }), { status: 200 }))
      .mockResolvedValueOnce(new Response("# Review", { status: 200 }))
    const client = new LegatoClient("http://localhost:3080", "top-secret", fetcher)

    await client.workflowRun("run/1")
    await expect(client.artifactText("artifact/1")).resolves.toBe("# Review")
    for (const [, init] of fetcher.mock.calls) expect(init?.headers).toEqual({ authorization: "Bearer top-secret" })
    expect(fetcher.mock.calls.map((call) => call[0])).toEqual([
      "http://localhost:3080/api/workflow-runs/run%2F1",
      "http://localhost:3080/api/workflow-artifacts/artifact%2F1",
    ])
  })

  it("imports a remote ticket from the named provider with the configured default workspace", async () => {
    const fetcher = vi.fn<typeof fetch>().mockResolvedValue(new Response(JSON.stringify({ id: "task-1" }), { status: 201 }))
    const client = new LegatoClient("http://localhost:3080", "top-secret", fetcher)

    await expect(client.importRemoteTicket("EST-42", "burnlite")).resolves.toEqual({ id: "task-1" })
    expect(fetcher).toHaveBeenCalledWith("http://localhost:3080/api/remote/import", {
      method: "POST",
      headers: { authorization: "Bearer top-secret", "content-type": "application/json" },
      body: JSON.stringify({ ticket_id: "EST-42", provider: "burnlite" }),
    })
  })

  it("lists the ticket providers Legato is connected to", async () => {
    const providers = [{ name: "burnlite", label: "Burnlite", web_origin: "https://burnlite.test", key_pattern: "^[A-Z]+-[0-9]+$" }]
    const fetcher = vi.fn<typeof fetch>().mockResolvedValue(new Response(JSON.stringify({ providers }), { status: 200 }))
    const client = new LegatoClient("http://localhost:3080", "top-secret", fetcher)

    await expect(client.listTicketProviders()).resolves.toEqual(providers)
    expect(fetcher).toHaveBeenCalledWith("http://localhost:3080/api/ticket-providers", { headers: { authorization: "Bearer top-secret" } })
  })

  it("treats a null provider list as none", async () => {
    const fetcher = vi.fn<typeof fetch>().mockResolvedValue(new Response(JSON.stringify({ providers: null }), { status: 200 }))
    await expect(new LegatoClient("http://localhost:3080", "", fetcher).listTicketProviders()).resolves.toEqual([])
  })

  it("shows the message of a JSON error rather than the JSON", async () => {
    const fetcher = vi.fn<typeof fetch>().mockResolvedValue(new Response(JSON.stringify({ error: "EST-42 is already a task from jira" }), { status: 409 }))
    const client = new LegatoClient("http://localhost:3080", "top-secret", fetcher)

    await expect(client.importRemoteTicket("EST-42", "burnlite")).rejects.toThrow(/^EST-42 is already a task from jira$/)
  })

  it("preserves a user-fixable server error without including credentials", async () => {
    const fetcher = vi.fn<typeof fetch>().mockResolvedValue(new Response("workflow not found\n", { status: 404 }))
    const client = new LegatoClient("http://localhost:3080", "top-secret", fetcher)

    await expect(client.discover()).rejects.toThrow("workflow not found")
    await expect(client.discover()).rejects.not.toThrow("top-secret")
  })

  it("explains how to trust Legato's certificate when an HTTPS address cannot be reached", async () => {
    const fetcher = vi.fn<typeof fetch>().mockRejectedValue(new TypeError("Failed to fetch"))
    const client = new LegatoClient("https://localhost:3080", "top-secret", fetcher)

    const error = await client.discover().then(() => new Error("expected a failure"), (caught: unknown) => caught as Error)
    expect(error.message).toContain("Could not reach Legato at https://localhost:3080")
    expect(error.message).toContain("https://localhost:3080/health")
    expect(error.message).toContain("ca.pem")
    expect(error.message).toContain("chrome://certificate-manager")
    expect(error.message).not.toContain("top-secret")
  })

  it("says only that Legato is unreachable when a plain HTTP address cannot be reached", async () => {
    const fetcher = vi.fn<typeof fetch>().mockRejectedValue(new TypeError("Failed to fetch"))
    const client = new LegatoClient("http://localhost:3080", "top-secret", fetcher)

    const error = await client.discover().then(() => new Error("expected a failure"), (caught: unknown) => caught as Error)
    expect(error.message).toContain("Could not reach Legato at http://localhost:3080")
    expect(error.message).not.toContain("certificate")
  })

  it("finds the review loop that holds a pull request", async () => {
    const loop = { loop_id: "rl-0123456789ab", kind: "run", run_id: "wr-1", step_path: "open", phase: "reviewing", state: "open", held: false, outcome: "", link: "/workflows/runs/wr-1" }
    const fetcher = vi.fn<typeof fetch>().mockResolvedValue(new Response(JSON.stringify({ loop }), { status: 200 }))
    const client = new LegatoClient("http://localhost:3080", "top-secret", fetcher)

    await expect(client.activeReviewLoop("cpave3/legato", 42)).resolves.toEqual(loop)
    expect(fetcher.mock.calls[0][0]).toBe("http://localhost:3080/api/review-loops?repo=cpave3%2Flegato&pr=42")
  })

  it("says none holds it, and that an older Legato cannot say", async () => {
    const none = vi.fn<typeof fetch>().mockResolvedValue(new Response(JSON.stringify({ loop: null }), { status: 200 }))
    await expect(new LegatoClient("http://localhost:3080", "", none).activeReviewLoop("cpave3/legato", 42)).resolves.toBeNull()
    const older = vi.fn<typeof fetch>().mockResolvedValue(new Response("404 page not found", { status: 404 }))
    await expect(new LegatoClient("http://localhost:3080", "", older).activeReviewLoop("cpave3/legato", 42)).resolves.toBeUndefined()
  })

  it("asks for a page by its address, with a key read from the page", async () => {
    const view = { kind: { id: "github.pr" }, id: "a/b #1", values: [], runs: [], workflows: [], favorites: [] }
    const fetcher = vi.fn<typeof fetch>().mockResolvedValue(new Response(JSON.stringify(view), { status: 200 }))
    const client = new LegatoClient("http://localhost:3080", "t", fetcher)

    await expect(client.page("https://burnlite.dev/project/x", "LEG-1")).resolves.toEqual(view)
    expect(fetcher.mock.calls[0][0]).toBe("http://localhost:3080/api/page?url=https%3A%2F%2Fburnlite.dev%2Fproject%2Fx&key=LEG-1")
  })

  it("puts a kind of page's favourites in place of its list", async () => {
    const fetcher = vi.fn<typeof fetch>().mockResolvedValue(new Response(JSON.stringify({ kind: "github.pr", workflows: ["b", "a"] }), { status: 200 }))
    const client = new LegatoClient("http://localhost:3080", "t", fetcher)

    await expect(client.setPageFavorites("site:localhost:5173", ["b", "a"])).resolves.toEqual(["b", "a"])
    expect(fetcher).toHaveBeenCalledWith("http://localhost:3080/api/page-favorites/site%3Alocalhost%3A5173", {
      method: "PUT",
      headers: { authorization: "Bearer t", "content-type": "application/json" },
      body: JSON.stringify({ workflows: ["b", "a"] }),
    })
  })
})
