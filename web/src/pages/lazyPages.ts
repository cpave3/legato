import { lazy } from "react"

// The pages opened on their own, each a chunk of its own, so the main
// bundle stays well under the service worker's 2 MiB precache limit (the
// web build fails past it). Layout's Suspense shows a loading state while
// one arrives. The Agents and Board pages, where Legato opens, stay in the
// main bundle.
export const SettingsPage = lazy(() => import("./Settings").then(m => ({ default: m.SettingsPage })))
export const ReviewQueuePage = lazy(() => import("./ReviewQueuePage").then(m => ({ default: m.ReviewQueuePage })))
export const ReviewTourPage = lazy(() => import("./ReviewTourPage").then(m => ({ default: m.ReviewTourPage })))
export const ReviewBriefPage = lazy(() => import("./ReviewBriefPage").then(m => ({ default: m.ReviewBriefPage })))
export const ShippingPage = lazy(() => import("./ShippingPage").then(m => ({ default: m.ShippingPage })))
export const PlanQueuePage = lazy(() => import("./PlanQueuePage").then(m => ({ default: m.PlanQueuePage })))
export const PlanPage = lazy(() => import("./PlanPage").then(m => ({ default: m.PlanPage })))
export const DesignPage = lazy(() => import("./DesignPage").then(m => ({ default: m.DesignPage })))
export const DesignsPage = lazy(() => import("./DesignsPage").then(m => ({ default: m.DesignsPage })))
export const WorkflowsPage = lazy(() => import("./WorkflowsPage").then(m => ({ default: m.WorkflowsPage })))
export const WorkflowRunPage = lazy(() => import("./WorkflowRunPage").then(m => ({ default: m.WorkflowRunPage })))
export const EvalPage = lazy(() => import("./EvalPage").then(m => ({ default: m.EvalPage })))
export const WorkflowPage = lazy(() => import("./WorkflowPage").then(m => ({ default: m.WorkflowPage })))
export const WorkflowEditPage = lazy(() => import("./WorkflowEditPage").then(m => ({ default: m.WorkflowEditPage })))
export const MissionItemPage = lazy(() => import("./MissionItemPage").then(m => ({ default: m.MissionItemPage })))
export const MissionControlPage = lazy(() => import("./MissionControlPage").then(m => ({ default: m.MissionControlPage })))
export const AttentionPage = lazy(() => import("./AttentionPage").then(m => ({ default: m.AttentionPage })))
export const KnowledgePage = lazy(() => import("./KnowledgePage").then(m => ({ default: m.KnowledgePage })))
export const KnowledgeRoomPage = lazy(() => import("./KnowledgeRoomPage").then(m => ({ default: m.KnowledgeRoomPage })))
export const LearningsPage = lazy(() => import("./LearningsPage").then(m => ({ default: m.LearningsPage })))
export const LearningDetailPage = lazy(() => import("./LearningDetailPage").then(m => ({ default: m.LearningDetailPage })))
export const ReportsPage = lazy(() => import("./ReportsPage").then(m => ({ default: m.ReportsPage })))
export const UsagePage = lazy(() => import("./UsagePage").then(m => ({ default: m.UsagePage })))
export const RemotePage = lazy(() => import("./RemotePage").then(m => ({ default: m.RemotePage })))
export const SessionHistoryPage = lazy(() => import("./SessionHistoryPage").then(m => ({ default: m.SessionHistoryPage })))
export const MacrosPage = lazy(() => import("./MacrosPage").then(m => ({ default: m.MacrosPage })))
export const AuditPage = lazy(() => import("./AuditPage").then(m => ({ default: m.AuditPage })))
