import { useInfiniteQuery } from "@tanstack/react-query"
import { queryKeys } from "../../lib/query"
import { fetchSessions, type SessionFilters } from "../../lib/sessionHistory"

// useSessionList reads the history a page at a time, each page from the
// cursor the last one ended at.
export function useSessionList(baseUrl: string, filters: SessionFilters) {
  const list = useInfiniteQuery({
    queryKey: queryKeys.sessions(baseUrl, filters),
    queryFn: ({ pageParam }) => fetchSessions(baseUrl, { ...filters, cursor: pageParam || undefined }),
    initialPageParam: "",
    getNextPageParam: (page) => page.next_cursor || undefined,
  })
  return {
    entries: list.data?.pages.flatMap((page) => page.sessions) ?? [],
    pending: list.isPending,
    loaded: list.isSuccess,
    error: list.isError ? list.error.message : "",
    hasMore: list.hasNextPage,
    loadingMore: list.isFetchingNextPage,
    showMore: () => void list.fetchNextPage(),
  }
}
