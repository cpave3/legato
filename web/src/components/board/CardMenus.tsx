import { useState } from "react"
import { useNavigate } from "react-router-dom"
import { useServer } from "../../hooks/useServer"
import { cardMacroPRs } from "../../lib/cardMacros"
import { cardWorkflowOptions } from "../../lib/card-workflows"
import { ReviewScopeDialog } from "../ReviewScopePreview"
import { RunWorkflowDialog } from "../RunWorkflowDialog"
import { RecallDialog } from "./AwayActions"
import type { Overlay } from "./boardOverlay"
import { CardContextMenu, type CardContextAction } from "./CardContextMenu"
import { macroPR } from "./prMacrosContext"
import type { CardMenuState } from "./useCardMenu"
import type { BoardCard, PRMetaView } from "../../lib/board-types"

function openLink(url: string | undefined) {
  if (url) window.open(url, "_blank", "noopener")
}

// What could not be read of the workflows, if anything.
function workflowWarning({ data, error }: CardMenuState["workflows"]): string {
  const invalid = (data?.errors ?? []).map((item) => `${item.path}: ${item.error}`).join("; ")
  return invalid || (error ?? "")
}

// The menu of a card, and the dialogs it opens by itself.
export function CardMenus({ state, canHandOff, onOpenDetail, setOverlay, onAwayNotice }: {
  state: CardMenuState
  canHandOff: boolean
  onOpenDetail: (cardId: string) => void
  setOverlay: (overlay: Overlay) => void
  onAwayNotice: (text: string, error: boolean) => void
}) {
  const { baseUrl } = useServer()
  const { menu, workflows, workflow, reviewLoop, reviewLoopDefinition, recalling } = state
  const repositories = workflows.data?.repositories ?? []
  // The review whose scope the operator is previewing (LEG-1078).
  const [previewing, setPreviewing] = useState<{ pr: PRMetaView; scope?: "stack" | "pr" } | null>(null)

  const act = (card: BoardCard, action: CardContextAction) => {
    state.close()
    switch (action) {
      case "open":
        onOpenDetail(card.id)
        break
      case "move":
      case "delete":
      case "handoff":
        setOverlay({ kind: action, card })
        break
      case "openOnWorker":
        openLink(card.away?.url)
        break
      case "openSource":
        openLink(card.source_url)
        break
      case "recall":
        state.setRecalling(card)
        break
    }
  }

  return (
    <>
      {menu && <OpenCardMenu state={state} menu={menu} canHandOff={canHandOff} onAction={(action) => act(menu.card, action)} onPreviewReview={(pr, scope) => setPreviewing({ pr, scope })} />}
      {previewing && <ReviewScopeDialog repo={previewing.pr.repo} pr={previewing.pr.pr_number} scope={previewing.scope} onClose={() => setPreviewing(null)} />}
      {recalling && <RecallDialog baseUrl={baseUrl} card={recalling} onClose={() => state.setRecalling(null)} onNotice={onAwayNotice} />}
      {reviewLoop && reviewLoopDefinition && (
        <RunWorkflowDialog
          definition={reviewLoopDefinition}
          repositories={repositories}
          initialValues={{
            repo: reviewLoop.pr.repo,
            pr_number: String(reviewLoop.pr.pr_number),
            agent_author: String(reviewLoop.agentAuthor),
            ready: String(reviewLoop.agentAuthor),
            ...(reviewLoop.scope ? { scope: reviewLoop.scope } : {}),
          }}
          readOnlyInputs={["repo", "pr_number", "agent_author", "ready", "scope"]}
          hiddenInputs={["prs", "max_reentries"]}
          onClose={() => state.setReviewLoop(null)}
        />
      )}
      {workflow && (
        <RunWorkflowDialog
          definition={workflow.workflow.definition}
          repositories={repositories}
          initialValues={{ [workflow.workflow.taskInput]: workflow.card.id }}
          readOnlyInputs={[workflow.workflow.taskInput]}
          onClose={() => state.setWorkflow(null)}
        />
      )}
    </>
  )
}

function OpenCardMenu({ state, menu: { card, position }, canHandOff, onAction, onPreviewReview }: {
  state: CardMenuState
  menu: NonNullable<CardMenuState["menu"]>
  canHandOff: boolean
  onAction: (action: CardContextAction) => void
  onPreviewReview: (pr: PRMetaView, scope?: "stack" | "pr") => void
}) {
  const navigate = useNavigate()
  const { workflows, reviewEngine, macros } = state
  return (
    <CardContextMenu
      card={card}
      position={position}
      workflows={cardWorkflowOptions(workflows.data?.definitions ?? [])}
      workflowLoading={workflows.loading}
      workflowWarning={workflowWarning(workflows)}
      canHandOff={canHandOff}
      onAction={onAction}
      onWorkflow={(workflow) => { state.setWorkflow({ card, workflow }); state.close() }}
      reviewPasses={reviewEngine ? state.reviewPRs : []}
      reviewUnavailable={reviewEngine && !reviewEngine.running ? reviewEngine.reason : undefined}
      reviewStack={Boolean(state.reviewLoopDefinition?.inputs?.scope)}
      reviewLoops={state.reviewLoops}
      onReviewPasses={(pr, scope, agentAuthor) => { void state.startReviewLoop(pr, scope, agentAuthor) }}
      onOpenReviewLoop={(loop) => navigate(loop.link)}
      onPreviewReview={onPreviewReview}
      macros={macros.list.macros}
      suggested={macros.list.suggested}
      onMacro={(macro) => macros.run(card, macro)}
      macroPRs={cardMacroPRs(card)}
      onPRMacro={(pr, macro) => macros.run(card, macro, macroPR(pr))}
      onManageMacros={() => navigate("/macros")}
      onClose={state.close}
    />
  )
}
