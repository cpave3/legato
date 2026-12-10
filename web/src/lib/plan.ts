import type { DesignFrame } from "./design"
import type { DocumentImage } from "./documentImages"
import { apiFetch } from "./api"

export type PlanStatus = "proposed" | "changes_requested" | "approved" | "rejected" | "completed" | "published"
// What a plan is (LEG-766): a plan an agent proposes, or a document a
// workflow publishes, such as a spec a refinement revises each round.
export type PlanKind = "plan" | "spec" | "triage" | "design"

export interface PlanQueueItem { plan_id:string; task_id:string; name:string; title:string; summary:string; status:PlanStatus; revision:number; unanswered_required:number; updated_at:string; kind?:PlanKind; approval?:"required"|"none" }
// A plan on the Plans page (GET /api/plans, LEG-776): its group (waiting for
// the operator, changed in the last 7 days, or older) and the workflow gate
// that waits on it, if any.
export type PlanGroup = "waiting" | "recent" | "older"
export interface PlanGate { run_id:string; run_title:string; step:string; title:string; options:string[] }
export interface PlanListItem extends PlanQueueItem { group:PlanGroup; gate?:PlanGate }
export interface Plan { id:string; task_id:string; name:string; title:string; summary:string; status:PlanStatus; latest_revision:number; approved_at?:string; rejected_at?:string; cleanup_after_implementation:boolean; source_bundle_path:string; completed_at?:string; created_at:string; updated_at:string; kind?:PlanKind; approval?:"required"|"none"; source?:"agent"|"workflow" }
export interface PlanRevision { id:string; plan_id:string; revision:number; markdown:string; manifest_json:string; created_at:string }
export interface PlanQuestion { id:string; key:string; kind:"single_choice"|"multiple_choice"|"free_text"; prompt:string; rationale:string; required:boolean; options_json:string; recommended_json:string }
export interface PlanResponse { id:string; question_id:string; values_json:string; text:string }
// A comment's author: the operator (when author_kind is absent too), an
// agent, or a critic, whose comment is a finding: read-only, with its
// severity, title, round and how the author resolved it.
export type PlanCommentAuthor = "operator" | "agent" | "critic"
export interface PlanComment { id:string; revision_id:string; body:string; selection_start?:number; selection_end?:number; selected_text:string; prefix:string; suffix:string; submitted_at?:string; created_at:string
  author_kind?:PlanCommentAuthor; severity?:string; title?:string; detail?:string; finding_id?:string; round?:number; resolution?:string; resolution_quote?:string }
export const isCriticComment = (comment:PlanComment) => comment.author_kind === "critic"
export interface PlanMessage { id:number; thread_id:string; kind:"question"|"answer"; author:"user"|"agent"; body:string; delivered_at?:string; created_at:string }
// A design the revision's design blocks embed (LEG-1051), at the revision
// pinned when the plan revision was submitted: every frame of it (a block
// shows those it names) and the design's latest revision. missing is a
// design withdrawn since.
export interface PlanDesign { name:string; design_id?:string; title?:string; status?:string; revision?:number; latest_revision?:number; frames?:DesignFrame[]; missing?:boolean }
// images are the image files the revision's Markdown shows; message_images those of each message, by message ID.
// designs are the designs it embeds, whose frames load from content_origin
// (empty when the design content origin does not listen).
export interface PlanView { plan:Plan; revision:PlanRevision; questions:PlanQuestion[]; responses:PlanResponse[]; comments:PlanComment[]; messages:PlanMessage[]; images?:DocumentImage[]; message_images?:Record<number, DocumentImage[]>; designs?:PlanDesign[]; content_origin?:string }
export interface PlanOption { id:string; label:string; description?:string }

async function json<T>(response:Response):Promise<T> { if (!response.ok) throw new Error(await response.text() || response.statusText); return response.json() as Promise<T> }
async function ok(response:Response):Promise<void> { if (!response.ok) throw new Error(await response.text() || response.statusText) }
const path = (id:string) => `/api/plans/${encodeURIComponent(id)}`
const send = (baseUrl:string, target:string, body?:unknown, method="POST") => apiFetch(baseUrl, target, { method, ...(body === undefined ? {} : { headers:{"Content-Type":"application/json"}, body:JSON.stringify(body) }) })

export const fetchPlans = async (baseUrl:string) => json<PlanListItem[]>(await apiFetch(baseUrl, "/api/plans"))
export const fetchPlan = async (baseUrl:string, id:string, revision?:number) => json<PlanView>(await apiFetch(baseUrl, revision ? `${path(id)}?revision=${revision}` : path(id)))
export const fetchPlanRevisions = async (baseUrl:string, id:string) => json<PlanRevision[]>(await apiFetch(baseUrl, `${path(id)}/revisions`))
export const respondToPlanQuestion = async (baseUrl:string,id:string,key:string,body:{values?:string[];text?:string}) => ok(await send(baseUrl,`${path(id)}/responses/${encodeURIComponent(key)}`,body,"PUT"))
export const addPlanComment = async (baseUrl:string,id:string,body:{body:string;selection_start?:number;selection_end?:number;selected_text?:string;prefix?:string;suffix?:string}) => json<PlanComment>(await send(baseUrl,`${path(id)}/comments`,body))
export const updatePlanComment = async (baseUrl:string,id:string,commentId:string,body:string) => json<PlanComment>(await send(baseUrl,`${path(id)}/comments/${encodeURIComponent(commentId)}`,{body},"PATCH"))
export const askPlanQuestion = async (baseUrl:string,id:string,text:string) => json<{warning?:string;thread_id:string}>(await send(baseUrl,`${path(id)}/questions`,{text}))
export const planAction = async (baseUrl:string,id:string,action:"request-changes"|"approve"|"reject"|"reopen",body?:unknown) => ok(await send(baseUrl,`${path(id)}/${action}`,body))
