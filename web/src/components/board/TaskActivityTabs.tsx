import {useEffect,useState} from "react"
import {Link} from "react-router-dom"
import {Download} from "lucide-react"
import {MarkdownBody} from "../MarkdownBody"
import {useServer} from "../../hooks/useServer"
import {useWebSocket} from "../../hooks/useWebSocket"
import type {WSMessage} from "../../lib/agentWire"
import {apiFetch} from "../../lib/api"
import {fetchTaskActivity,type TaskActivity,type TaskPlan,type TaskWorkflowArtifact,type TaskWorkflowRun} from "../../lib/task-activity"
import {workflowArtifactFilename} from "../../lib/workflow-artifact"
import {fetchTaskStacks,type TaskStack} from "../../lib/task-stacks"
import {sentenceCase} from "../../lib/sentenceCase"
import {TaskStacks} from "./TaskStacks"
import {TaskDesigns} from "./TaskDesigns"
import {TaskKnowledge} from "./TaskKnowledge"
import {useTaskDesignList} from "./useTaskDesignList"
import {Chip} from "../ui/Chip"

type Tab="notes"|"reviews"|"plans"|"designs"|"workflows"|"stacks"|"knowledge"
// Where a handed-off task's note was written, when not here: on the worker
// (it came back with the task) or on the main (it came with the handoff).
const noteOrigin:Record<string,string>={worker:"From the worker",main:"From the main"}

export function TaskActivityTabs({taskId,notes}:{taskId:string;notes:{id:string;body:string;source:string;created_at:string}[]}){const {baseUrl}=useServer();const [tab,setTab]=useState<Tab>("notes");const [activity,setActivity]=useState<TaskActivity|null>(null);const reads=useKnowledgeChanges(taskId);useEffect(()=>{let live=true;fetchTaskActivity(baseUrl,taskId).then(value=>{if(live)setActivity(value)}).catch(()=>{if(live)setActivity({reviews:[],plans:[],workflow_runs:[]})});return()=>{live=false}},[baseUrl,taskId,reads]);const [stacks,setStacks]=useState<TaskStack[]>([]);useEffect(()=>{let live=true;fetchTaskStacks(baseUrl,taskId).then(value=>{if(live)setStacks(value)}).catch(()=>{if(live)setStacks([])});return()=>{live=false}},[baseUrl,taskId]);const designList=useTaskDesignList(baseUrl,taskId);const designs=designList.designs;const reviews=activity?.reviews??[],plans=activity?.plans??[],runs=activity?.workflow_runs??[],knowledge=activity?.knowledge??[];return <section className="mt-5 border-t border-lw-line pt-4"><div className="mb-3 flex gap-1 overflow-x-auto" role="tablist">{([['notes',`Notes (${notes.length})`],['reviews',`Reviews (${reviews.length})`],['plans',`Plans (${plans.length})`],['designs',`Designs (${designs.length})`],['workflows',`Workflows (${runs.length})`],...shownWhenAny('stacks','Stacks',stacks.length),...shownWhenAny('knowledge','Knowledge',knowledge.length)] as [Tab,string][]).map(([id,label])=><button key={id} role="tab" aria-selected={tab===id} onClick={()=>setTab(id)} className={`min-h-10 whitespace-nowrap rounded-md px-3 text-xs font-medium ${tab===id?'bg-lw-selected text-lw-text':'text-lw-text-2 hover:bg-lw-raised hover:text-lw-text'}`}>{label}</button>)}</div>{tab==='notes'&&<Collection empty="No notes">{notes.map(note=><article key={note.id} className="rounded-lg border border-lw-line bg-lw-ground p-3 text-lw-text">{noteOrigin[note.source]&&<p className="mb-1 text-xs text-lw-text-2">{noteOrigin[note.source]}</p>}<MarkdownBody body={note.body} renderMermaid/></article>)}</Collection>}{tab==='reviews'&&<Collection empty="No related reviews">{reviews.map(review=><Link key={review.id} to={`/review/${review.id}`} className="block rounded-lg border border-lw-line bg-lw-ground p-3 text-sm text-lw-link"><b>{review.name||'Default review'}</b><span className="ml-2 text-xs text-lw-text-2">{review.status}</span></Link>)}</Collection>}{tab==='plans'&&<Collection empty="No related plans">{plans.map(plan=><TaskPlanRow key={plan.id} plan={plan}/>)}</Collection>}{tab==='designs'&&<TaskDesigns list={designList}/>}{tab==='workflows'&&<Collection empty="No related workflow runs">{runs.map(item=><TaskRunRow key={item.run.id} item={item} baseUrl={baseUrl}/>)}</Collection>}{tab==='stacks'&&<TaskStacks taskId={taskId} stacks={stacks}/>}{tab==='knowledge'&&<TaskKnowledge pages={knowledge} taskId={taskId}/>}</section>}
// useKnowledgeChanges counts the knowledge_changed messages for the task, so
// the activity is read again when one of its agents or runs writes a page.
// A page drawn with no socket provider (the board's tests) hears nothing,
// as ManagedHooksSection does.
function useKnowledgeChanges(taskId:string){const subscribe=useWebSocket()?.subscribe;const [changes,setChanges]=useState(0);useEffect(()=>subscribe?.((message:WSMessage)=>{if(message.type==="knowledge_changed"&&message.task_id===taskId)setChanges(n=>n+1)}),[subscribe,taskId]);return changes}
// shownWhenAny is a tab that is listed only while it has something in it.
function shownWhenAny(id:Tab,label:string,count:number):[Tab,string][]{return count?[[id,`${label} (${count})`]]:[]}
// TaskRunRow is one of a task's workflow runs, linking to its page, with a
// download button for each artifact it kept.
function TaskRunRow({item,baseUrl}:{item:TaskWorkflowRun;baseUrl:string}){const download=async(artifact:TaskWorkflowArtifact)=>{const response=await apiFetch(baseUrl,`/api/workflow-artifacts/${artifact.id}`);const blob=await response.blob();const url=URL.createObjectURL(blob);const anchor=document.createElement('a');anchor.href=url;anchor.download=workflowArtifactFilename(artifact.original_path,artifact.output_key);anchor.click();URL.revokeObjectURL(url)};return <div className="rounded-lg border border-lw-line bg-lw-ground p-3"><Link to={`/workflows/runs/${item.run.id}`} className="text-sm font-medium text-lw-link">{item.run.workflow_title}</Link><span className="ml-2 text-xs text-lw-text-2">{item.run.status}</span>{item.artifacts.map(artifact=><button key={artifact.id} onClick={()=>void download(artifact)} className="mt-2 flex min-h-10 items-center gap-2 text-xs text-lw-text"><Download size={14}/>{workflowArtifactFilename(artifact.original_path,artifact.output_key)}</button>)}</div>}
function Collection({empty,children}:{empty:string;children:React.ReactNode}){const items=Array.isArray(children)?children:[children];return <div className="space-y-2">{items.length&&items.some(Boolean)?children:<p className="py-4 text-center text-xs text-lw-text-2">{empty}</p>}</div>}

// TaskPlanRow is one of a task's plans: its title, kind, status and latest
// revision, linking to its page.
function TaskPlanRow({plan}:{plan:TaskPlan}){
  const revision=(plan.latest_revision??1)>1?` · revision ${plan.latest_revision}`:''
  return <Link to={`/plans/${plan.id}`} className="block rounded-lg border border-lw-line bg-lw-ground p-3 text-sm text-lw-link"><b>{plan.title||plan.name}</b><Chip className="ml-2"><span data-plan-kind>{sentenceCase(plan.kind||'plan')}</span></Chip><span className="ml-2 text-xs text-lw-text-2">{plan.status.replace('_',' ')}{revision}</span>{plan.summary&&<p className="mt-1 text-xs text-lw-text-2">{plan.summary}</p>}</Link>
}
