import "@testing-library/jest-dom/vitest"
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { MemoryRouter, Route, Routes } from "react-router-dom"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { PlanPage } from "../PlanPage"
import type { PlanComment, PlanDesign, PlanQuestion, PlanRevision } from "../../lib/plan"

const { refresh, addPlanComment, updatePlanComment, askPlanQuestion, respondToPlanQuestion, planAction, initializeMermaid, renderMermaid, renderWiremark } = vi.hoisted(() => ({
  refresh: vi.fn(async () => undefined),
  addPlanComment: vi.fn(),
  updatePlanComment: vi.fn(),
  askPlanQuestion: vi.fn(),
  respondToPlanQuestion: vi.fn(),
  planAction: vi.fn(),
  initializeMermaid: vi.fn(),
  renderMermaid: vi.fn(),
  renderWiremark: vi.fn(),
}))
const { goTo } = vi.hoisted(() => ({ goTo: vi.fn() }))

const markdown = "# Block comments\n\nRepeat this paragraph.\n\nRepeat this paragraph.\n\n- First nested item\n- Second nested item\n\n```go\nfmt.Println(\"hello\")\n```\n"
const secondStart = markdown.lastIndexOf("Repeat this paragraph.")
let planRevisions: PlanRevision[] = []
const planData = {
  plan: { id:"pl-1", task_id:"T-1", name:"", title:"Block comments", summary:"", status:"proposed", latest_revision:1, created_at:"", updated_at:"", kind:"plan" as string },
  revision: { id:"rev-1", plan_id:"pl-1", revision:1, markdown, manifest_json:"{}", created_at:"" },
  questions: [] as PlanQuestion[], responses: [], comments: [] as PlanComment[], messages: [],
  designs: undefined as PlanDesign[] | undefined, content_origin: undefined as string | undefined,
}

vi.mock("mermaid",()=>({default:{initialize:initializeMermaid,render:renderMermaid}}))
vi.mock("@wiremark/core",()=>({render:renderWiremark}))
vi.mock("../../hooks/useServer",()=>({useServer:()=>({baseUrl:""})}))
vi.mock("../../hooks/useRunningAgent",()=>({useSubjectAgent:goTo}))
vi.mock("../../hooks/usePlan",()=>({usePlan:()=>({data:planData,loading:false,error:null,refresh}),usePlanRevisions:()=>({data:planRevisions,loading:false,error:null,refresh})}))
vi.mock("../../lib/plan", async importOriginal => {
  const actual = await importOriginal<typeof import("../../lib/plan")>()
  return {...actual,addPlanComment,updatePlanComment,askPlanQuestion,respondToPlanQuestion,planAction}
})

afterEach(cleanup)
beforeEach(()=>{
  goTo.mockReset().mockReturnValue({live:null,ended:null,related:[],loading:false})
  planData.revision.markdown=markdown
  planData.revision.revision=1
  planData.revision.id="rev-1"
  planData.plan.latest_revision=1
  planData.plan.status="proposed"
  planData.plan.kind="plan"
  planRevisions=[]
  planData.comments=[]
  planData.questions=[]
  planData.designs=undefined
  planData.content_origin=undefined
  refresh.mockClear(); addPlanComment.mockReset(); updatePlanComment.mockReset(); askPlanQuestion.mockReset(); respondToPlanQuestion.mockReset(); planAction.mockReset(); renderMermaid.mockReset(); renderWiremark.mockReset()
  renderMermaid.mockResolvedValue({svg:"<svg><text>Rendered diagram</text></svg>"})
  renderWiremark.mockReturnValue({svg:"<svg><text>Rendered mockup</text></svg>",diagnostics:[]})
  addPlanComment.mockResolvedValue({id:"comment-1",revision_id:"rev-1",body:"Clarify this",selection_start:secondStart,selection_end:secondStart+22,selected_text:"Repeat this paragraph.",prefix:"",suffix:"",created_at:""})
  askPlanQuestion.mockResolvedValue({thread_id:"thread-1"})
})

function renderPage(entry="/plans/pl-1"){return render(<MemoryRouter initialEntries={[entry]}><Routes><Route path="/plans/:planId" element={<PlanPage/>}/><Route path="/plans" element={<div>queue</div>}/></Routes></MemoryRouter>)}

describe("PlanPage Go to agent",()=>{
  it("leads the header's actions with Go to agent, to the plan's task's live agent",()=>{
    goTo.mockReturnValue({live:{id:1,task_id:"T-1",task_title:"Block comments",status:"running"},ended:null,related:[],loading:false})
    renderPage()
    expect(goTo).toHaveBeenCalledWith({taskId:"T-1"})
    const link=screen.getByRole("link",{name:"Go to agent"})
    expect(link.getAttribute("href")).toBe("/agents?task=T-1")
    const actions=link.closest("[data-plan-actions]")!
    expect(actions.firstElementChild).toBe(link)
  })
})

describe("PlanPage block comments",()=>{

  it("anchors a comment to the selected occurrence and shows its draft thread",async()=>{
    renderPage()
    const repeated=screen.getAllByRole("button",{name:/Comment on paragraph beginning Repeat this paragraph/})
    fireEvent.click(repeated[1])
    expect(screen.getAllByRole("button",{name:/Comment on paragraph beginning Repeat this paragraph/})[1].getAttribute("aria-pressed")).toBe("true")

    const composer=screen.getByLabelText("Comment on selected block")
    fireEvent.change(composer,{target:{value:"Clarify this"}})
    fireEvent.keyDown(composer,{key:"Enter",metaKey:true})

    await waitFor(()=>expect(addPlanComment).toHaveBeenCalledWith("","pl-1",expect.objectContaining({
      body:"Clarify this",selection_start:secondStart,selection_end:secondStart+22,selected_text:"Repeat this paragraph.",
    })))
    expect(await screen.findByText("Clarify this")).toBeTruthy()
    expect(screen.getByText("Draft")).toBeTruthy()
    expect(screen.getAllByRole("button",{name:/Comment on paragraph beginning Repeat this paragraph/})[1].getAttribute("data-commented")).toBe("draft")
  })

  it("renders one control for an outer list rather than controls for nested items",()=>{
    renderPage()
    expect(screen.getAllByRole("button",{name:/Comment on list beginning/})).toHaveLength(1)
    expect(screen.queryByRole("button",{name:/Comment on list item beginning/})).toBeNull()
  })

  it("anchors comments directly to an outer fenced code block",async()=>{
    renderPage()
    const selector=screen.getByRole("button",{name:/Comment on code block beginning/})
    fireEvent.click(selector)
    const composer=screen.getByLabelText("Comment on selected block")
    fireEvent.change(composer,{target:{value:"Rename this call"}})
    fireEvent.keyDown(composer,{key:"Enter",metaKey:true})
    const fenced="```go\nfmt.Println(\"hello\")\n```"
    const start=markdown.indexOf(fenced)
    await waitFor(()=>expect(addPlanComment).toHaveBeenCalledWith("","pl-1",expect.objectContaining({selection_start:start,selection_end:start+fenced.length,selected_text:fenced})))
  })

  it("renders Mermaid fences as diagrams while preserving exact whole-fence byte anchors",async()=>{
    const originalMarkdown=planData.revision.markdown
    const mermaidFence="```mermaid\ngraph TD\n  A --> B\n```"
    const goFence="```go\nfmt.Println(\"still code\")\n```"
    planData.revision.markdown=`# Dïagrams\n\n${mermaidFence}\n\n${goFence}\n`
    const characterStart=planData.revision.markdown.indexOf(mermaidFence)
    const byteStart=new TextEncoder().encode(planData.revision.markdown.slice(0,characterStart)).length
    const byteEnd=byteStart+new TextEncoder().encode(mermaidFence).length
    addPlanComment.mockResolvedValue({id:"diagram-comment",revision_id:"rev-1",body:"Clarify this flow",selection_start:byteStart,selection_end:byteEnd,selected_text:mermaidFence,prefix:"",suffix:"",created_at:""})

    renderPage()

    expect(await screen.findByText("Rendered diagram")).toBeTruthy()
    expect(screen.getByText('fmt.Println("still code")')).toBeTruthy()
    expect(renderMermaid).toHaveBeenCalledWith(expect.stringMatching(/^mermaid-diagram-/),"graph TD\n  A --> B\n")
    expect(renderMermaid.mock.calls.every(([,source])=>source==="graph TD\n  A --> B\n")).toBe(true)

    const diagramControl=screen.getAllByRole("button",{name:/Comment on code block beginning/})[0]
    fireEvent.click(diagramControl)
    const composer=screen.getByLabelText("Comment on selected block")
    fireEvent.change(composer,{target:{value:"Clarify this flow"}})
    fireEvent.keyDown(composer,{key:"Enter",metaKey:true})

    await waitFor(()=>expect(addPlanComment).toHaveBeenCalledWith("","pl-1",{
      body:"Clarify this flow",selection_start:byteStart,selection_end:byteEnd,selected_text:mermaidFence,
    }))
    expect(await screen.findByText("Clarify this flow")).toBeTruthy()
    expect(screen.getAllByRole("button",{name:/Comment on code block beginning/})[0].getAttribute("data-commented")).toBe("draft")

    fireEvent.click(screen.getByRole("button",{name:"Request changes"}))
    await waitFor(()=>expect(planAction).toHaveBeenCalledWith("","pl-1","request-changes",undefined))
    planData.revision.markdown=originalMarkdown
  })

  it("renders Wiremark fences while preserving exact anchors and stable mockups",async()=>{
    const wireframeFence="```wireframe\nWireframe mobile\n  Button \"Approve\" contained\n```"
    planData.revision.markdown=`# Møckup\n\n${wireframeFence}\n`
    const characterStart=planData.revision.markdown.indexOf(wireframeFence)
    const byteStart=new TextEncoder().encode(planData.revision.markdown.slice(0,characterStart)).length
    const byteEnd=byteStart+new TextEncoder().encode(wireframeFence).length
    addPlanComment.mockResolvedValue({id:"mockup-comment",revision_id:"rev-1",body:"Adjust this screen",selection_start:byteStart,selection_end:byteEnd,selected_text:wireframeFence,prefix:"",suffix:"",created_at:""})

    renderPage()

    expect(await screen.findByText("Rendered mockup")).toBeTruthy()
    expect(renderWiremark).toHaveBeenCalledWith("Wireframe mobile\n  Button \"Approve\" contained\n",{theme:"dark",interactive:true})
    const mockup=screen.getByRole("img",{name:"Wiremark mockup"})
    const settledRenderCount=renderWiremark.mock.calls.length
    fireEvent.change(screen.getByLabelText("Ask the agent"),{target:{value:"Why?"}})
    await new Promise(resolve=>setTimeout(resolve,0))
    expect(renderWiremark).toHaveBeenCalledTimes(settledRenderCount)
    expect(screen.getByRole("img",{name:"Wiremark mockup"})).toBe(mockup)

    fireEvent.click(screen.getByRole("button",{name:/Comment on code block beginning/}))
    expect(renderWiremark).toHaveBeenCalledTimes(settledRenderCount)
    expect(screen.getByRole("img",{name:"Wiremark mockup"})).toBe(mockup)
    fireEvent.change(screen.getByLabelText("Comment on selected block"),{target:{value:"Adjust this screen"}})
    expect(renderWiremark).toHaveBeenCalledTimes(settledRenderCount)
    fireEvent.keyDown(screen.getByLabelText("Comment on selected block"),{key:"Enter",metaKey:true})
    await waitFor(()=>expect(addPlanComment).toHaveBeenCalledWith("","pl-1",{
      body:"Adjust this screen",selection_start:byteStart,selection_end:byteEnd,selected_text:wireframeFence,
    }))
  })

  it("keeps mockup comments and plan actions usable when Wiremark rejects malformed source",async()=>{
    planData.revision.markdown="```wireframe\nWireframe mobile\n  FancyPanel\n```\n"
    renderWiremark.mockImplementation(()=>{throw new Error("Unknown component FancyPanel at line 2")})

    renderPage()

    expect((await screen.findByRole("alert")).textContent).toContain("Unknown component FancyPanel at line 2")
    fireEvent.click(screen.getByRole("button",{name:/Comment on code block beginning/}))
    expect(screen.getByLabelText("Comment on selected block")).toBeTruthy()
    expect(screen.getByRole("button",{name:"Approve"})).toBeTruthy()
  })

  it("keeps rendered Mermaid diagrams mounted through sidebar typing and block selection",async()=>{
    planData.revision.markdown="# Flow\n\n```mermaid\ngraph TD\nA-->B\n```\n\nFinish.\n"

    renderPage()

    expect(await screen.findByText("Rendered diagram")).toBeTruthy()
    const diagram=screen.getByRole("img",{name:"Mermaid diagram"})
    fireEvent.click(screen.getByRole("button",{name:"Expand Mermaid diagram"}))
    const settledRenderCount=renderMermaid.mock.calls.length
    const question=screen.getByLabelText("Ask the agent") as HTMLTextAreaElement
    const comment=screen.getByLabelText("General comment") as HTMLTextAreaElement

    fireEvent.change(question,{target:{value:"W"}})
    fireEvent.change(question,{target:{value:"Why?"}})
    fireEvent.change(comment,{target:{value:"Note"}})
    fireEvent.click(screen.getByRole("button",{name:/Comment on code block beginning/}))
    fireEvent.change(screen.getByLabelText("Comment on selected block"),{target:{value:"Diagram note"}})
    const heading=screen.getByRole("button",{name:/Comment on heading beginning Flow/})
    const paragraph=screen.getByRole("button",{name:/Comment on paragraph beginning Finish/})
    fireEvent.mouseDown(heading,{button:0})
    fireEvent.mouseEnter(paragraph,{buttons:1})
    fireEvent.mouseUp(paragraph)
    await new Promise(resolve=>setTimeout(resolve,0))

    expect(question.value).toBe("Why?")
    expect(renderMermaid).toHaveBeenCalledTimes(settledRenderCount)
    expect(screen.getByRole("img",{name:"Mermaid diagram"})).toBe(diagram)
    expect(screen.getByRole("dialog",{name:"Expanded Mermaid diagram"})).toBeTruthy()

    planData.revision.markdown=planData.revision.markdown.replace("A-->B","A-->C")
    fireEvent.change(question,{target:{value:"Why changed?"}})
    await waitFor(()=>expect(renderMermaid).toHaveBeenCalledTimes(settledRenderCount+1))
    expect(renderMermaid).toHaveBeenLastCalledWith(expect.stringMatching(/^mermaid-diagram-/),"graph TD\nA-->C\n")
  })

  it("renders duplicate and case-insensitive Mermaid fences independently without treating inline or unknown code as diagrams",async()=>{
    const originalMarkdown=planData.revision.markdown
    planData.revision.markdown="`mermaid`\n\n```MERMAID\ngraph TD\nA-->B\n```\n\n```mermaid\ngraph TD\nA-->B\n```\n\n```unknown\nmermaid\n```\n\n```\nmermaid\n```\n"

    renderPage()

    await waitFor(()=>expect(screen.getAllByRole("img",{name:"Mermaid diagram"})).toHaveLength(2))
    const renderIDs=renderMermaid.mock.calls.map(([id])=>id)
    expect(new Set(renderIDs).size).toBe(renderIDs.length)
    expect(renderMermaid.mock.calls.every(([,source])=>source==="graph TD\nA-->B\n")).toBe(true)
    expect(screen.getAllByRole("button",{name:/Comment on code block beginning/})).toHaveLength(4)
    expect(screen.getAllByText("mermaid").length).toBeGreaterThanOrEqual(3)
    planData.revision.markdown=originalMarkdown
  })

  it("keeps diagram comments and plan actions usable when Mermaid rejects malformed source",async()=>{
    const originalMarkdown=planData.revision.markdown
    planData.revision.markdown="```mermaid\nnot valid mermaid\n```\n"
    renderMermaid.mockRejectedValue(new Error("Parse error"))

    renderPage()

    expect(await screen.findByText("Diagram could not be rendered. Mermaid source:")).toBeTruthy()
    expect(screen.getByText("not valid mermaid")).toBeTruthy()
    const control=screen.getByRole("button",{name:/Comment on code block beginning/})
    fireEvent.click(control)
    expect(screen.getByLabelText("Comment on selected block")).toBeTruthy()
    expect(screen.getByRole("button",{name:"Approve"})).toBeTruthy()
    planData.revision.markdown=originalMarkdown
  })

  it("drag-selects a contiguous range of outer blocks",async()=>{
    renderPage()
    const first=screen.getByRole("button",{name:/Comment on heading beginning Block comments/})
    fireEvent.mouseDown(first,{button:0})
    const second=screen.getAllByRole("button",{name:/Comment on paragraph beginning Repeat this paragraph/})[0]
    fireEvent.mouseEnter(second,{buttons:1})
    fireEvent.mouseUp(second)

    expect(screen.getByRole("button",{name:/Comment on heading beginning Block comments/}).getAttribute("aria-pressed")).toBe("true")
    expect(screen.getAllByRole("button",{name:/Comment on paragraph beginning Repeat this paragraph/})[0].getAttribute("aria-pressed")).toBe("true")
    const composer=screen.getByLabelText("Comment on selected blocks")
    fireEvent.change(composer,{target:{value:"Treat these together"}})
    fireEvent.keyDown(composer,{key:"Enter",metaKey:true})
    const end=markdown.indexOf("Repeat this paragraph.")+22
    await waitFor(()=>expect(addPlanComment).toHaveBeenCalledWith("","pl-1",expect.objectContaining({
      selection_start:0,selection_end:end,selected_text:markdown.slice(0,end),
    })))
  })

  it("edits an anchored comment without changing its lifecycle",async()=>{
    planData.comments=[{id:"existing",revision_id:"rev-1",body:"Typo here",selection_start:secondStart,selection_end:secondStart+22,selected_text:"Repeat this paragraph.",prefix:"",suffix:"",submitted_at:"2026-01-01",created_at:""}]
    updatePlanComment.mockResolvedValue({...planData.comments[0],body:"Fixed wording"})
    renderPage()
    const thread=screen.getByLabelText("Block comment thread")
    fireEvent.click(within(thread).getByRole("button",{name:"Edit comment"}))
    const editor=within(thread).getByLabelText("Edit comment")
    fireEvent.change(editor,{target:{value:"Fixed wording"}})
    fireEvent.keyDown(editor,{key:"Enter",metaKey:true})
    await waitFor(()=>expect(updatePlanComment).toHaveBeenCalledWith("","pl-1","existing","Fixed wording"))
    expect(await screen.findByText("Submitted")).toBeTruthy()
    expect(screen.getByText("Fixed wording")).toBeTruthy()
    planData.comments=[]
  })

  it("shows saved general feedback at the bottom of the document",async()=>{
    renderPage()
    const composer=screen.getByLabelText("General comment")
    addPlanComment.mockResolvedValue({id:"general",revision_id:"rev-1",body:"Overall note",selected_text:"",prefix:"",suffix:"",created_at:""})
    fireEvent.change(composer,{target:{value:"Overall note"}})
    fireEvent.keyDown(composer,{key:"Enter",ctrlKey:true})
    const section=await screen.findByRole("region",{name:"General feedback"})
    expect(within(section).getByText("Overall note")).toBeTruthy()
    expect(screen.queryByLabelText("General comments")).toBeNull()
  })

  it("does not show prior-revision general feedback in the current document",()=>{
    planData.comments=[{id:"old-general",revision_id:"rev-0",body:"Old overall note",selected_text:"",prefix:"",suffix:"",created_at:""}]
    renderPage()
    expect(screen.queryByRole("region",{name:"General feedback"})).toBeNull()
    planData.comments=[]
  })

  it("lets mobile header actions wrap without forcing page overflow",()=>{
    const { container }=renderPage()
    expect(container.querySelector("[data-plan-actions]")?.className).toContain("flex-wrap")
    expect(container.querySelector("[data-plan-actions]")?.className).toContain("w-full")
  })

  it("approves with cleanup unchecked by default or checked by the reviewer",async()=>{
    renderPage()
    const checkbox=screen.getByRole("checkbox",{name:/Clean up plan files/})
    expect((checkbox as HTMLInputElement).checked).toBe(false)
    fireEvent.click(checkbox)
    fireEvent.click(screen.getByRole("button",{name:"Approve"}))
    await waitFor(()=>expect(planAction).toHaveBeenCalledWith("","pl-1","approve",{cleanup_after_implementation:true}))
  })

  it("submits Q&A with Cmd+Enter and Ctrl+Enter but not plain Enter",async()=>{
    renderPage()
    const input=screen.getByLabelText("Ask the agent")
    fireEvent.change(input,{target:{value:"First question"}})
    fireEvent.keyDown(input,{key:"Enter"})
    expect(askPlanQuestion).not.toHaveBeenCalled()
    fireEvent.keyDown(input,{key:"Enter",metaKey:true})
    await waitFor(()=>expect(askPlanQuestion).toHaveBeenCalledWith("","pl-1","First question"))
    const success = await screen.findByRole("status")
    expect(success.textContent).toContain("Question sent")
    expect(success.className).toContain("text-lw-live")

    askPlanQuestion.mockResolvedValueOnce({thread_id:"thread-2",warning:"Agent delivery is delayed"})
    fireEvent.change(input,{target:{value:"Second question"}})
    fireEvent.keyDown(input,{key:"Enter",ctrlKey:true})
    await waitFor(()=>expect(askPlanQuestion).toHaveBeenCalledWith("","pl-1","Second question"))
    const warning = await screen.findByRole("status")
    expect(warning.textContent).toContain("Agent delivery is delayed")
    expect(warning.className).toContain("text-lw-needs")
    expect(askPlanQuestion).toHaveBeenCalledTimes(2)
  })
})

it("opens phone feedback as a modal and restores its trigger on Escape", async () => {
  vi.stubGlobal("matchMedia", vi.fn(() => ({ matches: true, addEventListener: vi.fn(), removeEventListener: vi.fn() })))
  try {
    renderPage()
    const trigger = screen.getByRole("button", {name: "Feedback"})
    trigger.focus()
    fireEvent.click(trigger)
    const dialog = screen.getByRole("dialog", {name: "Plan feedback"})
    expect(dialog.contains(document.activeElement)).toBe(true)
    fireEvent.keyDown(document, {key: "Escape"})
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull())
    await waitFor(() => expect(document.activeElement).toBe(trigger))
  } finally {
    cleanup()
    vi.unstubAllGlobals()
  }
})

it.each([false, true])("keeps phone plan actions visible and submits cleanup=%s", async (cleanupAfterImplementation) => {
  // Model the base Tailwind utility; jsdom does not load the app stylesheet.
  const style = document.createElement("style")
  style.textContent = ".hidden { display: none; }"
  document.head.append(style)
  try {
    renderPage()
    expect(screen.getByText("Reject", {selector: "button"})).toBeVisible()
    const cleanupChoice = screen.getByLabelText("Clean up plan files after implementation")
    expect(cleanupChoice).toBeVisible()
    expect(cleanupChoice).not.toBeChecked()
    if (cleanupAfterImplementation) fireEvent.click(cleanupChoice)
    fireEvent.click(screen.getByRole("button", {name: "Approve"}))
    await waitFor(() => expect(planAction).toHaveBeenCalledWith("", "pl-1", "approve", {cleanup_after_implementation: cleanupAfterImplementation}))
  } finally {
    style.remove()
  }
})

it("leaves the desktop feedback panel nonmodal", () => {
  renderPage()
  fireEvent.click(screen.getByRole("button", {name: "Feedback"}))
  expect(screen.queryByRole("dialog")).toBeNull()
  expect(document.body.style.overflow).not.toBe("hidden")
  fireEvent.change(screen.getByLabelText("General comment"), {target: {value: "Desktop draft"}})
  expect(screen.getByLabelText("General comment")).toHaveValue("Desktop draft")
})

describe("PlanPage as a document surface (LEG-766)", () => {
  const spec = "# AG-123 spec\n\nThe store is SQLite.\n\nNo replication.\n"
  const finding = (over: Partial<PlanComment>): PlanComment => ({ id:"c", revision_id:"rev-2", body:"", selected_text:"", prefix:"", suffix:"", created_at:"", author_kind:"critic", resolution:"open", round:2, ...over })

  function publishedSpec() {
    planData.plan.status="published"
    planData.plan.kind="spec"
    planData.plan.latest_revision=2
    planData.revision.revision=2
    planData.revision.id="rev-2"
    planData.revision.markdown=spec
    const start=spec.indexOf("The store is SQLite.")
    planData.comments=[
      finding({ id:"f1", severity:"blocking", title:"Which driver?", detail:"Name the SQLite driver.", selection_start:start, selection_end:start+5, selected_text:"The s" }),
      finding({ id:"f2", severity:"minor", title:"Say who reads it", resolution:"edited", resolution_quote:"readers" }),
      finding({ id:"f0", revision_id:"rev-1", round:1, severity:"blocking", title:"Which store?", selected_text:"Store the rows.", resolution:"edited", resolution_quote:"The store is SQLite." }),
    ]
  }

  it("shows a published spec's kind, no verdict actions, and its findings read-only on their blocks", () => {
    publishedSpec()
    renderPage()
    expect(screen.getByText("Spec")).toBeTruthy()
    expect(screen.queryByRole("button", {name: "Approve"})).toBeNull()
    const thread = screen.getByText("Which driver?").closest("[aria-label='Block comment thread']")
    expect(thread).toBeTruthy()
    expect(within(thread as HTMLElement).getByText("Name the SQLite driver.")).toBeTruthy()
    expect(within(thread as HTMLElement).queryByRole("button", {name: "Edit comment"})).toBeNull()
    expect(screen.getByRole("region", {name: "Critic's findings on the whole document"})).toHaveTextContent("Say who reads it")
    // Round 1's finding, on revision 1, shows how it was resolved and what it was about.
    const earlier = screen.getByText("Which store?").closest("[data-critic-finding]") as HTMLElement
    expect(earlier).toHaveTextContent("Store the rows.")
    expect(earlier).toHaveTextContent("Edited")
    expect(earlier).toHaveTextContent("The store is SQLite.")
  })

  it("filters the findings to the blocking or the open ones", () => {
    publishedSpec()
    renderPage()
    fireEvent.click(screen.getByRole("button", {name: "Blocking"}))
    expect(screen.queryByText("Say who reads it")).toBeNull()
    expect(screen.getByText("Which driver?")).toBeTruthy()
    fireEvent.click(screen.getByRole("button", {name: "Open"}))
    expect(screen.queryByText("Say who reads it")).toBeNull()
    expect(screen.queryByText("Which store?")).toBeNull()
    expect(screen.getByText("Which driver?")).toBeTruthy()
  })

  it("shows the diff between two revisions", () => {
    publishedSpec()
    planRevisions=[
      { id:"rev-1", plan_id:"pl-1", revision:1, markdown:"# AG-123 spec\n\nStore the rows.\n", manifest_json:"{}", created_at:"" },
      { id:"rev-2", plan_id:"pl-1", revision:2, markdown:spec, manifest_json:"{}", created_at:"" },
    ]
    const { container } = renderPage("/plans/pl-1?compare=1")
    const diff = container.querySelector("[data-plan-diff]") as HTMLElement
    expect(within(diff).getByText("Changes from revision 1 to revision 2")).toBeTruthy()
    expect(within(diff).getByText("Store the rows.")).toBeTruthy()
    expect(within(diff).getByText("No replication.")).toBeTruthy()
    expect((screen.getByLabelText("Compare with revision") as HTMLSelectElement).value).toBe("1")
  })

  it("centres the document on the reading column, with its notices above it and the feedback panel beside it (LEG-869)", () => {
    publishedSpec()
    planData.revision.revision=1
    planData.revision.id="rev-1"
    const { container } = renderPage("/plans/pl-1?revision=1")
    const document = container.querySelector("[data-plan-document]") as HTMLElement
    expect(document.closest("[data-page-column]")?.getAttribute("data-page-column")).toBe("reading")
    expect(screen.getByText(/You are reading revision 1 of 2/).closest("[data-page-notices]")).toBeTruthy()
    expect(screen.getByRole("complementary", { name: "Plan feedback" }).closest("[data-page-column]")).toBeNull()
    // The header's row spans the document and the panel, so the h1 shares the document's left edge.
    expect(screen.getByRole("heading", { level: 1 }).closest("[data-page-column]")?.getAttribute("data-page-column")).toBe("reading-aside")
  })

  it("reads an earlier revision without the comment box", () => {
    publishedSpec()
    planData.revision.revision=1
    planData.revision.id="rev-1"
    planData.comments=[...planData.comments, { id:"op-1", revision_id:"rev-1", body:"Mine, on revision 1", selected_text:"", prefix:"", suffix:"", created_at:"" }]
    planData.questions=[{ id:"q-1", key:"region", kind:"free_text", prompt:"Which region?", rationale:"", required:false, options_json:"[]", recommended_json:"[]" }]
    renderPage("/plans/pl-1?revision=1")
    expect(screen.getByText(/You are reading revision 1 of 2/)).toBeTruthy()
    expect(screen.queryByLabelText("General comment")).toBeNull()
    // Answers and edits go to the latest revision: here they are read-only.
    expect(screen.getByText("Mine, on revision 1")).toBeTruthy()
    expect(screen.queryByRole("button", {name: "Edit comment"})).toBeNull()
    expect(screen.getByRole("button", {name: "Save answer"})).toBeDisabled()
    expect((screen.getByLabelText("Revision") as HTMLSelectElement).value).toBe("1")
  })
})

describe("PlanPage on the shared system (LEG-857)", () => {
  it("has one h1, the rail word, with the plan's title under it and the document's own title below that", () => {
    renderPage()
    expect(screen.getAllByRole("heading", {level: 1}).map(h => h.textContent)).toEqual(["Plans"])
    expect(screen.getByRole("heading", {level: 2, name: "Block comments"})).toBeTruthy()
    expect(screen.getByRole("heading", {level: 3, name: "Block comments"})).toBeTruthy()
  })

  it("links back to the list of plans", () => {
    renderPage()
    expect(screen.getByRole("link", {name: "All plans"}).getAttribute("href")).toBe("/plans")
  })

  it("orders the verdicts Reject, Request changes, Approve", () => {
    renderPage()
    const actions = document.querySelector("[data-plan-actions]") as HTMLElement
    expect(within(actions).getAllByRole("button").map(b => b.textContent).filter(t => ["Reject", "Request changes", "Approve"].includes(t ?? ""))).toEqual(["Reject", "Request changes", "Approve"])
  })

  it("names the plan's status and kind in sentence case", () => {
    planData.plan.kind="spec"
    renderPage()
    expect(screen.getByText("Spec")).toBeTruthy()
    expect(screen.getByText("Proposed")).toBeTruthy()
  })

  it("labels the comment and question fields with visible text", () => {
    renderPage()
    expect(screen.getByText("General comment", {selector: "label"})).toBeTruthy()
    expect(screen.getByLabelText("General comment").tagName).toBe("TEXTAREA")
    expect(screen.getByText("Ask the agent", {selector: "label"})).toBeTruthy()
    expect(screen.getByLabelText("Ask the agent").tagName).toBe("TEXTAREA")
  })
})

describe("PlanPage design embeds",()=>{
  const fence="```design\nname: sidebar\nframes: [phone]\n```"
  const sidebar=(over:Partial<PlanDesign>={}):PlanDesign=>({
    name:"sidebar",design_id:"dz-1",title:"Sidebar",status:"proposed",revision:1,latest_revision:1,
    frames:[
      {id:"desktop",name:"Desktop",entry:"d.html",width:1280,height:800,url:"/r/dr-abc/d.html"},
      {id:"phone",name:"Phone",entry:"p.html",width:390,height:844,url:"/r/dr-abc/p.html"},
    ],...over,
  })
  beforeEach(()=>{
    planData.revision.markdown=`# Sidebar\n\n${fence}\n`
    planData.designs=[sidebar()]
    planData.content_origin="https://legato.local:3081"
  })

  it("draws the named frames in a sandboxed frame from the content origin",()=>{
    renderPage()
    const embed=screen.getByRole("region",{name:"Design Sidebar"})
    const frames=within(embed).getAllByTitle(/^Design frame:/)
    expect(frames).toHaveLength(1)
    const frame=frames[0]
    expect(frame.getAttribute("title")).toBe("Design frame: Phone")
    expect(frame.getAttribute("src")).toBe("https://legato.local:3081/r/dr-abc/p.html")
    expect(frame.getAttribute("sandbox")).toBe("allow-scripts")
    expect(frame.hasAttribute("srcdoc")).toBe(false)
    expect(within(embed).getByText("Phone")).toBeTruthy()
    expect(within(embed).queryByText("Desktop")).toBeNull()
  })

  it("links to the design's canvas at the pinned revision",()=>{
    renderPage()
    const link=within(screen.getByRole("region",{name:"Design Sidebar"})).getByRole("link",{name:"Open in Designs"})
    expect(link.getAttribute("href")).toBe("/designs/dz-1?revision=1")
    expect(screen.queryByText(/newer revision/)).toBeNull()
  })

  it("says when the design has a newer revision, with a link to it",()=>{
    planData.designs=[sidebar({latest_revision:3})]
    renderPage()
    expect(screen.getByText(/This design has a newer revision, 3/)).toBeTruthy()
    expect(screen.getByRole("link",{name:"See revision 3"}).getAttribute("href")).toBe("/designs/dz-1")
    expect(screen.getByRole("link",{name:"Open in Designs"}).getAttribute("href")).toBe("/designs/dz-1?revision=1")
  })

  it("shows every frame when the block names none, and opens one large",()=>{
    planData.revision.markdown="# Sidebar\n\n```design\nname: sidebar\n```\n"
    renderPage()
    expect(screen.getAllByTitle(/^Design frame:/)).toHaveLength(2)
    fireEvent.click(screen.getByRole("button",{name:"Open frame Desktop large"}))
    const dialog=screen.getByRole("dialog",{name:"Desktop, large"})
    const large=within(dialog).getByTitle("Design frame: Desktop")
    expect(large.getAttribute("sandbox")).toBe("allow-scripts")
    expect(large.getAttribute("src")).toBe("https://legato.local:3081/r/dr-abc/d.html")
    fireEvent.click(within(dialog).getByRole("button",{name:"Close frame"}))
    expect(screen.queryByRole("dialog",{name:"Desktop, large"})).toBeNull()
  })

  it("takes a comment on the block, as an image does",async()=>{
    const characterStart=planData.revision.markdown.indexOf(fence)
    const byteStart=new TextEncoder().encode(planData.revision.markdown.slice(0,characterStart)).length
    const byteEnd=byteStart+new TextEncoder().encode(fence).length
    renderPage()
    fireEvent.click(screen.getByRole("button",{name:"Comment on design sidebar"}))
    fireEvent.change(screen.getByLabelText("Comment on selected block"),{target:{value:"Make the phone sidebar wider"}})
    fireEvent.keyDown(screen.getByLabelText("Comment on selected block"),{key:"Enter",metaKey:true})
    await waitFor(()=>expect(addPlanComment).toHaveBeenCalledWith("","pl-1",{
      body:"Make the phone sidebar wider",selection_start:byteStart,selection_end:byteEnd,selected_text:fence,
    }))
  })

  it("says why no frame shows without a content origin, or after the design is withdrawn",()=>{
    planData.content_origin=""
    const view=renderPage()
    expect(screen.getByText(/content origin is not listening/)).toBeTruthy()
    expect(screen.queryAllByTitle(/^Design frame:/)).toHaveLength(0)
    view.unmount()
    planData.designs=[{name:"sidebar",design_id:"dz-1",revision:2,missing:true}]
    renderPage()
    expect(screen.getByText(/has been withdrawn/)).toBeTruthy()
  })
})
