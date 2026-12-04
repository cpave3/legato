import { describe, expect, it } from "vitest"
import type { PageView, PageWorkflow, WorkflowRun } from "./legato"
import { artifactToRead, badgeOf, groupWorkflows, importBeforeStart, launchForm, liveAgentOf, missingInputs, openRunOf, pageIdentity, readableArtifact, refusalOf, showRun, startInputs, toggledFavorites } from "./page-model"

function workflow(name: string, fit: PageWorkflow["fit"], extra: Partial<PageWorkflow> = {}): PageWorkflow {
  return { name, title: name, fit, fills: [], asks: [], inputs: {}, ...extra }
}

function run(id: string, status: string, extra: Partial<WorkflowRun> = {}): WorkflowRun {
  return { id, workflow_name: "review-pr", workflow_title: "Review", inputs_json: "{}", status, current_step_id: "", created_at: "2026-12-04T00:00:00Z", ...extra }
}

const reviewLoop = workflow("review-loop", "ready", {
  title: "Review loop",
  fills: [{ input: "pr_number", value: "567" }, { input: "repo", value: "cpave3/legato" }],
  inputs: {
    repo: { type: "string", required: true },
    pr_number: { type: "integer", default: 0 },
    scope: { type: "string", default: "", choices: ["stack", "pr"] },
    reviewer: { type: "string", default: "" },
  },
})

function page(extra: Partial<PageView> = {}): PageView {
  return {
    kind: { id: "github.pr", site: "GitHub", label: "Pull request", plural: "pull requests" },
    id: "cpave3/legato #567",
    values: [{ name: "repo", type: "string", value: "cpave3/legato" }, { name: "pr_number", type: "integer", value: "567" }],
    runs: [], workflows: [], favorites: [], ...extra,
  }
}

describe("groupWorkflows", () => {
  it("lists favourites first in their order, then what fits by how much of the page it uses", () => {
    const view = page({
      favorites: ["standup", "discuss"],
      workflows: [
        workflow("triage", "needs", { fills: [{ input: "task", value: "LEG-1" }], asks: ["x"] }),
        workflow("review", "ready", { fills: [{ input: "repo", value: "a" }] }),
        workflow("feedback", "ready", { fills: [{ input: "repo", value: "a" }, { input: "pr_number", value: "1" }] }),
        workflow("discuss", "ready", { fills: [{ input: "repo", value: "a" }] }),
        workflow("standup", "other"),
        workflow("bump", "other"),
      ],
    })
    const groups = groupWorkflows(view)
    expect(groups.favorites.map((w) => w.name)).toEqual(["standup", "discuss"])
    expect(groups.ready.map((w) => w.name)).toEqual(["feedback", "review"])
    expect(groups.needs.map((w) => w.name)).toEqual(["triage"])
    expect(groups.other.map((w) => w.name)).toEqual(["bump"])
  })

  it("keeps the workflows whose title, name or description hold every word", () => {
    const view = page({ workflows: [workflow("review-pr", "ready", { title: "Review pull request" }), workflow("bump", "other", { description: "Update deps" })] })
    expect(groupWorkflows(view, "pull review").ready.map((w) => w.name)).toEqual(["review-pr"])
    expect(groupWorkflows(view, "deps").other.map((w) => w.name)).toEqual(["bump"])
    expect(Object.values(groupWorkflows(view, "deploy")).flat()).toEqual([])
  })
})

describe("launchForm", () => {
  it("shows the page's values apart, asks with choices up front and folds the rest", () => {
    const form = launchForm(reviewLoop, page())
    expect(form.given.map((g) => g.input)).toEqual(["pr_number", "repo"])
    expect(form.asked.map((f) => f.name)).toEqual(["scope"])
    expect(form.optional.map((f) => f.name)).toEqual(["reviewer"])
  })
})

describe("startInputs", () => {
  it("sends the page's values unless changed, and optional inputs only when given", () => {
    const notes = workflow("release-notes", "needs", {
      fills: [{ input: "repo", value: "cpave3/legato" }], asks: ["since"],
      inputs: { repo: { type: "string", required: true }, since: { type: "string", required: true }, draft: { type: "boolean", default: true } },
    })
    expect(missingInputs(notes, {})).toEqual(["since"])
    expect(missingInputs(notes, { since: " v1 " })).toEqual([])
    expect(startInputs(notes, { since: " v1 ", draft: "" })).toEqual({ repo: "cpave3/legato", since: "v1" })
    expect(startInputs(notes, { repo: "cpave3/staccato", since: "v1", draft: "false" })).toEqual({ repo: "cpave3/staccato", since: "v1", draft: "false" })
  })
})

describe("importBeforeStart", () => {
  const learn = workflow("learn", "ready", { fills: [{ input: "task", value: "AG-1", pending: true }], inputs: { task: { type: "task", required: true } } })
  const view = page({ ticket: { provider: "jira", key: "AG-1" } })

  it("imports the page's ticket when the task it fills is not on the board", () => {
    expect(importBeforeStart(learn, view, {})).toEqual({ provider: "jira", key: "AG-1" })
  })

  it("imports nothing when the operator names another task", () => {
    expect(importBeforeStart(learn, view, { task: "LEG-2" })).toBeNull()
  })
})

describe("runs", () => {
  it("says a run's state in the web UI's words", () => {
    expect(showRun(run("a", "running", { needs_attention: true })).label).toBe("Needs you")
    expect(showRun(run("a", "succeeded")).tone).toBe("done")
    const going = showRun(run("a", "running", { steps: [{ step_id: "a", title: "Prepare", status: "succeeded" }, { step_id: "b", title: "Review", status: "running" }, { step_id: "c", title: "Clean", status: "pending" }] }))
    expect(going.segments).toEqual(["ok", "live", "empty"])
    expect(going.now).toBe("Running “Review”")
  })

  it("opens a workflow's run that is still going instead of offering another", () => {
    const view = page({ runs: [run("old", "succeeded", { workflow_name: "discuss-pr" }), run("live", "waiting", { workflow_name: "discuss-pr" })] })
    expect(openRunOf(view, "discuss-pr")?.id).toBe("live")
    expect(openRunOf(view, "review-pr")).toBeUndefined()
  })

  it("reads a refusal and its link the way the web UI's start dialog does", () => {
    const refused = refusalOf({ run: run("a", "failed"), steps: [{ step_id: "loop", title: "Loop", status: "failed", error: "already in a review loop", error_link: "/workflows/runs/wr-1" }] })
    expect(refused).toEqual({ error: "already in a review loop", link: "/workflows/runs/wr-1" })
    expect(refusalOf({ run: run("a", "running") })).toBeNull()
  })

  it("reads the review output first, else the newest Markdown", () => {
    const artifact = (id: string, key: string, type = "text/markdown", created = "2026-12-01") => ({ id, run_id: "r", step_id: "s", attempt_id: "a", output_key: key, media_type: type, size_bytes: 1, digest: "d", created_at: created })
    expect(readableArtifact([artifact("1", "notes", "text/markdown", "2026-12-03"), artifact("2", "review")])?.id).toBe("2")
    expect(readableArtifact([artifact("1", "a", "text/markdown", "2026-12-01"), artifact("2", "b", "text/markdown", "2026-12-02")])?.id).toBe("2")
    expect(readableArtifact([artifact("1", "log", "text/plain")])).toBeNull()
  })
})

describe("badgeOf", () => {
  it("counts the runs that need the operator first, else those going", () => {
    expect(badgeOf(page({ runs: [run("a", "running", { needs_attention: true }), run("b", "running")] }))).toMatchObject({ text: "1", tone: "needs" })
    expect(badgeOf(page({ runs: [run("a", "running"), run("b", "running"), run("c", "succeeded")] }))).toMatchObject({ text: "2", tone: "live", title: "Legato · 2 runs going on cpave3/legato #567" })
    expect(badgeOf(page({ runs: [run("c", "succeeded")] })).text).toBe("")
    expect(badgeOf(null).text).toBe("")
  })
})

describe("toggledFavorites", () => {
  it("adds a workflow at the end, or takes it away", () => {
    expect(toggledFavorites(["a"], "b")).toEqual(["a", "b"])
    expect(toggledFavorites(["a", "b"], "a")).toEqual(["b"])
  })
})

describe("liveAgentOf", () => {
  const attempt = (id: string, extra: Record<string, string | undefined>) => ({ id, step_id: id, status: "running", ...extra })

  it("is the live attempt's agent, not the run's task", () => {
    const view = { run: run("a", "running", { task_id: "wf-card" }), attempts: [
      attempt("1", { agent_id: "old", task_id: "old", ended_at: "2026-12-04T00:01:00Z" }),
      attempt("2", { agent_id: "LEG-7", task_id: "LEG-7" }),
    ] }
    expect(liveAgentOf(view)).toBe("LEG-7")
  })

  // Every attempt carries the run's bookkeeping task; only one with an
  // agent session has agent_id.
  it("is none for a step with no agent, such as a merge wait", () => {
    const view = { run: run("a", "running", { task_id: "wf-card" }), attempts: [{ id: "1", step_id: "wait", status: "waiting", executor_type: "github.pr.wait", task_id: "wf-card" }] }
    expect(liveAgentOf(view)).toBeUndefined()
  })

  it("is none when every attempt ended, or the run did", () => {
    expect(liveAgentOf({ run: run("a", "running", { task_id: "wf-card" }), attempts: [attempt("1", { agent_id: "x", ended_at: "t" })] })).toBeUndefined()
    expect(liveAgentOf({ run: run("a", "succeeded"), attempts: [attempt("1", { agent_id: "x" })] })).toBeUndefined()
  })
})

describe("pageIdentity", () => {
  it("is the same for a pull request's Conversation and its Files changed", () => {
    expect(pageIdentity(page())).toBe("github.pr|cpave3/legato #567")
    expect(pageIdentity(undefined)).toBe("")
  })
})

describe("artifactToRead", () => {
  const artifact = (id: string, key: string, created: string) => ({ id, run_id: "r", step_id: "s", attempt_id: "a", output_key: key, media_type: "text/markdown", size_bytes: 1, digest: "d", created_at: created })

  it("reads the final review once it comes after notes, and nothing again while it is shown", () => {
    const notes = artifact("1", "notes", "2026-12-04T00:01:00Z")
    expect(artifactToRead([notes], undefined)?.id).toBe("1")
    expect(artifactToRead([notes], "1")).toBeNull()
    expect(artifactToRead([notes, artifact("2", "review", "2026-12-04T00:05:00Z")], "1")?.id).toBe("2")
    expect(artifactToRead([notes, artifact("2", "review", "2026-12-04T00:05:00Z")], "2")).toBeNull()
  })
})
