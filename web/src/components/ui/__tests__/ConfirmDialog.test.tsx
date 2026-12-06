import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react"
import { afterEach, describe, expect, it } from "vitest"

import { useConfirm } from "../useConfirm"

function Harness({ onAnswer, destructive = true }: { onAnswer: (answer: boolean) => void; destructive?: boolean }) {
  const { confirm, dialog } = useConfirm()
  return (
    <>
      <button onClick={() => { void confirm({ title: "Kill agent", message: "Kill this agent session?", confirmLabel: "Kill", destructive }).then(onAnswer) }}>ask</button>
      {dialog}
    </>
  )
}

afterEach(cleanup)

describe("useConfirm", () => {
  it.each([true, false])("resolves true when confirmed, with destructive=%s styling", async (destructive) => {
    const answers: boolean[] = []
    render(<Harness destructive={destructive} onAnswer={(a) => answers.push(a)} />)
    fireEvent.click(screen.getByText("ask"))
    expect(screen.getByRole("dialog", { name: "Kill agent" })).toBeTruthy()
    expect(screen.getByText("Kill this agent session?").className.split(" ")).toContain("text-lw-text")
    const verb = screen.getByRole("button", { name: "Kill" })
    const classes = verb.className.split(" ")
    if (destructive) {
      expect(classes).toEqual(expect.arrayContaining(["text-lw-danger", "border-lw-line-strong", "bg-transparent"]))
    } else {
      expect(classes).toContain("bg-lw-accent")
      expect(classes).not.toContain("text-lw-danger")
    }
    fireEvent.click(verb)
    await waitFor(() => expect(answers).toEqual([true]))
    expect(screen.queryByRole("dialog")).toBeNull()
  })

  it("resolves false on Cancel and on Escape", async () => {
    const answers: boolean[] = []
    render(<Harness onAnswer={(a) => answers.push(a)} />)
    fireEvent.click(screen.getByText("ask"))
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }))
    await waitFor(() => expect(answers).toEqual([false]))

    fireEvent.click(screen.getByText("ask"))
    fireEvent.keyDown(document, { key: "Escape" })
    await waitFor(() => expect(answers).toEqual([false, false]))
    expect(screen.queryByRole("dialog")).toBeNull()
  })
})
