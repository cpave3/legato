import { cleanup, fireEvent, render, screen } from "@testing-library/react"
import { Link, MemoryRouter, Route, Routes } from "react-router-dom"
import { afterEach, describe, expect, it } from "vitest"

import { useKeptDraft, type WorkflowDocument } from "../useWorkflowDocument"

// Leaving the editor by a link asks only while something is unsaved; the
// editor page's own tests cover the dialog (WorkflowEdit.test.tsx).

const doc = { key: "legato:workflow-draft:test:edit:ship", text: "name: ship\n", digest: "d1", draft: null, draftRead: true } as unknown as WorkflowDocument

function Editor({ dirty }: { dirty: boolean }) {
  const { dialog } = useKeptDraft(doc, dirty)
  return <>
    <p>Editing</p>
    <Link to="/workflows">All workflows</Link>
    {dialog}
  </>
}

function app(dirty: boolean) {
  return render(<MemoryRouter initialEntries={["/workflows/ship/edit"]}>
    <Routes>
      <Route path="/workflows/ship/edit" element={<Editor dirty={dirty} />} />
      <Route path="/workflows" element={<p>The list</p>} />
    </Routes>
  </MemoryRouter>)
}

describe("leaving the workflow editor", () => {
  afterEach(() => { cleanup(); localStorage.clear() })

  it("asks nothing when there is nothing unsaved", async () => {
    app(false)
    fireEvent.click(screen.getByRole("link", { name: "All workflows" }))
    expect(await screen.findByText("The list")).toBeTruthy()
    expect(screen.queryByRole("dialog")).toBeNull()
  })
})
