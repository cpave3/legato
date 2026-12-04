import { useCallback } from "react"
import { useQuery, type UseQueryResult } from "@tanstack/react-query"
import { useServer } from "./useServer"
import {
  fetchReviewBriefDiff,
  fetchReviewBriefEntry,
  fetchReviewQueue,
  fetchReviewTour,
  type ReviewBriefEntry,
  type ReviewBriefLayerDiff,
  type ReviewQueueItem,
  type ReviewTourView,
} from "../lib/review"
import { queryKeys } from "../lib/query"

interface AsyncReviewState<T> {
  data: T | null
  loading: boolean
  error: string | null
  refresh: () => Promise<void>
}

// useQueryState keeps one refresh per query observer (refetch is bound
// once), so effects that depend on it do not run on every render (LEG-797).
function useQueryState<T>(query: UseQueryResult<T, Error>): AsyncReviewState<T> {
  const { refetch } = query
  const refresh = useCallback(async () => { await refetch() }, [refetch])
  return {
    data: query.data ?? null,
    loading: query.isPending,
    error: query.error?.message ?? null,
    refresh,
  }
}

export function useReviewQueue(includeCapturing = false): AsyncReviewState<ReviewQueueItem[]> {
  const { baseUrl } = useServer()
  return useQueryState(useQuery<ReviewQueueItem[], Error>({
    queryKey: queryKeys.reviewQueue(baseUrl, includeCapturing),
    queryFn: () => fetchReviewQueue(baseUrl, includeCapturing),
  }))
}

export function useReviewTour(tourId: string): AsyncReviewState<ReviewTourView> {
  const { baseUrl } = useServer()
  return useQueryState(useQuery<ReviewTourView, Error>({
    queryKey: queryKeys.reviewTour(baseUrl, tourId),
    queryFn: () => fetchReviewTour(baseUrl, tourId),
    enabled: Boolean(tourId),
  }))
}

// useReviewBriefEntry reads a review loop's brief entry.
export function useReviewBriefEntry(loopId: string): AsyncReviewState<ReviewBriefEntry> {
  const { baseUrl } = useServer()
  return useQueryState(useQuery<ReviewBriefEntry, Error>({
    queryKey: queryKeys.reviewBrief(baseUrl, loopId),
    queryFn: () => fetchReviewBriefEntry(baseUrl, loopId),
    enabled: Boolean(loopId),
  }))
}

// useReviewBriefDiff reads what the loop's pull requests change at the
// heads of the brief shown (briefId), once enabled (the Remaining changes
// tab). A later revision is another query, so it never shows the old one's.
export function useReviewBriefDiff(loopId: string, briefId: string, enabled: boolean): AsyncReviewState<ReviewBriefLayerDiff[]> {
  const { baseUrl } = useServer()
  return useQueryState(useQuery<ReviewBriefLayerDiff[], Error>({
    queryKey: queryKeys.reviewBriefDiff(baseUrl, loopId, briefId),
    queryFn: () => fetchReviewBriefDiff(baseUrl, loopId),
    enabled: Boolean(loopId) && Boolean(briefId) && enabled,
    retry: false,
  }))
}
