import type { QueryKey } from "@tanstack/react-query"
import type { WSMessage } from "./agentWire"
import { queryKeys } from "./query"

/** A query to read again: one key exactly, or every key under a prefix. */
export interface Invalidation {
  queryKey: QueryKey
  exact: boolean
}

/**
 * The kinds of workflow_changed that are about the workflows' definitions
 * and trigger switches rather than a run: only these read the definitions
 * (and their trigger_states) again, so a busy run never rediscovers the
 * workflow files.
 */
const DEFINITION_KINDS = new Set(["definitions", "trigger"])

/**
 * The queries a push message makes stale. Messages that carry their own
 * state (repository_cache, agent_list) set it instead and ask for nothing.
 */
export function invalidationsFor(message: WSMessage, baseUrl: string): Invalidation[] {
  const keys: Invalidation[] = []
  const exact = (queryKey: QueryKey) => keys.push({ queryKey, exact: true })
  const prefix = (queryKey: QueryKey) => keys.push({ queryKey, exact: false })
  switch (message.type) {
    case "review_changed":
      exact(queryKeys.reviewQueue(baseUrl, false))
      exact(queryKeys.reviewQueue(baseUrl, true))
      if (message.tour_id) {
        exact(queryKeys.reviewTour(baseUrl, message.tour_id))
        exact(queryKeys.handoff(baseUrl, message.tour_id))
      }
      // A brief's question, answer or queue mark (no tour_id): any open
      // brief entry, its changes, and any open tour, whose Brief tab may
      // carry the brief.
      prefix([baseUrl, "review-brief"])
      prefix([baseUrl, "review-brief-diff"])
      if (!message.tour_id) prefix([baseUrl, "review-tour"])
      exact(queryKeys.navigationSummary(baseUrl))
      break
    case "plan_changed":
      exact(queryKeys.plans(baseUrl))
      // The plan, each revision of it read, and its revisions.
      if (message.plan_id) prefix(queryKeys.plan(baseUrl, message.plan_id))
      exact(queryKeys.navigationSummary(baseUrl))
      break
    case "design_changed":
      // A design's revision, comment or verdict (LEG-768).
      if (message.design_id) prefix([baseUrl, "design", message.design_id])
      exact(queryKeys.designs(baseUrl))
      exact(queryKeys.navigationSummary(baseUrl))
      break
    case "attention_changed":
      exact(queryKeys.attention(baseUrl))
      // A card says its agent left a note (needs_you).
      prefix([baseUrl, "board"])
      exact(queryKeys.railAttention(baseUrl))
      // A run's review loop waits on the operator or on its agent
      // author as the rail says (LEG-543): an open run reads it again.
      prefix([baseUrl, "workflow-run"])
      prefix([baseUrl, "review-pass-given"])
      exact(queryKeys.navigationSummary(baseUrl))
      // A loop's author waiting on the operator is on the Shipping page.
      exact(queryKeys.shipping(baseUrl))
      break
    case "approvals_changed":
      exact(queryKeys.approvals(baseUrl))
      // A set that ran without asking is an approval decided at once.
      exact(queryKeys.reeveAuto(baseUrl))
      exact(queryKeys.peerApprovals(baseUrl))
      // A decided approval may enroll or remove a device.
      exact(queryKeys.devices(baseUrl))
      exact(queryKeys.navigationSummary(baseUrl))
      break
    case "workflow_changed":
      prefix(queryKeys.workflowRuns(baseUrl))
      prefix([baseUrl, "workflow-stats"])
      prefix([baseUrl, "workflow-runs-of"])
      // A run's change refreshes that run's page, never every run's.
      if (message.workflow_run_id) exact(queryKeys.workflowRun(baseUrl, message.workflow_run_id))
      exact(queryKeys.navigationSummary(baseUrl))
      if (message.kind && DEFINITION_KINDS.has(message.kind)) {
        exact(queryKeys.workflowDefinitions(baseUrl))
        exact(queryKeys.workflowMap(baseUrl))
        // An eval is checked against the workflows it names.
        exact(queryKeys.evals(baseUrl))
        // An eval's page and its scorecard read the eval as it loads now.
        prefix([baseUrl, "eval"])
        prefix([baseUrl, "eval-scorecard"])
      }
      // A review loop moves with its run (kind review_loop among them),
      // and its brief with it: written, or an item's outcome recorded.
      else {
        exact(queryKeys.shipping(baseUrl))
        exact(queryKeys.reviewQueue(baseUrl, false))
        exact(queryKeys.reviewQueue(baseUrl, true))
        prefix([baseUrl, "review-brief"])
        // What an open pass was given grows while it runs (refusals,
        // dropped findings, its prompt), and the event names no loop.
        prefix([baseUrl, "review-pass-given"])
        // A gate that waits, or no longer waits, on a plan or a design
        // moves it on the Plans or Designs page.
        exact(queryKeys.plans(baseUrl))
        exact(queryKeys.designs(baseUrl))
      }
      break
    case "plugin_records_changed":
      // A plugin kept a record: the Plugins menu's badges count them.
      prefix([baseUrl, "agent-plugins"])
      break
    case "agent_ui_changed":
      // An agent showed, replaced or lost an artifact or a card.
      if (message.task_id) exact(queryKeys.agentUIItems(baseUrl, message.task_id))
      if (message.item_id) prefix([baseUrl, "agent-ui-item", message.item_id])
      break
    case "cards_changed":
      prefix([baseUrl, "board"])
      prefix([baseUrl, "task"])
      // The Designs page shows each design's task (title, archived), and a
      // deleted task takes its designs with it, with no design_changed.
      exact(queryKeys.designs(baseUrl))
      break
    case "pr_status_changed":
      // Where a pull request stands, on every page that shows it. It names
      // none, so each open page is read again.
      prefix([baseUrl, "board"])
      prefix([baseUrl, "task"])
      exact(queryKeys.shipping(baseUrl))
      prefix([baseUrl, "workflow-run"])
      prefix([baseUrl, "review-pass-given"])
      exact(queryKeys.reviewQueue(baseUrl, false))
      exact(queryKeys.reviewQueue(baseUrl, true))
      prefix([baseUrl, "review-tour"])
      prefix([baseUrl, "review-brief"])
      break
    case "agent_stage_changed":
      // An agent's stage moved: its card's strip, its stage history, and the agents cache.
      exact(queryKeys.agents(baseUrl))
      prefix([baseUrl, "board"])
      prefix([baseUrl, "agent-stage-history"])
      break
    case "agents_changed":
      exact(queryKeys.agents(baseUrl))
      exact(queryKeys.jobClones(baseUrl))
      exact(queryKeys.reeve(baseUrl))
      exact(queryKeys.navigationSummary(baseUrl))
      prefix([baseUrl, "board"])
      // An agent started in the background began, or failed.
      exact(queryKeys.preparingAgents(baseUrl))
      exact(queryKeys.interruptedAgents(baseUrl))
      // Runs start and end with agents.
      prefix([baseUrl, "sessions"])
      prefix([baseUrl, "session"])
      // An author agent's state is on the Shipping page.
      exact(queryKeys.shipping(baseUrl))
      break
    case "work_items_changed":
      // The state engine wrote: Mission Control, its count, and the open
      // page of any item, which shows what other items wait for of it;
      // and the state beside a card, a task and a run.
      exact(queryKeys.agents(baseUrl))
      prefix(queryKeys.workItems(baseUrl))
      // Attention's decisions are of them, as they are now.
      exact(queryKeys.attention(baseUrl))
      exact(queryKeys.railAttention(baseUrl))
      exact(queryKeys.shipping(baseUrl))
      prefix([baseUrl, "board"])
      prefix([baseUrl, "task"])
      prefix(queryKeys.workflowRuns(baseUrl))
      prefix([baseUrl, "workflow-stats"])
      prefix([baseUrl, "workflow-runs-of"])
      prefix([baseUrl, "workflow-run"])
      prefix([baseUrl, "review-pass-given"])
      exact(queryKeys.navigationSummary(baseUrl))
      break
    case "eval_scores_changed":
      // Scores written or superseded in any process (LEG-934): the named
      // runs' scores, or every open run's on a resync.
      if (message.resync) {
        prefix([baseUrl, "workflow-run-scores"])
        prefix([baseUrl, "eval-scorecard"])
        prefix([baseUrl, "eval-trials"])
        break
      }
      for (const runId of message.run_ids ?? []) exact(queryKeys.workflowRunScores(baseUrl, runId))
      // The named evals' scorecards, every filter of each, and their
      // trials, whose runs the scores are of (LEG-914).
      for (const name of message.evals ?? []) {
        prefix(queryKeys.evalScorecards(baseUrl, name))
        exact(queryKeys.evalTrials(baseUrl, name))
      }
      break
    case "usage_changed":
      // The process that reads the subscriptions' usage kept a reading.
      exact(queryKeys.subscriptionUsage(baseUrl))
      exact(queryKeys.adapters(baseUrl))
      break
    case "server_theme_changed":
      prefix(queryKeys.meta(baseUrl))
      exact(queryKeys.themePreference(baseUrl))
      exact(queryKeys.settings(baseUrl))
      break
    case "settings_changed":
      // Another browser changed this server's settings.
      exact(queryKeys.settings(baseUrl))
      exact(queryKeys.configSettings(baseUrl))
      exact(queryKeys.configLists(baseUrl))
      exact(queryKeys.reviewPresets(baseUrl))
      // The rail's settings choose what it shows.
      exact(queryKeys.railAttention(baseUrl))
      exact(queryKeys.macros(baseUrl))
      // codeeval.updates is the CodeEval card's mode.
      exact(queryKeys.codeeval(baseUrl))
      break
    case "update_changed":
      // A check, a new mode, or an update installing: the settings
      // carry where updates stand, and CodeEval's card where it stands.
      exact(queryKeys.settings(baseUrl))
      exact(queryKeys.codeeval(baseUrl))
      break
  }
  return keys
}

/** Whether a workflow_changed is about a run rather than the definitions. */
export function isRunChange(message: WSMessage): boolean {
  return message.type === "workflow_changed" && !(message.kind && DEFINITION_KINDS.has(message.kind))
}

/** How long a burst of push messages must stop before its refetch. */
export const COALESCE_MS = 75
/** The longest a steady stream of messages holds a refetch back. */
export const MAX_WAIT_MS = 1000

export interface Coalesced {
  (): void
  cancel(): void
}

/**
 * fn, called once a burst of calls stops for wait ms, and at least every
 * maxWait ms while the calls keep coming.
 */
export function coalesce(fn: () => void, wait = COALESCE_MS, maxWait = MAX_WAIT_MS): Coalesced {
  let timer: ReturnType<typeof setTimeout> | undefined
  let since: number | undefined
  const call = () => {
    const now = Date.now()
    if (timer) clearTimeout(timer)
    since ??= now
    timer = setTimeout(() => {
      timer = undefined
      since = undefined
      fn()
    }, Math.max(0, Math.min(wait, since + maxWait - now)))
  }
  call.cancel = () => {
    if (timer) clearTimeout(timer)
    timer = undefined
    since = undefined
  }
  return call
}
