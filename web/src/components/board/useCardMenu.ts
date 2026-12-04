import { useCallback, useMemo, useState } from "react"
import { useNavigate } from "react-router-dom"
import { useServer } from "../../hooks/useServer"
import { useToast } from "../../hooks/useToast"
import { useWorkflows } from "../../hooks/useWorkflow"
import type { BoardCard, BoardColumn, PRMetaView } from "../../lib/board-types"
import type { CardWorkflowOption } from "../../lib/card-workflows"
import { macroNotice, startMacro, useMacros, type Macro, type MacroPR } from "../../lib/macros"
import { useReviewEngine } from "../../lib/reviewEngine"
import { lookupReviewLoop, useReviewLoops } from "../../lib/reviewLoops"

function openPullRequests(card: BoardCard): PRMetaView[] {
  return (card.pull_requests ?? []).filter((pr) => pr.repo && !["MERGED", "CLOSED"].includes(pr.state.toUpperCase()))
}

// The macros of the board's cards, and starting one on a card or on one of
// its pull requests: it starts the task's agent, or is queued to the one
// running. Read as each card menu opens, so an edit shows, and on load only
// when a card has a pull request line to put them on.
function useCardMacros(columns: BoardColumn[], menuCard: BoardCard | undefined) {
  const { baseUrl } = useServer()
  const { addToast } = useToast()
  const showsPullRequests = columns.some((column) => column.cards.some((card) => (card.pull_requests ?? []).length > 0))
  const macros = useMacros(baseUrl, menuCard ? `menu:${menuCard.id}` : showsPullRequests ? "page" : null)
  const run = useCallback(async (card: BoardCard, macro: Macro, pr?: MacroPR) => {
    try {
      addToast(macroNotice(macro.name, await startMacro(baseUrl, card.id, macro.name, pr)), "success")
    } catch (reason) {
      addToast(`${macro.name}: ${reason instanceof Error ? reason.message : String(reason)}`, "error")
    }
  }, [baseUrl, addToast])
  return useMemo(() => ({ list: macros, run: (card: BoardCard, macro: Macro, pr?: MacroPR) => { void run(card, macro, pr) } }), [macros, run])
}

// The menu of a card, and the dialogs it opens by itself.
export function useCardMenu(columns: BoardColumn[]) {
  const { baseUrl } = useServer()
  const navigate = useNavigate()
  const workflows = useWorkflows()
  const [menu, setMenu] = useState<{ card: BoardCard; position: { x: number; y: number } } | null>(null)
  // An away task being recalled.
  const [recalling, setRecalling] = useState<BoardCard | null>(null)
  const [workflow, setWorkflow] = useState<{ card: BoardCard; workflow: CardWorkflowOption } | null>(null)
  // A review loop to start on a card's pull request, its agent the author.
  const [reviewLoop, setReviewLoop] = useState<{ pr: PRMetaView; scope?: "stack" | "pr"; agentAuthor: boolean } | null>(null)
  // The built-in review-loop every review starts (spec LEG-559).
  const reviewLoopDefinition = workflows.data?.definitions?.find((definition) => definition.name === "review-loop")

  const startReviewLoop = useCallback(async (pr: PRMetaView, scope?: "stack" | "pr", stackAgent?: boolean) => {
    // Looked up again: a loop started since the menu opened is shown, not a
    // second. With none, the review is an agent's only when Legato's author
    // App opened the pull request, and a stack's only when it opened every
    // layer (the menu's mode for the stack).
    // codeeval-ignore lost-errors/error-to-success: a lookup that fails offers to start a loop; starting one refuses a pull request a loop holds, naming that loop
    const found = await lookupReviewLoop(baseUrl, pr.repo, pr.pr_number).catch(() => null)
    if (found?.loop) navigate(found.loop.link)
    else setReviewLoop({ pr, scope, agentAuthor: found?.agent_author === true && (scope !== "stack" || stackAgent === true) })
  }, [baseUrl, navigate])

  const macros = useCardMacros(columns, menu?.card)
  // Whether a review can start: read as each card menu opens.
  const reviewEngine = useReviewEngine(baseUrl, menu)
  // The menu card's open pull requests, each looked up as the menu opens
  // while the engine runs: the loop that holds it, or whose it is.
  const reviewPRs = useMemo(() => menu && reviewLoopDefinition ? openPullRequests(menu.card) : [], [menu, reviewLoopDefinition])
  const engineRuns = Boolean(reviewEngine?.running)
  const reviewLoops = useReviewLoops(baseUrl, engineRuns ? reviewPRs : [], engineRuns ? menu : null)

  const open = useCallback((card: BoardCard, position: { x: number; y: number }) => setMenu({ card, position }), [])
  const close = useCallback(() => setMenu(null), [])

  return {
    menu, open, close,
    workflows, workflow, setWorkflow,
    reviewLoopDefinition, reviewEngine, reviewPRs, reviewLoops, reviewLoop, setReviewLoop, startReviewLoop,
    recalling, setRecalling,
    macros,
  }
}

export type CardMenuState = ReturnType<typeof useCardMenu>
