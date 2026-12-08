import { QueryClientProvider } from "@tanstack/react-query"
import { renderHook, waitFor } from "@testing-library/react"
import type { ReactNode } from "react"
import { afterEach, describe, expect, it, vi } from "vitest"
import { createQueryClient } from "../../lib/query"
import { invalidationsFor } from "../../lib/querySync"
import type { RunScores } from "../../lib/evalScores"
import { useRunScores } from "../useRunScores"

const { fetchRunScores } = vi.hoisted(() => ({ fetchRunScores: vi.fn() }))
vi.mock("../../lib/evalScores", async (original) => ({ ...(await original<object>()), fetchRunScores }))
vi.mock("../useServer", () => ({ useServer: () => ({ baseUrl: "" }) }))

afterEach(() => fetchRunScores.mockReset())

const scores = (status: string): RunScores => ({ run_id: "wr-1", scores: [{
  id: 1, run_id: "wr-1", scorer: "issues", scorer_digest: "d", kind: "check", eval: "health", eval_digest: "e", subject_digest: "s",
  status, type: "pass", value: null, pass: null, reason: "", by: "auto", tries: 1, created_ms: 0, updated_ms: 0,
  evidence: {}, coverage: {}, observed_variant: {},
}] })

// The Scores card reads a run's scores, and again when any process writes
// them (eval_scores_changed), with no reload (LEG-934).
describe("useRunScores", () => {
  it("reads a run's scores again when eval_scores_changed names it, or resyncs", async () => {
    fetchRunScores.mockResolvedValueOnce(scores("pending")).mockResolvedValueOnce(scores("scored")).mockResolvedValueOnce(scores("unknown"))
    const client = createQueryClient()
    const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>
    const { result } = renderHook(() => useRunScores("wr-1"), { wrapper })
    await waitFor(() => expect(result.current.scores?.scores[0].status).toBe("pending"))

    const apply = (message: Parameters<typeof invalidationsFor>[0]) => {
      for (const { queryKey, exact } of invalidationsFor(message, "")) void client.invalidateQueries({ queryKey, exact })
    }
    apply({ type: "eval_scores_changed", run_ids: ["other"] })
    apply({ type: "workflow_changed", workflow_run_id: "wr-1", kind: "advanced" })
    expect(fetchRunScores).toHaveBeenCalledTimes(1)
    apply({ type: "eval_scores_changed", run_ids: ["wr-1"], evals: ["health"] })
    await waitFor(() => expect(result.current.scores?.scores[0].status).toBe("scored"))
    apply({ type: "eval_scores_changed", resync: true })
    await waitFor(() => expect(result.current.scores?.scores[0].status).toBe("unknown"))
  })
})
