import { useEffect, useState } from "react"
import { BrowserRouter, Routes, Route, Navigate, useLocation } from "react-router-dom"
import { Layout } from "./components/shell/Layout"
import { TokenPrompt } from "./components/TokenPrompt"
import { AgentsPage } from "./pages/Agents"
import { BoardPage } from "./pages/Board"
import {
  AttentionPage, AuditPage, DesignPage, DesignsPage, KnowledgePage, KnowledgeRoomPage, LearningDetailPage, LearningsPage, MacrosPage, MissionControlPage, MissionItemPage, PlanPage, PlanQueuePage, RemotePage, ReportsPage, UsagePage,
  ReviewBriefPage, ReviewQueuePage, ReviewTourPage, SessionHistoryPage, SettingsPage, ShippingPage, WorkflowEditPage,
  EvalPage, WorkflowPage, WorkflowRunPage, WorkflowsPage,
} from "./pages/lazyPages"
import { clearToken } from "./lib/auth"
import { SettingsRequestError, useSettings } from "./hooks/useSettings"

// AttentionRoute is the list of every Attention item (?view=all); Mission
// Control took the place of the dashboard that was at the bare address.
export function AttentionRoute() {
  const { search } = useLocation()
  if (new URLSearchParams(search).get("view") === "all") return <AttentionPage />
  return <Navigate to={{ pathname: "/mission", search }} replace />
}

export default function App() {
  const [authState, setAuthState] = useState<"checking" | "ok" | "needs_token">("checking")
  const settings = useSettings("")

  useEffect(() => {
    if (settings.isSuccess) {
      setAuthState("ok")
      return
    }
    if (!settings.isError) return
    if (settings.error instanceof SettingsRequestError && settings.error.status === 401) {
      clearToken()
      setAuthState("needs_token")
      return
    }
    // Network errors are handled by the offline dialog.
    setAuthState("ok")
  }, [settings.error, settings.isError, settings.isSuccess])

  // After a hot-reload rebuild, redirect to the home screen.
  useEffect(() => {
    const redirect = sessionStorage.getItem("legato:post-rebuild-redirect")
    if (redirect && window.location.pathname !== redirect) {
      sessionStorage.removeItem("legato:post-rebuild-redirect")
      window.location.replace(redirect)
    } else if (redirect) {
      sessionStorage.removeItem("legato:post-rebuild-redirect")
    }
  }, [])

  if (authState === "checking") {
    return null
  }

  if (authState === "needs_token") {
    return <TokenPrompt onAuthenticated={() => setAuthState("ok")} />
  }

  return (
    <BrowserRouter>
      <Routes>
        <Route element={<Layout />}>
          <Route path="/agents" element={<AgentsPage />} />
          <Route path="/agents/history" element={<SessionHistoryPage />} />
          <Route path="/board" element={<BoardPage />} />
          <Route path="/review" element={<ReviewQueuePage />} />
          <Route path="/review/brief/:loopId" element={<ReviewBriefPage />} />
          <Route path="/review/:tourId" element={<ReviewTourPage />} />
          <Route path="/shipping" element={<ShippingPage />} />
          <Route path="/plans" element={<PlanQueuePage />} />
          <Route path="/plans/:planId" element={<PlanPage />} />
          <Route path="/designs" element={<DesignsPage />} />
          <Route path="/designs/:designId" element={<DesignPage />} />
          <Route path="/workflows" element={<WorkflowsPage />} />
          <Route path="/workflows/runs/:runId" element={<WorkflowRunPage />} />
          <Route path="/workflows/new" element={<WorkflowEditPage mode="new" />} />
          <Route path="/workflows/evals/:evalName" element={<EvalPage />} />
          <Route path="/workflows/:name" element={<WorkflowPage />} />
          <Route path="/workflows/:name/edit" element={<WorkflowEditPage mode="edit" />} />
          <Route path="/mission" element={<MissionControlPage />} />
          <Route path="/mission/:taskId" element={<MissionItemPage />} />
          <Route path="/attention" element={<AttentionRoute />} />
          <Route path="/knowledge" element={<KnowledgePage />} />
          <Route path="/knowledge/room/*" element={<KnowledgeRoomPage />} />
          <Route path="/learning" element={<LearningsPage />} />
          <Route path="/learning/:learningId" element={<LearningDetailPage />} />
          <Route path="/reports" element={<ReportsPage />} />
          <Route path="/reports/usage" element={<UsagePage />} />
          <Route path="/remote" element={<RemotePage />} />
          <Route path="/macros" element={<MacrosPage />} />
          <Route path="/audit" element={<AuditPage />} />
          <Route path="/settings" element={<SettingsPage />} />
          <Route path="*" element={<Navigate to="/agents" replace />} />
        </Route>
      </Routes>
    </BrowserRouter>
  )
}
