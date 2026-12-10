import { useQuery } from "@tanstack/react-query"
import { ArrowRight, BookOpen } from "lucide-react"
import { useState } from "react"
import { Link } from "react-router-dom"
import { updatedText } from "../components/document/documentWords"
import { FilterBar, SearchField } from "../components/shell/FilterBar"
import { ListRow, ListRows, ListSection } from "../components/shell/ListParts"
import { ListPage } from "../components/shell/PageFrame"
import { PageHeader } from "../components/shell/PageHeader"
import { Chip } from "../components/ui/Chip"
import { EmptyState } from "../components/ui/EmptyState"
import { InlineNotice } from "../components/ui/InlineNotice"
import { LoadingState } from "../components/ui/LoadingState"
import { useDebounced } from "../hooks/useDebounced"
import { useServer } from "../hooks/useServer"
import { fetchKnowledgePages, fetchKnowledgeRooms, roomPagePath, type KnowledgePageHit, type KnowledgeRoomSummary } from "../lib/knowledgeRooms"
import { queryKeys } from "../lib/query"
import { ago } from "../lib/workflowView"

// folderOf is a page path's folder, "" at the top of the vault.
function folderOf(path: string): string {
  const cut = path.lastIndexOf("/")
  return cut < 0 ? "" : path.slice(0, cut)
}

// KnowledgePage is the Knowledge page (LEG-1048): the rooms open now, then
// the pages of the knowledge base, the newest first, or those a search
// finds. Opening a page opens it in a room.
export function KnowledgePage() {
  const { baseUrl } = useServer()
  const [search, setSearch] = useState("")
  const query = useDebounced(search.trim(), 250)
  const rooms = useQuery<KnowledgeRoomSummary[], Error>({
    queryKey: queryKeys.knowledgeRooms(baseUrl),
    queryFn: () => fetchKnowledgeRooms(baseUrl),
    refetchInterval: 10_000,
  })
  const pages = useQuery<KnowledgePageHit[], Error>({
    queryKey: queryKeys.knowledgePages(baseUrl, query),
    queryFn: () => fetchKnowledgePages(baseUrl, query),
  })
  const refresh = () => { void rooms.refetch(); void pages.refetch() }
  const error = pages.error ?? rooms.error
  const off = error?.message.startsWith("knowledge_off")
  return <ListPage header={<PageHeader title="Knowledge" updatedAt={pages.dataUpdatedAt || undefined} onRefresh={refresh} refreshing={pages.isFetching && !!pages.data} />}>
    {off && <EmptyState icon={BookOpen} title="No knowledge base" fact="Set a vault in Settings › Knowledge to edit its pages here."
      action={<Link to="/settings#knowledge" className="text-sm text-lw-link underline">Open Settings › Knowledge</Link>} />}
    {error && !off && <InlineNotice variant="error" className="mb-4">Could not load the knowledge base: {error.message}</InlineNotice>}
    {!off && <div className="flex flex-col gap-8">
      <FilterBar label="Find a page">
        <SearchField label="Search" name="knowledge" placeholder="Words in a title, tag or page" value={search} onChange={setSearch} />
      </FilterBar>
      {(rooms.data?.length ?? 0) > 0 && <ListSection title="Open rooms" count={rooms.data!.length}>
        <ListRows label="Open rooms">{rooms.data!.map(room => <RoomRow key={room.id} room={room} />)}</ListRows>
      </ListSection>}
      {pages.isPending
        ? <LoadingState label="Loading pages…" />
        : <ListSection title={query ? "Pages found" : "Newest pages"} count={pages.data?.length}
          empty={query ? "No page matches." : "The knowledge base has no pages yet."}>
          {pages.data && pages.data.length > 0 ? <ListRows label="Pages">{pages.data.map(page => <PageRow key={page.path} page={page} />)}</ListRows> : null}
        </ListSection>}
    </div>}
  </ListPage>
}

function RoomRow({ room }: { room: KnowledgeRoomSummary }) {
  const seen = room.seen_at ? ago(room.seen_at) : ""
  return <ListRow to={roomPagePath(room.path)} title={room.title}
    meta={<>
      <span className="font-lw-mono">{room.path}</span>
      {room.save_error ? <Chip tone="error">Not saved</Chip> : room.saved ? <Chip tone="done">Saved</Chip> : <Chip tone="notice">Saving</Chip>}
      {seen && <span>{seen === "now" ? "Open now" : `Last open ${seen} ago`}</span>}
    </>}
    trailing={<ArrowRight size={16} aria-hidden="true" />} />
}

function PageRow({ page }: { page: KnowledgePageHit }) {
  const updated = updatedText(page.updated)
  const folder = folderOf(page.path)
  return <ListRow to={roomPagePath(page.path)} title={page.title} summary={page.snippet ? page.snippet.replaceAll("**", "") : undefined}
    meta={<>
      {folder && <span className="font-lw-mono">{folder}</span>}
      {page.tags.slice(0, 4).map(tag => <Chip key={tag}>#{tag}</Chip>)}
      {page.conflicted && <Chip tone="needs">Conflicted copy</Chip>}
      {updated && <span>{updated}</span>}
    </>}
    trailing={<ArrowRight size={16} aria-hidden="true" />} />
}
