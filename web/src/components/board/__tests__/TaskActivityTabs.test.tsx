import {act,cleanup,fireEvent,render,screen,waitFor,within} from "@testing-library/react"
import {MemoryRouter} from "react-router-dom"
import {beforeEach,describe,expect,it,vi} from "vitest"
import {TaskActivityTabs} from "../TaskActivityTabs"

const {apiFetch,initializeMermaid,renderDiagram,fetchTaskStacks,fetchTaskDesigns,fetchTaskActivity,socket}=vi.hoisted(()=>({apiFetch:vi.fn(),initializeMermaid:vi.fn(),renderDiagram:vi.fn(),fetchTaskStacks:vi.fn(),fetchTaskDesigns:vi.fn(),fetchTaskActivity:vi.fn(),socket:{handlers:new Set<(message:{type:string;task_id?:string})=>void>()}}))
vi.mock("../../../lib/design",async(original)=>({...(await original<typeof import("../../../lib/design")>()),fetchTaskDesigns}))
vi.mock("../../../lib/task-stacks",async(original)=>({...(await original<typeof import("../../../lib/task-stacks")>()),fetchTaskStacks}))
vi.mock("mermaid",()=>({default:{initialize:initializeMermaid,render:renderDiagram}}))
vi.mock("../../../hooks/useServer",()=>({useServer:()=>({baseUrl:""})}))
vi.mock("../../../lib/api",()=>({apiFetch}))
vi.mock("../../../lib/task-activity",()=>({fetchTaskActivity}))
vi.mock("../../../hooks/useWebSocket",()=>({useWebSocket:()=>({subscribe:(handler:(message:{type:string;task_id?:string})=>void)=>{socket.handlers.add(handler);return()=>socket.handlers.delete(handler)}})}))
const activity={reviews:[{id:"rt-1",name:"Implementation",status:"ready"}],plans:[{id:"pl-1",title:"Build it",status:"approved"}],workflow_runs:[{run:{id:"wr-1",workflow_title:"Triage",status:"succeeded"},artifacts:[{id:"wfa-1",output_key:"triage",original_path:"reports/task-triage.md"},{id:"wfa-2",output_key:"legacy-report"}]}]}
const send=(message:{type:string;task_id?:string})=>act(()=>{for(const handler of socket.handlers)handler(message)})

describe("TaskActivityTabs",()=>{
  beforeEach(()=>{cleanup();socket.handlers.clear();fetchTaskActivity.mockReset();fetchTaskActivity.mockResolvedValue(activity);fetchTaskStacks.mockReset();fetchTaskStacks.mockResolvedValue([]);fetchTaskDesigns.mockReset();fetchTaskDesigns.mockResolvedValue({designs:[],content_origin:""});apiFetch.mockReset();apiFetch.mockResolvedValue(new Response(new Blob(["report"])));renderDiagram.mockReset();vi.stubGlobal("URL",{...URL,createObjectURL:vi.fn(()=>"blob:test"),revokeObjectURL:vi.fn()})})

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

  it("lists the pages the task wrote, each with its writes and Open in Obsidian unless it is gone",async()=>{
    vi.useFakeTimers({toFake:["Date"]})
    vi.setSystemTime(new Date("2026-12-05T14:10:00Z"))
    fetchTaskActivity.mockResolvedValue({...activity,knowledge:[
      {path:"general/Deploy notes.md",url:"obsidian://open?vault=My%20Vault&file=general%2FDeploy%20notes",gone:false,writes:[
        {kind:"append",at:"2026-12-05T14:07:00Z",agent_tool:"claude-code",execution_id:"ex-1",run_id:"wr-9",step_id:"log"},
        {kind:"create",at:"2026-12-05T13:10:00Z",agent_tool:"claude-code",execution_id:"ex-1"},
      ]},
      {path:"general/Old.md",url:"",gone:true,writes:[{kind:"edit",at:"2026-12-05T14:09:30Z",run_id:"wr-1",step_id:"record"},{kind:"replace",at:"2026-12-04T14:00:00Z"}]},
    ]})
    try{
      render(<MemoryRouter><TaskActivityTabs taskId="T-1" notes={[]}/></MemoryRouter>)
      fireEvent.click(await screen.findByRole("tab",{name:"Knowledge (2)"}))
      const deploy=screen.getByText("general/Deploy notes.md").closest("article") as HTMLElement
      expect(within(deploy).getByRole("link",{name:"Open in Obsidian"}).getAttribute("href")).toBe("obsidian://open?vault=My%20Vault&file=general%2FDeploy%20notes")
      expect(within(deploy).queryByText("Moved or deleted")).toBeNull()
      const [appended,created]=within(deploy).getAllByRole("listitem")
      expect(appended.textContent).toBe("append · 3m ago · claude-code · run wr-9 · step log")
      expect(within(appended).getByRole("link",{name:"run wr-9"}).getAttribute("href")).toBe("/workflows/runs/wr-9")
      expect(appended.querySelector("time")?.getAttribute("title")).toBe(new Date("2026-12-05T14:07:00Z").toLocaleString())
      expect(created.textContent).toBe("create · 1h ago · claude-code")
      const old=screen.getByText("general/Old.md").closest("article") as HTMLElement
      expect(within(old).getByText("Moved or deleted")).toBeTruthy()
      expect(within(old).queryByRole("link",{name:"Open in Obsidian"})).toBeNull()
      expect(within(old).getAllByRole("listitem").map(item=>item.textContent)).toEqual(["edit · just now · run wr-1 · step record","replace · yesterday · Legato"])
    }finally{vi.useRealTimers()}
  })

  it("has no Knowledge tab for a task that wrote no page",async()=>{
    render(<MemoryRouter><TaskActivityTabs taskId="T-1" notes={[]}/></MemoryRouter>)
    await screen.findByRole("tab",{name:"Reviews (1)"})
    expect(screen.queryByRole("tab",{name:/Knowledge/})).toBeNull()
  })

  it("reads the activity again when the task writes a page, and not when another task does",async()=>{
    render(<MemoryRouter><TaskActivityTabs taskId="T-1" notes={[]}/></MemoryRouter>)
    await screen.findByRole("tab",{name:"Reviews (1)"})
    expect(fetchTaskActivity).toHaveBeenCalledTimes(1)
    send({type:"knowledge_changed",task_id:"T-2"})
    expect(fetchTaskActivity).toHaveBeenCalledTimes(1)
    fetchTaskActivity.mockResolvedValue({...activity,knowledge:[{path:"general/New.md",url:"obsidian://open?vault=V&file=general%2FNew",gone:false,writes:[{kind:"create",at:"2026-12-05T14:07:00Z",agent_tool:"codex"}]}]})
    send({type:"knowledge_changed",task_id:"T-1"})
    expect(await screen.findByRole("tab",{name:"Knowledge (1)"})).toBeTruthy()
    expect(fetchTaskActivity).toHaveBeenCalledTimes(2)
  })
})
