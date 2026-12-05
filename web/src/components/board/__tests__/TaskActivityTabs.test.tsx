import {cleanup,fireEvent,render,screen,waitFor} from "@testing-library/react"
import {MemoryRouter} from "react-router-dom"
import {beforeEach,describe,expect,it,vi} from "vitest"
import {TaskActivityTabs} from "../TaskActivityTabs"

const {apiFetch,initializeMermaid,renderDiagram,fetchTaskStacks,fetchTaskDesigns}=vi.hoisted(()=>({apiFetch:vi.fn(),initializeMermaid:vi.fn(),renderDiagram:vi.fn(),fetchTaskStacks:vi.fn(),fetchTaskDesigns:vi.fn()}))
vi.mock("../../../lib/design",async(original)=>({...(await original<typeof import("../../../lib/design")>()),fetchTaskDesigns}))
vi.mock("../../../lib/task-stacks",async(original)=>({...(await original<typeof import("../../../lib/task-stacks")>()),fetchTaskStacks}))
vi.mock("mermaid",()=>({default:{initialize:initializeMermaid,render:renderDiagram}}))
vi.mock("../../../hooks/useServer",()=>({useServer:()=>({baseUrl:""})}))
vi.mock("../../../lib/api",()=>({apiFetch}))
vi.mock("../../../lib/task-activity",()=>({fetchTaskActivity:vi.fn().mockResolvedValue({reviews:[{id:"rt-1",name:"Implementation",status:"ready"}],plans:[{id:"pl-1",title:"Build it",status:"approved"}],workflow_runs:[{run:{id:"wr-1",workflow_title:"Triage",status:"succeeded"},artifacts:[{id:"wfa-1",output_key:"triage",original_path:"reports/task-triage.md"},{id:"wfa-2",output_key:"legacy-report"}]}]})}))

describe("TaskActivityTabs",()=>{
  beforeEach(()=>{cleanup();fetchTaskStacks.mockReset();fetchTaskStacks.mockResolvedValue([]);fetchTaskDesigns.mockReset();fetchTaskDesigns.mockResolvedValue({designs:[],content_origin:""});apiFetch.mockReset();apiFetch.mockResolvedValue(new Response(new Blob(["report"])));renderDiagram.mockReset();vi.stubGlobal("URL",{...URL,createObjectURL:vi.fn(()=>"blob:test"),revokeObjectURL:vi.fn()})})

  it("renders task notes as semantic Markdown",()=>{
    const body="# Triage\n\n- Inspect `TaskActivityTabs`\n\n| Status | Value |\n| --- | --- |\n| Result | Confirmed |\n\n[Open docs](https://example.com)\n\n```diff\n-raw\n+rendered\n```\n\n<script>alert('x')</script>"
    const {container}=render(<MemoryRouter><TaskActivityTabs taskId="T-1" notes={[{id:"note-1",body,source:"triage",created_at:"2026-08-04T23:31:45Z"}]}/></MemoryRouter>)

    expect(screen.getByRole("heading",{name:"Triage"})).toBeTruthy()
    expect(screen.getByRole("list")).toBeTruthy()
    expect(screen.getByText("TaskActivityTabs").tagName).toBe("CODE")
    expect(screen.getByRole("table")).toBeTruthy()
    expect(screen.getByRole("link",{name:"Open docs"}).getAttribute("href")).toBe("https://example.com")
    expect(container.querySelector("pre code.language-diff")).toBeTruthy()
    expect(container.querySelector("script")).toBeNull()
  })

  it("marks the notes that came from a worker or from the main",()=>{
    render(<MemoryRouter><TaskActivityTabs taskId="T-1" notes={[{id:"n-1",body:"Chose the cookie fix.",source:"worker",created_at:"2026-11-05T09:00:00Z"},{id:"n-2",body:"Seen on CI.",source:"main",created_at:"2026-11-05T09:00:00Z"},{id:"n-3",body:"Mine.",source:"local",created_at:"2026-11-05T09:00:00Z"}]}/></MemoryRouter>)
    expect(screen.getByText("Chose the cookie fix.").closest("article")?.textContent).toContain("From the worker")
    expect(screen.getByText("Seen on CI.").closest("article")?.textContent).toContain("From the main")
    expect(screen.getByText("Mine.").closest("article")?.textContent).not.toContain("From")
  })

  it("renders Mermaid diagrams in task notes",async()=>{
    const source="graph TD\n  Raw --> Rendered"
    renderDiagram.mockResolvedValue({svg:"<svg><text>Rendered note diagram</text></svg>"})
    render(<MemoryRouter><TaskActivityTabs taskId="T-1" notes={[{id:"note-1",body:`\`\`\`mermaid\n${source}\n\`\`\``,source:"triage",created_at:"2026-08-04T23:31:45Z"}]}/></MemoryRouter>)

    expect(await screen.findByText("Rendered note diagram")).toBeTruthy()
    expect(renderDiagram).toHaveBeenCalledWith(expect.stringMatching(/^mermaid-diagram-\d+$/),`${source}\n`)
    expect(screen.getByRole("button",{name:"Expand Mermaid diagram"})).toBeTruthy()
  })

  it("shows related reviews plans workflows and artifact filenames",async()=>{render(<MemoryRouter><TaskActivityTabs taskId="T-1" notes={[]}/></MemoryRouter>);await screen.findByRole("tab",{name:"Reviews (1)"});fireEvent.click(screen.getByRole("tab",{name:"Reviews (1)"}));expect(screen.getByRole("link",{name:/Implementation/}).getAttribute("href")).toBe("/review/rt-1");fireEvent.click(screen.getByRole("tab",{name:"Plans (1)"}));expect(screen.getByRole("link",{name:/Build it/}).getAttribute("href")).toBe("/plans/pl-1");fireEvent.click(screen.getByRole("tab",{name:"Workflows (1)"}));expect(screen.getByRole("link",{name:"Triage"}).getAttribute("href")).toBe("/workflows/runs/wr-1");expect(screen.getByRole("button",{name:"task-triage.md"})).toBeTruthy();expect(screen.getByRole("button",{name:"legacy-report"})).toBeTruthy()})

  it("names a plan's kind in sentence case",async()=>{
    render(<MemoryRouter><TaskActivityTabs taskId="T-1" notes={[]}/></MemoryRouter>)
    fireEvent.click(await screen.findByRole("tab",{name:"Plans (1)"}))
    expect(screen.getByRole("link",{name:/Build it/}).querySelector("[data-plan-kind]")?.textContent).toBe("Plan")
  })

  it("downloads an artifact with its original basename",async()=>{
    let downloadedName=""
    vi.spyOn(HTMLAnchorElement.prototype,"click").mockImplementation(function(this:HTMLAnchorElement){downloadedName=this.download})
    render(<MemoryRouter><TaskActivityTabs taskId="T-1" notes={[]}/></MemoryRouter>)
    fireEvent.click(await screen.findByRole("tab",{name:"Workflows (1)"}))
    fireEvent.click(screen.getByRole("button",{name:"task-triage.md"}))
    await waitFor(()=>expect(downloadedName).toBe("task-triage.md"))
  })

  it("shows the task's stacks in a tab of their own, only when there is one",async()=>{
    fetchTaskStacks.mockResolvedValue([{clone_id:3,repo:"acme/widget",root:"main",read_at:"2026-11-03T09:00:00Z",live:true,importable:false,reason:"not pushed: legato/t1-a",
      branches:[{name:"legato/t1-a",parent:"main",base_sha:"a",state:"unpushed"}]}])
    render(<MemoryRouter><TaskActivityTabs taskId="T-1" notes={[]}/></MemoryRouter>)
    fireEvent.click(await screen.findByRole("tab",{name:"Stacks (1)"}))
    expect(screen.getByText("legato/t1-a")).toBeTruthy()
    expect(fetchTaskStacks).toHaveBeenCalledWith("","T-1")
  })

  it("has no Stacks tab for a task without a stack",async()=>{
    render(<MemoryRouter><TaskActivityTabs taskId="T-1" notes={[]}/></MemoryRouter>)
    await screen.findByRole("tab",{name:"Reviews (1)"})
    expect(screen.queryByRole("tab",{name:/Stacks/})).toBeNull()
  })

  it("lists the task's designs with their status, revision, open comments and thumbnail",async()=>{
    fetchTaskDesigns.mockResolvedValue({content_origin:"http://localhost:39872",designs:[
      {design_id:"dz-1",task_id:"T-1",name:"sidebar",title:"Sidebar navigation",summary:"",status:"changes_requested",revision:3,frames:2,open_comments:4,thumbnail_url:"/r/dr-3/thumb.png",updated_at:""},
      {design_id:"dz-2",task_id:"T-1",name:"empty-state",title:"",summary:"",status:"approved",revision:1,frames:1,open_comments:0,updated_at:""},
    ]})
    render(<MemoryRouter><TaskActivityTabs taskId="T-1" notes={[]}/></MemoryRouter>)
    fireEvent.click(await screen.findByRole("tab",{name:"Designs (2)"}))
    const sidebar=screen.getByRole("link",{name:/Sidebar navigation/})
    expect(sidebar.getAttribute("href")).toBe("/designs/dz-1")
    expect(sidebar.textContent).toContain("Changes requested")
    expect(sidebar.textContent).toContain("revision 3")
    expect(sidebar.textContent).toContain("4 open comments")
    expect(sidebar.querySelector("img")?.getAttribute("src")).toBe("http://localhost:39872/r/dr-3/thumb.png")
    const empty=screen.getByRole("link",{name:/empty-state/})
    expect(empty.getAttribute("href")).toBe("/designs/dz-2")
    expect(empty.querySelector("img")).toBeNull()
    expect(fetchTaskDesigns).toHaveBeenCalledWith("","T-1")
  })
})
