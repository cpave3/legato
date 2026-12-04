// @vitest-environment jsdom
import { describe, expect, it, vi } from "vitest"
import { movedFavorite, renderFavorites } from "./favorites-view"

describe("movedFavorite", () => {
  it("moves a workflow up or down, or takes it out, and stops at the ends", () => {
    expect(movedFavorite(["a", "b", "c"], 1, -1)).toEqual(["b", "a", "c"])
    expect(movedFavorite(["a", "b", "c"], 1, 1)).toEqual(["a", "c", "b"])
    expect(movedFavorite(["a", "b", "c"], 1, 0)).toEqual(["a", "c"])
    expect(movedFavorite(["a", "b"], 0, -1)).toEqual(["a", "b"])
  })
})

describe("renderFavorites", () => {
  it("lists each kind of page by site, and sends a kind's new list", () => {
    const container = document.createElement("div")
    const onChange = vi.fn()
    renderFavorites(container, { kinds: [
      { id: "github.pr", site: "GitHub", label: "Pull request", plural: "pull requests", favorites: [{ name: "review-loop", title: "Review loop" }, { name: "gone", title: "gone", missing: true }] },
      { id: "github.repo", site: "GitHub", label: "Repository", plural: "repositories", favorites: [] },
      { id: "jira.issue", site: "Jira", label: "Jira issue", plural: "Jira issues", favorites: [] },
    ] }, onChange)

    expect([...container.querySelectorAll("h3")].map((h) => h.textContent)).toEqual(["GitHub", "Jira"])
    expect(container.textContent).toContain("Not found in Legato")
    expect(container.textContent).toContain("Star a workflow in the sidebar")
    container.querySelector<HTMLButtonElement>("[aria-label='Move down Review loop']")!.click()
    expect(onChange).toHaveBeenCalledWith("github.pr", ["gone", "review-loop"])
    container.querySelector<HTMLButtonElement>("[aria-label='Remove gone']")!.click()
    expect(onChange).toHaveBeenLastCalledWith("github.pr", ["review-loop"])
  })
})
