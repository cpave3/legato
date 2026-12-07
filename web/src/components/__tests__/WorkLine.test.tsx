import { cleanup, fireEvent, render, screen, within } from "@testing-library/react"
import { MemoryRouter } from "react-router-dom"
import { afterEach, describe, expect, it, vi } from "vitest"
import type { AgentInfo } from "../../lib/agentWire"
import type { AwayOn } from "../../lib/board-types"
import type { CardWork } from "../../lib/card-work-types"
import { workLook, workWhen, workWords } from "../../lib/cardWork"
import { stateText } from "../../lib/mission"
import surfaces from "../../lib/__tests__/fixtures/work-surfaces.json"
import { AgentSelect } from "../AgentSelect"
import { WorkLine, WorkStrip } from "../WorkLine"

afterEach(cleanup)

const cards = surfaces.cards as unknown as Record<string, CardWork>
const agent = (more: Partial<AgentInfo>): AgentInfo => ({ id: 1, task_id: "asks", task_title: "Rotate the key", status: "running", activity: "working", glance: "working", command: "claude", agent_kind: "claude-code", working_seconds: 0, waiting_seconds: 0, error_seconds: 0, ...more } as AgentInfo)

describe("the line beside an agent", () => {
  it.each(Object.entries(surfaces.agents))("says of %s what the card of its item says", (_, work) => {
    render(<WorkLine work={work as unknown as CardWork} />)
    const line = screen.getByTestId("work-line")
    expect(line.textContent).toContain(stateText(work))
    expect(line.textContent).toContain(work.reason)
    expect(cards[work.task_id].reason).toBe(work.reason)
  })

  it("marks an agent's row, beside its own state, and says it in the row's tooltip (LEG-873)", async () => {
    render(<AgentSelect agents={[agent({ work: cards.asks })]} selectedId="asks" onSelect={vi.fn()} />)
    const trigger = screen.getByRole("button", { name: /^Agent: Rotate the key, working/ })
    fireEvent.click(trigger)
    const row = await screen.findByRole("treeitem", { name: /Rotate the key/ })
    const words = workWords(cards.asks)
    const said = words.why ? `${words.state}: ${words.why}` : words.state
    expect(within(row).getByRole("img", { name: said })).toBeTruthy()
    expect(row.title.split("\n")).toContain(said)
  })

  it("tells a reason that opens with the state once", () => {
    render(<WorkLine work={{ ...cards.reviewed, reason: "Review pass 2 is running" }} />)
    expect(screen.getByTestId("work-line").textContent).toBe("▸Review pass 2 is running")
  })

  it("says in a line that what it says is last known", () => {
    render(<WorkLine work={{ ...cards.reviewed, behind: ["github"] }} />)
    expect(screen.getByTestId("work-line").textContent).toContain("last known")
    expect(screen.getByTestId("work-line").title).toContain("Last known")
  })

  it("is nothing for an agent of no item, a parked one's, or an older server's", () => {
    render(<WorkLine work={undefined} />)
    expect(screen.queryByTestId("work-line")).toBeNull()
  })
})

describe("a lane's look", () => {
  it("is one per lane, and plain for one this client does not know", () => {
    expect(Object.values(cards).filter((work) => work.lane).map((work) => workLook(work).glyph)).not.toContain("·")
    expect(workLook({ state: "dreaming", lane: "asleep" as never })).toEqual({ glyph: "·", tone: "plain", edge: "" })
  })

  it("says since when, and that it is last known", () => {
    const now = Date.parse("2026-11-30T05:21:08Z")
    expect(workWhen(cards.asks, now).text).toBe("12m")
    expect(workWhen({ ...cards.building, last_progress_at: "2026-11-30T05:16:08Z" }, now)).toEqual({ text: "5m ago", title: "Last progress 5m ago · as of 0s ago" })
    expect(workWhen({ ...cards.building, last_progress_at: undefined, behind: ["agents"] }, now).text).toBe("last known")
  })
})

describe("a decision of a card away on a worker", () => {
  const show = (work: CardWork, url?: string) => render(<MemoryRouter><WorkStrip work={work} away={{ worker: "vm-1", url } as AwayOn} /></MemoryRouter>)

  it("opens on the worker, where its address is known", () => {
    show(cards.away, "https://vm-1.lan:3080/board?highlight_task=w1")
    expect(screen.getByRole("link", { name: "Answer" }).getAttribute("href")).toBe("https://vm-1.lan:3080/board?highlight_task=w1")
    cleanup()
    show(cards.away)
    expect(screen.queryByRole("link")).toBeNull()
  })

  it("is the card's own action when it is to bring it home", () => {
    show({ ...cards.away, decision: { ...cards.away.decision!, kind: "bring_home", verb: "Bring home", target: "/board?highlight_task=away" } }, "https://vm-1.lan:3080/")
    expect(screen.queryByRole("link")).toBeNull()
    expect(screen.getByTestId("work-strip")).toBeTruthy()
  })
})
