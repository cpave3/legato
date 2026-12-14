import { describe, expect, it } from "vitest"
import type { WSMessage } from "../agentWire"
import { invalidationsFor } from "../querySync"

const base = "https://legato.local"
const keysOf = (message: WSMessage) => invalidationsFor(message, base).map(({ queryKey, exact }) => ({ queryKey: [...queryKey], exact }))

describe("invalidationsFor", () => {
  it("refreshes the Shipping list for a run's change, an Attention change and an agent's", () => {
    const shipping = { queryKey: [base, "shipping"], exact: true }
    for (const message of [{ type: "workflow_changed", workflow_run_id: "wr-1", kind: "review_loop" }, { type: "attention_changed" }, { type: "agents_changed" }] as WSMessage[]) {
      expect(keysOf(message)).toContainEqual(shipping)
    }
    expect(keysOf({ type: "workflow_changed", kind: "definitions" })).not.toContainEqual(shipping)
  })

  it("refreshes a run's own page and the run lists for a change of that run", () => {
    expect(keysOf({ type: "workflow_changed", workflow_run_id: "wr-1", workflow_step_id: "implement", kind: "step_started" })).toEqual([
      { queryKey: [base, "workflow-runs"], exact: false },
      { queryKey: [base, "workflow-stats"], exact: false },
      { queryKey: [base, "workflow-runs-of"], exact: false },
      { queryKey: [base, "workflow-run", "wr-1"], exact: true },
      { queryKey: [base, "navigation-summary"], exact: true },
      { queryKey: [base, "shipping"], exact: true },
      { queryKey: [base, "review-queue", false], exact: true },
      { queryKey: [base, "review-queue", true], exact: true },
      { queryKey: [base, "review-brief"], exact: false },
      { queryKey: [base, "review-pass-given"], exact: false },
      { queryKey: [base, "plans"], exact: true },
      { queryKey: [base, "designs"], exact: true },
    ])
  })

  it("reads what a review pass was given again wherever a run's details are read again (LEG-1076)", () => {
    const given = { queryKey: [base, "review-pass-given"], exact: false }
    for (const message of [{ type: "workflow_changed", workflow_run_id: "wr-1", kind: "review_loop" }, { type: "attention_changed" }, { type: "pr_status_changed" }, { type: "work_items_changed" }] as WSMessage[]) {
      expect(keysOf(message)).toContainEqual(given)
    }
    expect(keysOf({ type: "workflow_changed", kind: "definitions" })).not.toContainEqual(given)
  })

  it("refreshes every page that shows where a pull request stands when that changes", () => {
    const keys = keysOf({ type: "pr_status_changed" })
    for (const key of ["board", "task", "shipping", "workflow-run", "review-brief", "review-tour"]) {
      expect(keys.map(({ queryKey }) => queryKey[1])).toContain(key)
    }
    expect(keys).toContainEqual({ queryKey: [base, "review-queue", false], exact: true })
  })

  it("never reads the definitions again for a run's change", () => {
    for (const kind of [undefined, "", "advanced", "completed_step", "review_loop", "step_completed"]) {
      const keys = keysOf({ type: "workflow_changed", workflow_run_id: "wr-1", kind }).map((key) => key.queryKey[1])
      expect(keys).not.toContain("workflow-definitions")
      expect(keys).not.toContain("workflow-run-of")
    }
  })

  it("reads the definitions, their trigger states, the map and the evals checked against them again when a trigger or a file changes", () => {
    for (const kind of ["definitions", "trigger"]) {
      expect(keysOf({ type: "workflow_changed", kind })).toEqual([
        { queryKey: [base, "workflow-runs"], exact: false },
        { queryKey: [base, "workflow-stats"], exact: false },
        { queryKey: [base, "workflow-runs-of"], exact: false },
        { queryKey: [base, "navigation-summary"], exact: true },
        { queryKey: [base, "workflow-definitions"], exact: true },
        { queryKey: [base, "workflow-map"], exact: true },
        { queryKey: [base, "evals"], exact: true },
        { queryKey: [base, "eval"], exact: false },
        { queryKey: [base, "eval-scorecard"], exact: false },
      ])
    }
  })

  it("refreshes the review list, the tour and its handoff for a review change", () => {
    expect(keysOf({ type: "review_changed", tour_id: "tour-1" })).toEqual([
      { queryKey: [base, "review-queue", false], exact: true },
      { queryKey: [base, "review-queue", true], exact: true },
      { queryKey: [base, "review-tour", "tour-1"], exact: true },
      { queryKey: [base, "handoff", "tour-1"], exact: true },
      { queryKey: [base, "review-brief"], exact: false },
      { queryKey: [base, "review-brief-diff"], exact: false },
      { queryKey: [base, "navigation-summary"], exact: true },
    ])
    expect(keysOf({ type: "review_changed" })).toEqual([
      { queryKey: [base, "review-queue", false], exact: true },
      { queryKey: [base, "review-queue", true], exact: true },
      { queryKey: [base, "review-brief"], exact: false },
      { queryKey: [base, "review-brief-diff"], exact: false },
      { queryKey: [base, "review-tour"], exact: false },
      { queryKey: [base, "navigation-summary"], exact: true },
    ])
  })

  it("refreshes every revision of a design's page, the Designs page and the rail for a change of that design", () => {
    expect(keysOf({ type: "design_changed", design_id: "dz-1", task_id: "T-1", revision_id: "dr-1", kind: "comment" })).toEqual([
      { queryKey: [base, "design", "dz-1"], exact: false },
      { queryKey: [base, "designs"], exact: true },
      { queryKey: [base, "navigation-summary"], exact: true },
    ])
  })

  it("keeps what the other messages refresh", () => {
    expect(keysOf({ type: "plan_changed", plan_id: "p-1" })).toEqual([
      { queryKey: [base, "plans"], exact: true },
      { queryKey: [base, "plan", "p-1"], exact: false },
      { queryKey: [base, "navigation-summary"], exact: true },
    ])
    expect(keysOf({ type: "attention_changed" })).toEqual([
      { queryKey: [base, "attention"], exact: true },
      { queryKey: [base, "board"], exact: false },
      { queryKey: [base, "attention", "rail"], exact: true },
      { queryKey: [base, "workflow-run"], exact: false },
      { queryKey: [base, "review-pass-given"], exact: false },
      { queryKey: [base, "navigation-summary"], exact: true },
      { queryKey: [base, "shipping"], exact: true },
    ])
    expect(keysOf({ type: "approvals_changed" })).toEqual([
      { queryKey: [base, "approvals"], exact: true },
      { queryKey: [base, "reeve", "auto"], exact: true },
      { queryKey: [base, "peer-approvals"], exact: true },
      { queryKey: [base, "devices"], exact: true },
      { queryKey: [base, "navigation-summary"], exact: true },
    ])
    expect(keysOf({ type: "agent_ui_changed", task_id: "t-1", item_id: "i-1" })).toEqual([
      { queryKey: [base, "agent-ui-items", "t-1"], exact: true },
      { queryKey: [base, "agent-ui-item", "i-1"], exact: false },
    ])
    expect(keysOf({ type: "cards_changed" })).toEqual([
      { queryKey: [base, "board"], exact: false },
      { queryKey: [base, "task"], exact: false },
      { queryKey: [base, "designs"], exact: true },
    ])
    expect(keysOf({ type: "agent_stage_changed" })).toEqual([
      { queryKey: [base, "agents"], exact: true },
      { queryKey: [base, "board"], exact: false },
      { queryKey: [base, "agent-stage-history"], exact: false },
    ])
    expect(keysOf({ type: "agents_changed" })).toEqual([
      { queryKey: [base, "agents"], exact: true },
      { queryKey: [base, "job-clones"], exact: true },
      { queryKey: [base, "reeve"], exact: true },
      { queryKey: [base, "navigation-summary"], exact: true },
      { queryKey: [base, "board"], exact: false },
      { queryKey: [base, "preparing-agents"], exact: true },
      { queryKey: [base, "interrupted-agents"], exact: true },
      { queryKey: [base, "sessions"], exact: false },
      { queryKey: [base, "session"], exact: false },
      { queryKey: [base, "shipping"], exact: true },
    ])
    expect(keysOf({ type: "server_theme_changed" })).toEqual([
      { queryKey: [base, "meta"], exact: false },
      { queryKey: [base, "theme-preference"], exact: true },
      { queryKey: [base, "settings"], exact: true },
    ])
    expect(keysOf({ type: "settings_changed" })).toEqual([
      { queryKey: [base, "settings"], exact: true },
      { queryKey: [base, "config-settings"], exact: true },
      { queryKey: [base, "config-lists"], exact: true },
      { queryKey: [base, "review-presets"], exact: true },
      { queryKey: [base, "attention", "rail"], exact: true },
      { queryKey: [base, "macros"], exact: true },
      { queryKey: [base, "codeeval"], exact: true },
    ])
    expect(keysOf({ type: "update_changed" })).toEqual([{ queryKey: [base, "settings"], exact: true }, { queryKey: [base, "codeeval"], exact: true }])
    expect(keysOf({ type: "usage_changed" })).toEqual([{ queryKey: [base, "subscription-usage"], exact: true }, { queryKey: [base, "adapters"], exact: true }])
  })

  it("asks for nothing again for messages that carry their own state", () => {
    expect(keysOf({ type: "repository_cache" })).toEqual([])
    expect(keysOf({ type: "agent_list" })).toEqual([])
    expect(keysOf({ type: "agent_output" })).toEqual([])
  })

  it("reads only the scores of the runs and the scorecards of the evals eval_scores_changed names, or every one on a resync", () => {
    expect(keysOf({ type: "eval_scores_changed", run_ids: ["wr-1", "wr-2"], evals: ["health"] })).toEqual([
      { queryKey: [base, "workflow-run-scores", "wr-1"], exact: true },
      { queryKey: [base, "workflow-run-scores", "wr-2"], exact: true },
      { queryKey: [base, "eval-scorecard", "health"], exact: false },
      { queryKey: [base, "eval-trials", "health"], exact: true },
    ])
    expect(keysOf({ type: "eval_scores_changed", resync: true })).toEqual([
      { queryKey: [base, "workflow-run-scores"], exact: false },
      { queryKey: [base, "eval-scorecard"], exact: false },
      { queryKey: [base, "eval-trials"], exact: false },
    ])
  })
})
