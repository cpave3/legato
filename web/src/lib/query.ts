import { QueryClient } from "@tanstack/react-query"

export const queryKeys = {
  meta: (baseUrl: string) => [baseUrl, "meta"] as const,
  doctor: (baseUrl: string) => [baseUrl, "doctor"] as const,
  setup: (baseUrl: string) => [baseUrl, "setup"] as const,
  themePreference: (baseUrl: string) => [baseUrl, "theme-preference"] as const,
  jobClones: (baseUrl: string) => [baseUrl, "job-clones"] as const,
  settings: (baseUrl: string) => [baseUrl, "settings"] as const,
  configSettings: (baseUrl: string) => [baseUrl, "config-settings"] as const,
  configLists: (baseUrl: string) => [baseUrl, "config-lists"] as const,
  reviewPresets: (baseUrl: string) => [baseUrl, "review-presets"] as const,
  macros: (baseUrl: string) => [baseUrl, "macros"] as const,
  adapters: (baseUrl: string) => [baseUrl, "adapters"] as const,
  reeve: (baseUrl: string) => [baseUrl, "reeve"] as const,
  reeveEngram: (baseUrl: string) => [baseUrl, "reeve", "engram"] as const,
  reeveAuto: (baseUrl: string) => [baseUrl, "reeve", "auto"] as const,
  knowledgeHealth: (baseUrl: string) => [baseUrl, "knowledge", "health"] as const,
  // The knowledge base's pages a search finds, and its open rooms (LEG-1048).
  knowledgePages: (baseUrl: string, query: string) => [baseUrl, "knowledge", "pages", query] as const,
  knowledgeRooms: (baseUrl: string) => [baseUrl, "knowledge", "rooms"] as const,
  localVoice: (baseUrl: string) => [baseUrl, "voice", "local"] as const,
  // Where CodeEval stands (Settings › Agents › CodeEval).
  codeeval: (baseUrl: string) => [baseUrl, "codeeval"] as const,
  navigationSummary: (baseUrl: string) => [baseUrl, "navigation-summary"] as const,
  board: (baseUrl: string, workspace?: string) => [baseUrl, "board", workspace ?? ""] as const,
  task: (baseUrl: string, taskId: string) => [baseUrl, "task", taskId] as const,
  reviewQueue: (baseUrl: string, includeCapturing: boolean) => [baseUrl, "review-queue", includeCapturing] as const,
  handoff: (baseUrl: string, tourId: string) => [baseUrl, "handoff", tourId] as const,
  reviewTour: (baseUrl: string, tourId: string) => [baseUrl, "review-tour", tourId] as const,
  // A review loop's brief entry and its pull requests' changes.
  reviewBrief: (baseUrl: string, loopId: string) => [baseUrl, "review-brief", loopId] as const,
  // What a loop's pass was given: its manifest and prompt (LEG-1076).
  reviewPassGiven: (baseUrl: string, loopId: string, pass: number) => [baseUrl, "review-pass-given", loopId, pass] as const,
  // A loop's passes with its shadow reviews beside them (LEG-1094).
  reviewShadows: (baseUrl: string, loopId: string) => [baseUrl, "review-shadows", loopId] as const,
  // The scope preview of a pass, by what it is of and the preset asked
  // for (LEG-1078).
  reviewScope: (baseUrl: string, target: string, preset: string) => [baseUrl, "review-scope", target, preset] as const,
  // Keyed by the brief too: a later revision's heads are other changes.
  reviewBriefDiff: (baseUrl: string, loopId: string, briefId: string) => [baseUrl, "review-brief-diff", loopId, briefId] as const,
  plans: (baseUrl: string) => [baseUrl, "plans"] as const,
  // Every design, grouped for the Designs page (LEG-792).
  designs: (baseUrl: string) => [baseUrl, "designs"] as const,
  plan: (baseUrl: string, planId: string) => [baseUrl, "plan", planId] as const,
  // A design at a revision (0: the latest); every revision's refreshes
  // through the prefix [baseUrl, "design", designId].
  design: (baseUrl: string, designId: string, revision = 0) => [baseUrl, "design", designId, revision] as const,
  attention: (baseUrl: string) => [baseUrl, "attention"] as const,
  // The rail's view of Attention (GET /api/attention?view=rail).
  railAttention: (baseUrl: string) => [baseUrl, "attention", "rail"] as const,
  approvals: (baseUrl: string) => [baseUrl, "approvals"] as const,
  peerApprovals: (baseUrl: string) => [baseUrl, "peer-approvals"] as const,
  devices: (baseUrl: string) => [baseUrl, "devices"] as const,
  workflowDefinitions: (baseUrl: string) => [baseUrl, "workflow-definitions"] as const,
  // The map of every workflow and the calls between them (GET /api/workflows/graph).
  workflowMap: (baseUrl: string) => [baseUrl, "workflow-map"] as const,
  workflowRuns: (baseUrl: string) => [baseUrl, "workflow-runs"] as const,
  // The runs list with the runs an eval started (the Eval trials filter,
  // LEG-923): under workflowRuns, so what refreshes it refreshes this.
  workflowRunsWithTrials: (baseUrl: string) => [baseUrl, "workflow-runs", "trials"] as const,
  // Every eval file, valid or not (GET /api/evals).
  evals: (baseUrl: string) => [baseUrl, "evals"] as const,
  // The agent tools that can judge a model scorer (GET /api/eval-judges).
  evalJudges: (baseUrl: string) => [baseUrl, "eval-judges"] as const,
  // One eval, on its page (GET /api/evals/{name}).
  eval: (baseUrl: string, name: string) => [baseUrl, "eval", name] as const,
  // An eval's scorecards, one per filter (GET /api/evals/{name}/scorecard):
  // evalScorecards is the prefix eval_scores_changed reads again (LEG-914).
  evalScorecards: (baseUrl: string, name: string) => [baseUrl, "eval-scorecard", name] as const,
  evalScorecard: (baseUrl: string, name: string, filter: string) => [baseUrl, "eval-scorecard", name, filter] as const,
  // An eval's trials (GET /api/evals/{name}/trials).
  evalTrials: (baseUrl: string, name: string) => [baseUrl, "eval-trials", name] as const,
  // day is the viewer's local date, so the 7 days move on at midnight.
  workflowStats: (baseUrl: string, day: string) => [baseUrl, "workflow-stats", day] as const,
  // One workflow's runs, as its page lists them; every one refreshes on
  // workflow_changed through the prefix.
  workflowRunsOf: (baseUrl: string, name: string) => [baseUrl, "workflow-runs-of", name] as const,
  workflowRun: (baseUrl: string, runId: string) => [baseUrl, "workflow-run", runId] as const,
  // A run's trace (GET /api/workflow-runs/{run_id}/trace); stamp changes
  // when the run's attempts do, so the trace is read again (LEG-910).
  workflowRunTrace: (baseUrl: string, runId: string, stamp: string) => [baseUrl, "workflow-run-trace", runId, stamp] as const,
  // A run's eval scores (GET /api/workflow-runs/{run_id}/scores), read
  // again when eval_scores_changed names the run (LEG-934). Not under
  // "workflow-run", so a run's step changes never read them again.
  workflowRunScores: (baseUrl: string, runId: string) => [baseUrl, "workflow-run-scores", runId] as const,
  // Every work item, on Mission Control (GET /api/work-items).
  // It is the prefix of each one's.
  workItems: (baseUrl: string) => [baseUrl, "work-items"] as const,
  // One work item, on its page (GET /api/work-items/{task_id}).
  workItem: (baseUrl: string, taskId: string) => [baseUrl, "work-items", taskId] as const,
  // Every review loop on the Shipping page (GET /api/shipping).
  shipping: (baseUrl: string) => [baseUrl, "shipping"] as const,
  agentUIItems: (baseUrl: string, taskId: string) => [baseUrl, "agent-ui-items", taskId] as const,
  // revision 0 is "the latest", which changes when the agent shows it again.
  agentUIItem: (baseUrl: string, itemId: string, revision = 0) => [baseUrl, "agent-ui-item", itemId, revision] as const,
  // Every running and recent agent session (GET /api/agents); populated by
  // AgentsPage and agent_list pushes, and read lazily by the command palette.
  agents: (baseUrl: string) => [baseUrl, "agents"] as const,
  // Agents being started in the background while their clone is made.
  preparingAgents: (baseUrl: string) => [baseUrl, "preparing-agents"] as const,
  interruptedAgents: (baseUrl: string) => [baseUrl, "interrupted-agents"] as const,
  // The Claude and Codex subscriptions' usage; usage_changed refreshes it.
  subscriptionUsage: (baseUrl: string) => [baseUrl, "subscription-usage"] as const,
  // The session history: a page of it for some filters, and one entry.
  sessions: (baseUrl: string, filters: object) => [baseUrl, "sessions", filters] as const,
  session: (baseUrl: string, id: number) => [baseUrl, "session", id] as const,
  // How each repository's copy in the server's cache stands, by owner/name;
  // repository_cache messages update it.
  repositoryCache: (baseUrl: string) => [baseUrl, "repository-cache"] as const,
  // What an agent's work has changed since it left its base, or started.
  agentChanges: (baseUrl: string, taskId: string, from: string) => [baseUrl, "agent-changes", taskId, from] as const,
  // The plugins an agent's view offers, and one's page.
  agentPlugins: (baseUrl: string, taskId: string) => [baseUrl, "agent-plugins", taskId] as const,
  pluginPage: (baseUrl: string, taskId: string, name: string, page = "") => [baseUrl, "plugin-page", taskId, name, page] as const,
  reviewBriefing: (baseUrl: string, taskId: string) => [baseUrl, "review-briefing", taskId] as const,
  reviewBriefingPage: (baseUrl: string, taskId: string, path: string, version: string) => [baseUrl, "review-briefing-page", taskId, path, version] as const,
}

// readWorkAgain reads again every place a decision shows: Mission Control and
// an item's page, Shipping, Attention and its rail, and the counts.
export async function readWorkAgain(client: QueryClient, baseUrl: string) {
  const { workItems, shipping, attention, navigationSummary } = queryKeys
  await Promise.all([workItems, shipping, attention, navigationSummary].map((key) => client.invalidateQueries({ queryKey: key(baseUrl) })))
}

export function createQueryClient() {
  return new QueryClient({
    defaultOptions: {
      queries: {
        staleTime: Infinity,
        retry: false,
        refetchOnWindowFocus: false,
        refetchOnReconnect: false,
      },
    },
  })
}
