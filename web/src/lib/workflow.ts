import type { RunWork } from "./card-work-types"
import { apiFetch } from "./api"
import { okJSON } from "./responseBody"
import type { PullStatus } from "./pullStatus"

export type WorkflowInput = { type: "string"|"integer"|"boolean"|"json"|"task"|"repository"; required?: boolean; default?: unknown; description?: string; secret?: boolean; choices?: unknown[] }
export type WorkflowOutput = { type: string; path?: string; media_type?: string; description?: string }
// WorkflowRunOutput is one of a workflow's own outputs (schema version 2,
// LEG-489): what its run gives back, from an expression.
export type WorkflowRunOutput = { type:string; value?:unknown; description?:string }
export type WorkflowStepStart = "automatic"|"manual"|"agent_ended"
// start is how a step starts; trigger is a schema version 1 file's key, which
// the server reads into start but a file being edited may still say.
export type WorkflowStepDefinition = { id:string; title:string; type:string; start?:WorkflowStepStart; trigger?:WorkflowStepStart; with:Record<string,unknown>; outputs?:Record<string,WorkflowOutput> }
export const stepStart=(step:Pick<WorkflowStepDefinition,"start"|"trigger">):WorkflowStepStart=>step.start??step.trigger??"automatic"
// WorkflowRunSummary is how much a workflow runs (LEG-717): in all, in the
// last 30 days, now, and its newest run.
export type WorkflowRunSummary = { total:number; last_30_days:number; running:number; last_run_id?:string; last_run_at?:string; last_status?:string }
export type WorkflowDefinition = { runs?:WorkflowRunSummary | null; schema_version:number; name:string; title:string; run_title?:string; description?:string; tags?:string[] | null; called_by?:string[] | null; after_start?:"workflow"|"agent"|"stay"; inputs?:Record<string,WorkflowInput>; outputs?:Record<string,WorkflowRunOutput> | null; on?:Record<string,unknown>; steps:WorkflowStepDefinition[]; source:string; graph?:WorkflowGraphModel | null; folder?:string; editable?:boolean; read_only_reason?:string; shadows?:string[] | null; warnings?:{severity:string;message:string;path?:string;line:number;column:number}[] | null }
export type WorkflowRepositoryPreset = { name:string; repo:string; primary_dir:string; base_branch?:string }
// A trigger as this Legato runs it: on or paused here (enabled), what its
// file says (file_enabled), and whether this Legato switched it (overridden).
export type ScheduleFire = { due_time:string; status:string; run_id?:string; error?:string }
export type ScheduleState = { description:string; timezone:string; next:string[]; last?:ScheduleFire | null; missed?:ScheduleFire[] | null; catch_up?:string }
export type WorkflowTriggerState = { trigger:string; file_enabled:boolean; enabled:boolean; overridden:boolean; max_runs_per_day?:number; schedule?:ScheduleState | null }
export type WorkflowDiscovery = { definitions:WorkflowDefinition[] | null; errors:{path:string;error:string}[] | null; repositories?:WorkflowRepositoryPreset[] | null; trigger_states?:Record<string,WorkflowTriggerState[]> | null; folders?:WorkflowFolder[] | null }
export type WorkflowRunStepSummary = { step_id:string; title:string; status:string; trigger?:string }
export type WorkflowRun = { id:string; workflow_name:string; workflow_title:string; definition_source:string; definition_digest:string; definition_json?:string; inputs_json:string; status:string; current_step_id:string; task_id?:string; related_task_id?:string; related_task_title?:string; steps?:WorkflowRunStepSummary[]; error?:string; needs_attention?:boolean; attention_reason?:string; attention_last_known?:boolean; waiting_at?:"gate"|"manual"|"paused"|""; output_warning?:string; parent_run_id?:string; parent_step_path?:string; outputs_json?:string; trial_mode?:"shadow"|"pure"|""; trial_refusals?:number; created_at:string; started_at?:string; completed_at?:string }
// path keys a step instance in its run (each/2/build in a loop's pass, LEG-490); step_id is its ID alone.
export type WorkflowStepRun = { run_id:string; step_id:string; path?:string; parent_path?:string; pass?:number|null; step_order:number; title:string; executor_type:string; definition_json?:string; resolved_inputs_json:string; outputs_json:string; status:string; latest_attempt:number; error?:string; error_code?:string; error_link?:string; output_warning?:string; child_run_id?:string; trial_refusals?:string[]|null; captured?:CapturedStepEffect; started_at?:string; completed_at?:string }
// A trial step's captured effect (LEG-923): what it would have sent, beside
// the primary run's same step, which really sent.
export type CapturedStepEffect = { effect:string; provider?:string; payload?:unknown; captured_at:string; primary?:{ run_id:string; status:string; resolved_inputs_json?:string; outputs_json?:string } }
// A shadow trial between a primary run and its shadow (LEG-923).
export type RunTrialLink = { trial_id:string; eval:string; variant?:string; status:string; reason?:string; primary_run_id:string; run_id?:string }
/** GateDetails is what a gate step asks (a run view's details, by step). */
// plan and design are what the gate decides on, by ID (its plan or design
// field); subject is that design or plan as it stands now, and verdicts the
// options its verdicts are (LEG-780).
export type GateSubject = { kind:"design"|"plan"; id:string; title:string; status:string; revision:number; url:string }
export type GateDetails = { title:string; body?:string; options:string[]; choice?:string; plan?:string; design?:string; subject?:GateSubject; verdicts?:{ approve:string; revise?:string; reject:string } }
/** WorkflowCallDetails is a workflow.run step's child run (LEG-489). */
export type WorkflowCallDetails = { run_id:string; workflow:string; title:string; status:string }
export type WorkflowAttempt = { id:string; run_id:string; step_id:string; path?:string; attempt_number:number; executor_type:string; agent_session_id?:number; task_id?:string; agent_id?:string; tmux_session?:string; agent_kind?:string; tier?:string; account?:string; working_dir?:string; status:string; error?:string; agent_activity?:string; needs_attention?:boolean; attention_reason?:string; attention_signal?:string; attention_actions?:string[]; attention_steward?:boolean; resumable?:boolean; held?:{ signal:string; since:string; checking?:string } | null; started_at:string; ended_at?:string }
export type WorkflowArtifact = { id:string; run_id:string; step_id:string; path?:string; attempt_id:string; output_key:string; original_path?:string; media_type:string; size_bytes:number; digest:string; created_at:string }
// needs_you is the server's word on whether the loop waits on the operator:
// stuck, or waiting for an author that will not move it alone. An agent
// author at work is the agent's wait (LEG-543).
// The loop on its record (LEG-594): its layers (mergeable is MERGEABLE,
// CONFLICTING, UNKNOWN or BEHIND as the steward's watch last read it), the
// steward while it watches, the actions its waiting step takes, the line
// saying legato-reviews' approval still stands (held or stuck), and whether
// the author agent was left running after the loop ended.
// checks_on_base are checks failing on the pull request that its base fails
// too: noted, not the author's to fix (LEG-711).
// drafted_by_legato is when an agent's loop last turned the layer into a
// draft for review, draft_problem why it could not (LEG-712).
export type ReviewRunLayer = { number:number; url?:string; title?:string; state?:string; draft:boolean; status?:PullStatus; checks_on_base?:string[]; drafted_by_legato?:string; draft_problem?:string }
export type ReviewStewardView = { held:boolean; last_wake?:string; last_wake_at?:string; reentries:number; max_reentries:number; idle_deadline?:string }
// author_away is since when, and why, a loop waits for an author it could not
// tell; fixes are the newest things the reconciler did about the loop, newest
// first (LEG-732).
export type ReviewAuthorAway = { since:string; why?:string }
export type ReviewLoopFix = { at:string; text:string }
export type ReviewLoopAction = "another_pass"|"message"|"end"|"stop_watching"|"watch_again"
// A pass of a loop: the head it reviewed, its verdict and what it found.
// head is the review checkout's (a stack's top), heads each pull request's
// head the pass pinned, by number. digest is the review preset's digest it
// ran under, preset_changed how that differs from its baseline pass's (the
// module versions that changed, when its manifest names them), and given
// that it has a manifest and prompt to open (LEG-1076). size_tier is the
// change's size tier its manifest records, absent without a size-tier
// Prompt section (LEG-1083). repeated are the nits it left out as repeats
// of earlier findings of the loop, never posted (repeat-nit, LEG-1101).
export type ReviewRepeatedNit = { pr:number; title:string; path?:string; start_line?:number; line?:number; repeats:string; repeats_pass?:number; repeats_title?:string }
export type ReviewSizeTier = "normal" | "large" | "huge"
export type ReviewPresetChange = { from:string; modules?:{ stage:string; module:string; from:number; to:number }[] }
export type ReviewRunPass = { pass: number; state: string; verdict?: string; head?: string; heads?: Record<string, string>; findings?: number; blocking?: number; started_at?: string; ended_at?: string; digest?: string; preset_changed?: ReviewPresetChange; given?: boolean; size_tier?: ReviewSizeTier; repeated?: ReviewRepeatedNit[] }
// What a pass was given (GET /api/review-loops/{loop}/passes/{n}): its
// manifest, null on a pass from before manifests, and its reviewer's
// prompt, null until written.
export type ReviewPassGiven = { loop_id:string; pass:number; state:string; preset:string; digest?:string; baseline_pass:number; manifest:Record<string,unknown> | null; prompt:string | null }
export const fetchReviewPassGiven=(baseUrl:string,loopId:string,pass:number)=>apiFetch(baseUrl,`/api/review-loops/${encodeURIComponent(loopId)}/passes/${pass}`).then(okJSON<ReviewPassGiven>)
// A loop's passes with its shadow reviews beside them (LEG-1094), as GET
// /api/review-loops/{loop}/shadows gives them: shadows are the columns (an
// eval's variant), each pass's shadows in the same order (state "" where
// the variant has no shadow pass of it), and rows its findings, a real one
// with each column's on overlapping lines, or a shadow's alone. A cost is
// null where it is not known.
export type ReviewShadowFinding = { id?:string; pr:number; path?:string; start?:number; end?:number; severity:string; title:string }
export type ReviewShadowSide = { state?:string; reason?:string; verdict?:string; findings:number; blocking:number; tokens:number | null; wall_s:number | null; prompt_chars:number | null }
export type ReviewShadowPassView = { pass:number; real:ReviewShadowSide; shadows:ReviewShadowSide[]; rows:{ real:ReviewShadowFinding | null; shadows:(ReviewShadowFinding | null)[] }[] }
export type ReviewShadowComparison = { loop_id:string; shadows:{ eval:string; variant:string; preset?:string }[]; passes:ReviewShadowPassView[] }
export const fetchReviewShadows=(baseUrl:string,loopId:string)=>apiFetch(baseUrl,`/api/review-loops/${encodeURIComponent(loopId)}/shadows`).then(okJSON<ReviewShadowComparison>)
export type ReviewRunDetails = { phase:string; pass:number; summary:string; blocking_open:number; reason?:string; needs_you?:boolean; reviews:{pass:number;pr:number;url:string}[] | null
  loop_id?:string; outcome?:string; reviewer?:string; reviewer_model?:string; findings?:{total:number;blocking:number;nits:number;open:number}; layers?:ReviewRunLayer[]
  steward?:ReviewStewardView; approval_stands?:string; actions?:ReviewLoopAction[]; author_task?:string; author_left_running?:boolean
  author_away?:ReviewAuthorAway; fixes?:ReviewLoopFix[]; preset?:string; preset_digest?:string; passes?:ReviewRunPass[]; shadow_reviews?:number }
// work is the run's work item, with the decisions of it that are this run's:
// what says whether the run needs the operator (an older server sends none).
// graph is the workflow graph of the run's own copy of its definition;
// definition_changed and definition_missing compare that copy with the file.
export type WorkflowRunView = { run:WorkflowRun; steps:WorkflowStepRun[] | null; attempts:WorkflowAttempt[] | null; artifacts:WorkflowArtifact[] | null; details?:Record<string,unknown> | null; trigger_kind?:string; resume_task_id?:string; resume_agent_state?:"" | "running" | "waiting"; can_resume_agent?:boolean; graph?:WorkflowGraphModel | null; definition_changed?:boolean; definition_missing?:boolean; output_warnings?:string[] | null; work?:RunWork; shadow_of?:RunTrialLink; shadows?:RunTrialLink[] | null }

async function decode<T>(response:Response):Promise<T> { if (!response.ok) throw new Error(await response.text()); return response.json() }
export const fetchWorkflows=(baseUrl:string)=>apiFetch(baseUrl,"/api/workflows").then(decode<WorkflowDiscovery>)
// The runs list leaves out the runs an eval started unless trials is on
// (LEG-923); then it lists them too.
export const fetchWorkflowRuns=(baseUrl:string,trials=false)=>apiFetch(baseUrl,`/api/workflow-runs?trials=${trials?"all":"exclude"}`).then(decode<WorkflowRun[]>)
// WorkflowStats is each workflow's newest run and its runs and failures on
// each of days, the last 7 dates of the viewer's zone, oldest first.
export type WorkflowDayCount = { runs:number; failed:number }
// runs is the same summary GET /api/workflows gives, here because these
// stats refresh on every run change and the definitions do not.
export type WorkflowStats = { days:string[]; workflows:Record<string,{ last?:WorkflowRun; days:WorkflowDayCount[]; runs?:WorkflowRunSummary }> }
// codeeval-ignore lost-errors/error-to-success: a browser that cannot say its zone gets the server's days
export const viewerTimeZone=()=>{try{return Intl.DateTimeFormat().resolvedOptions().timeZone||""}catch{return ""}}
export const fetchWorkflowStats=(baseUrl:string)=>{const zone=viewerTimeZone();return apiFetch(baseUrl,`/api/workflow-stats${zone?`?${new URLSearchParams({tz:zone})}`:""}`).then(decode<WorkflowStats>)}
// setWorkflowTags writes a workflow's tags into its file.
export const setWorkflowTags=(baseUrl:string,name:string,tags:string[])=>apiFetch(baseUrl,`/api/workflows/${encodeURIComponent(name)}/tags`,{method:"PUT",headers:{"Content-Type":"application/json"},body:JSON.stringify({tags})}).then(decode<{name:string;tags:string[]}>)
// fetchWorkflowRunsOf is one workflow's newest runs, filtered and limited by
// the server: filtering the whole list here would miss them once other
// workflows had made the server's default limit of newer runs.
export const fetchWorkflowRunsOf=(baseUrl:string,name:string,limit:number)=>apiFetch(baseUrl,`/api/workflow-runs?${new URLSearchParams({workflow_name:name,limit:String(limit)})}`).then(decode<WorkflowRun[]|null>).then(runs=>runs??[])
export const fetchWorkflowRun=(baseUrl:string,id:string)=>apiFetch(baseUrl,`/api/workflow-runs/${encodeURIComponent(id)}`).then(decode<WorkflowRunView>)
export const startWorkflow=(baseUrl:string,name:string,inputs:Record<string,string>)=>apiFetch(baseUrl,`/api/workflows/${encodeURIComponent(name)}/runs`,{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({inputs})}).then(decode<WorkflowRunView>)
// setWorkflowTrigger switches a workflow's trigger on or off in this Legato
// only; its file is never changed.
export const setWorkflowTrigger=(baseUrl:string,name:string,trigger:string,enabled:boolean)=>apiFetch(baseUrl,`/api/workflows/${encodeURIComponent(name)}/triggers/${encodeURIComponent(trigger)}`,{method:"PUT",headers:{"Content-Type":"application/json"},body:JSON.stringify({enabled})}).then(decode<{status:string}>)
export type WorkflowTemplate = { name:string; title:string; description?:string; yaml:string }
export type WorkflowFolder = { id:string; label:string; path:string }
export const fetchWorkflowTemplates=(baseUrl:string)=>apiFetch(baseUrl,"/api/workflow-templates").then(decode<{templates:WorkflowTemplate[];folders:WorkflowFolder[]}>)
export const cancelWorkflow=(baseUrl:string,id:string)=>apiFetch(baseUrl,`/api/workflow-runs/${encodeURIComponent(id)}/cancel`,{method:"POST"}).then(decode<WorkflowRunView>)
const forceBody=(force:boolean)=>({method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({force})})
export const triggerWorkflowStep=(baseUrl:string,id:string,step:string,force=false)=>apiFetch(baseUrl,`/api/workflow-runs/${encodeURIComponent(id)}/steps/${encodeURIComponent(step)}/trigger`,forceBody(force)).then(decode<WorkflowRunView>)
export const retryWorkflowStep=(baseUrl:string,id:string,step:string,force=false)=>apiFetch(baseUrl,`/api/workflow-runs/${encodeURIComponent(id)}/steps/${encodeURIComponent(step)}/retry`,forceBody(force)).then(decode<WorkflowRunView>)
// Resumes the interrupted agent of a suspended step, which goes on with the same attempt.
export const resumeWorkflowStep=(baseUrl:string,id:string,step:string)=>apiFetch(baseUrl,`/api/workflow-runs/${encodeURIComponent(id)}/steps/${encodeURIComponent(step)}/resume`,{method:"POST"}).then(decode<WorkflowRunView>)
export const promptWorkflowStep=(baseUrl:string,id:string,step:string)=>apiFetch(baseUrl,`/api/workflow-runs/${encodeURIComponent(id)}/steps/${encodeURIComponent(step)}/prompt`,{method:"POST"}).then(decode<WorkflowRunView>)
export async function fetchWorkflowArtifact(baseUrl:string,id:string):Promise<Blob>{const response=await apiFetch(baseUrl,`/api/workflow-artifacts/${encodeURIComponent(id)}`);if(!response.ok)throw new Error(await response.text());return response.blob()}
// MergeWaitDetails is a waiting github.pr.wait step, as the run's details
// give it (LEG-614).
export type MergeWaitDetails = { repo:string; pr_number:number; url?:string; head_branch?:string; base_branch?:string; status?:PullStatus; task_id?:string; task_title?:string; agent?:"" | "running" | "waiting"; notify:boolean; brief_id?:string; brief_count?:number; brief_title?:string; brief_url?:string }
// BriefGateDetails is a review loop's human gate (github.pr.review.wait,
// mode brief): its brief, how many items still hold it, and where it is read.
export type BriefGateDetails = { brief_id?:string; pending:number; title:string; url?:string }
// resumeWorkflowAgent starts the run's card agent with a macro, or sends the
// macro to the one running.
export const resumeWorkflowAgent=(baseUrl:string,id:string,macro:string)=>apiFetch(baseUrl,`/api/workflow-runs/${encodeURIComponent(id)}/resume-agent`,{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({macro})}).then(decode<{task_id:string;started:boolean;queued:boolean;agent_kind?:string}>)
// workflowStepAction takes a step's action: a gate's choice (choose:<option>),
// or retry, skip or stop on a step paused after a failure.
export const workflowStepAction=(baseUrl:string,id:string,step:string,action:string,text?:string)=>apiFetch(baseUrl,`/api/workflow-runs/${encodeURIComponent(id)}/steps/${encodeURIComponent(step)}/action`,{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({action,text})}).then(decode<WorkflowRunView>)
export const anotherReviewPass=(baseUrl:string,id:string,step:string)=>apiFetch(baseUrl,`/api/workflow-runs/${encodeURIComponent(id)}/steps/${encodeURIComponent(step)}/another-pass`,{method:"POST"}).then(decode<WorkflowRunView>)
// stopTaskAgent stops a task's agent, as the agents page's Stop does: the
// author agent a review loop left running.
export const stopTaskAgent=(baseUrl:string,taskId:string)=>apiFetch(baseUrl,"/api/agents/kill",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({task_id:taskId})}).then(decode<{status:string}>)

// The workflow graph as the server builds it (internal/engine/workflow
// graph.go): its nodes and edges. lib/workflowGraph.ts holds the words
// that draw it.
export type GraphTrigger = { kind: string; summary: string; enabled: boolean; confirm?: boolean; max_runs_per_day?: number; definition?: Record<string, unknown> }
export type GraphGate = "manual" | "agent_ended"
// A loop step's loop (graph version 2): its form, its most passes, and what
// it goes over or ends on, in words.
export type GraphLoop = { form: "over" | "next" | "repeat"; max: number; summary?: string; until?: string }
// path is the step's path without a pass: its ID, or in a loop's body the
// loop's path, a slash and its ID (each/build). A loop (group "loop") holds
// its body's steps, whose parent is its node.
export type GraphStep = { id: string; path?: string; title: string; type: string; start: "automatic" | "manual" | "agent_ended"; gate?: GraphGate; group?: "review_loop" | "loop"; loop?: GraphLoop; key: { field?: string; value?: string }; definition: WorkflowStepDefinition }
export type GraphNode = { id: string; kind: "trigger" | "step" | "inner"; trigger?: GraphTrigger; step?: GraphStep; inner?: { role: string; title: string }; parent?: string }
// A branch edge leads into a step with if: (condition, in words), or past it
// (skip) to where the run goes when the step is skipped.
export type GraphEdge = { id: string; kind: "start" | "order" | "data" | "loop" | "branch" | string; source: string; target: string; outputs?: string[]; condition?: string; skip?: boolean }
export type WorkflowGraphModel = { version: number; nodes: GraphNode[]; edges: GraphEdge[] }
