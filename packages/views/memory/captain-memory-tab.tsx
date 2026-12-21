import * as React from "react";
import { Archive, BookMarked, Plus, Search, X } from "lucide-react";
import {
  useCaptainMemoryPages,
  useCreateCaptainMemory,
  useDeleteCaptainMemory,
  useUpdateCaptainMemory,
  type CaptainMemory,
} from "@ton618/core";
import { Button, Input, Skeleton, cn, toast } from "@ton618/ui";
import { PanelScrollArea } from "../workspace-panel/panel-scroll-area";
import { MemoryEntryForm, type MemoryFormValues } from "./memory-entry-form";
import { MemoryEntryRow } from "./memory-entry-row";
import { filterMemories, groupMemoriesByKind } from "./memory-model";

export interface CaptainMemoryTabProps {
  captainId: string;
  /** Thread-level edit capability (further intersected with server `canEdit`). */
  canEdit?: boolean;
  className?: string;
}

function MemoryTabSkeleton(): React.JSX.Element {
  return (
    <div data-slot="captain-memory-skeleton" aria-hidden="true" className="flex flex-col gap-3 p-3">
      <div className="flex items-center gap-2">
        <Skeleton className="h-7 flex-1 rounded-[4px]" />
        <Skeleton className="h-7 w-16 rounded-[4px]" />
      </div>
      <div className="flex flex-col gap-1.5">
        <Skeleton className="h-3.5 w-20 rounded-[3px]" />
        <div className="flex flex-col gap-2 rounded-lg border-[0.5px] border-border-1 bg-card/55 p-2.5">
          <Skeleton className="h-4 w-5/6 rounded-[3px]" />
          <Skeleton className="h-3 w-28 rounded-[3px]" />
          <Skeleton className="h-4 w-4/5 rounded-[3px]" />
          <Skeleton className="h-3 w-24 rounded-[3px]" />
        </div>
      </div>
    </div>
  );
}

/**
 * Right-pane Memory tab for personal Captains and Workstreams:
 * grouped by kind (Decisions / Conventions / Preferences / Learnings / Facts),
 * server-backed search + offset pagination ("Load more"), inline add/edit, pin, archive,
 * and read-only enforcement for viewers.
 */
export function CaptainMemoryTab({
  captainId,
  canEdit: propCanEdit = true,
  className,
}: CaptainMemoryTabProps): React.JSX.Element {
  const [search, setSearch] = React.useState("");
  const [debouncedQuery, setDebouncedQuery] = React.useState("");
  const [showArchived, setShowArchived] = React.useState(false);
  const [adding, setAdding] = React.useState(false);
  const [addError, setAddError] = React.useState<string | null>(null);

  React.useEffect(() => {
    const id = setTimeout(() => setDebouncedQuery(search.trim()), 200);
    return () => clearTimeout(id);
  }, [search]);

  const query = useCaptainMemoryPages(captainId, {
    q: debouncedQuery || undefined,
    includeArchived: showArchived,
    limit: 100,
  });
  const createMut = useCreateCaptainMemory();
  const updateMut = useUpdateCaptainMemory();
  const deleteMut = useDeleteCaptainMemory();

  const pages = query.data?.pages;
  const firstPage = pages?.[0];
  const latestPage = pages?.[pages.length - 1];
  const canEdit = Boolean(propCanEdit && (firstPage?.canEdit ?? false));

  const allLoadedEntries = React.useMemo(() => {
    if (!pages) return [];
    const seen = new Set<string>();
    const out: CaptainMemory[] = [];
    for (const page of pages) {
      for (const entry of page.entries) {
        if (seen.has(entry.id)) continue;
        seen.add(entry.id);
        out.push(entry);
      }
    }
    return out;
  }, [pages]);

  const groups = React.useMemo(() => {
    const filtered =
      search.trim() !== debouncedQuery
        ? filterMemories(allLoadedEntries, search)
        : allLoadedEntries;
    return groupMemoriesByKind(filtered);
  }, [allLoadedEntries, search, debouncedQuery]);

  const busy = createMut.isPending || updateMut.isPending || deleteMut.isPending;

  const handleAdd = async (values: MemoryFormValues) => {
    setAddError(null);
    try {
      await createMut.mutateAsync({
        captainId,
        kind: values.kind,
        text: values.text,
        detail: values.detail || undefined,
        pinned: values.pinned,
      });
      setAdding(false);
    } catch (err) {
      setAddError(err instanceof Error ? err.message : "Failed to save memory.");
    }
  };

  const handleUpdate = async (
    entryId: string,
    patch: Partial<MemoryFormValues & { archived: boolean }>,
  ) => {
    try {
      await updateMut.mutateAsync({
        captainId,
        entryId,
        kind: patch.kind,
        text: patch.text,
        detail: patch.detail,
        pinned: patch.pinned,
        archived: patch.archived,
      });
    } catch (err) {
      const msg = err instanceof Error ? err.message : "Failed to update memory.";
      toast.error(msg);
      throw err;
    }
  };

  const handleDelete = async (entryId: string) => {
    try {
      await deleteMut.mutateAsync({ captainId, entryId });
    } catch (err) {
      const msg = err instanceof Error ? err.message : "Failed to delete memory.";
      toast.error(msg);
      throw err;
    }
  };

  if (query.isLoading && !pages) {
    return <MemoryTabSkeleton />;
  }

  if (query.error && !pages) {
    return (
      <div className="flex flex-1 flex-col items-center justify-center gap-2 p-6 text-center">
        <p className="text-caption text-muted-foreground-2">Could not load memory.</p>
        <Button variant="outline" size="xs" onClick={() => void query.refetch()}>
          Retry
        </Button>
      </div>
    );
  }

  const counts = latestPage?.counts ?? firstPage?.counts;
  const activeCount = counts?.active ?? 0;
  const archivedCount = counts?.archived ?? 0;
  const expectedVisibleTotal = showArchived
    ? (counts?.total ?? allLoadedEntries.length)
    : activeCount;

  return (
    <div
      data-slot="captain-memory-tab"
      className={cn("flex min-h-0 flex-1 flex-col", className)}
    >
      {/* Toolbar: search + archived toggle + add */}
      <div className="flex shrink-0 flex-wrap items-center gap-1.5 border-b-[0.5px] border-border-1 px-3 py-2">
        <div className="relative min-w-[140px] flex-1">
          <Search
            className="pointer-events-none absolute top-1/2 left-2 size-3.5 -translate-y-1/2 text-muted-foreground-3"
            aria-hidden="true"
          />
          <Input
            value={search}
            onChange={(e) => setSearch(e.target.value)}
            placeholder="Search memory..."
            aria-label="Search memory"
            className="h-7 pr-6 pl-7 text-caption"
          />
          {search && (
            <Button
              variant="ghost"
              size="icon-xs"
              aria-label="Clear search"
              onClick={() => setSearch("")}
              className="absolute top-1/2 right-0.5 size-6 -translate-y-1/2"
            >
              <X className="size-3" aria-hidden="true" />
            </Button>
          )}
        </div>

        {(archivedCount > 0 || showArchived) && (
          <Button
            variant={showArchived ? "soft" : "ghost"}
            size="xs"
            aria-pressed={showArchived}
            onClick={() => setShowArchived((v) => !v)}
            className="h-7 gap-1 text-caption tabular-nums"
          >
            <Archive className="size-3" aria-hidden="true" />
            <span>Archived</span>
            {archivedCount > 0 && (
              <span className="text-muted-foreground-2">{archivedCount}</span>
            )}
          </Button>
        )}

        {canEdit && (
          <Button
            variant="outline"
            size="xs"
            onClick={() => {
              setAddError(null);
              setAdding((v) => !v);
            }}
            className="h-7 gap-1"
          >
            <Plus className="size-3" aria-hidden="true" />
            <span>Add</span>
          </Button>
        )}
      </div>

      {/* Body */}
      <PanelScrollArea contentClassName="px-3 py-3">
        <div className="flex flex-col gap-3">
          {adding && canEdit && (
            <MemoryEntryForm
              submitLabel="Add memory"
              busy={createMut.isPending}
              error={addError}
              onCancel={() => {
                setAddError(null);
                setAdding(false);
              }}
              onSubmit={handleAdd}
            />
          )}

          {groups.length > 0 ? (
            <>
              {groups.map((group) => (
                <section
                  key={group.kind}
                  data-memory-kind={group.kind}
                  className="flex flex-col gap-1.5"
                >
                  <div className="flex items-center gap-1.5 px-0.5">
                    <h3 className="text-micro font-medium text-muted-foreground-2">
                      {group.label}
                    </h3>
                    <span className="text-micro text-muted-foreground-3 tabular-nums">
                      {group.entries.length}
                    </span>
                  </div>
                  <div className="flex flex-col divide-y-[0.5px] divide-border-1/70 overflow-hidden rounded-lg border-[0.5px] border-border-1 bg-card/60">
                    {group.entries.map((entry) => (
                      <MemoryEntryRow
                        key={entry.id}
                        entry={entry}
                        canEdit={canEdit}
                        busy={busy}
                        onUpdate={handleUpdate}
                        onDelete={handleDelete}
                      />
                    ))}
                  </div>
                </section>
              ))}

              {query.hasNextPage && (
                <div className="flex items-center justify-between gap-2 rounded-lg border-[0.5px] border-border-1 bg-card/40 px-2.5 py-1.5">
                  <span className="text-micro text-muted-foreground-3 tabular-nums">
                    Showing {allLoadedEntries.length}
                    {!debouncedQuery && expectedVisibleTotal > allLoadedEntries.length
                      ? ` of ${expectedVisibleTotal}`
                      : ""}
                  </span>
                  <Button
                    variant="ghost"
                    size="xs"
                    disabled={query.isFetchingNextPage}
                    onClick={() => void query.fetchNextPage()}
                  >
                    {query.isFetchingNextPage ? "Loading..." : "Load more"}
                  </Button>
                </div>
              )}
            </>
          ) : (
            <div className="flex flex-col items-center justify-center gap-2 rounded-lg border-[0.5px] border-border-1 bg-card/40 px-4 py-8 text-center">
              <BookMarked className="size-4 text-muted-foreground-3" aria-hidden="true" />
              {search.trim() ? (
                <>
                  <p className="text-caption text-muted-foreground-1">
                    No memory entries match &ldquo;{search.trim()}&rdquo;.
                  </p>
                  <Button variant="ghost" size="xs" onClick={() => setSearch("")}>
                    Clear search
                  </Button>
                </>
              ) : (
                <>
                  <p className="text-caption text-muted-foreground-1">
                    {activeCount === 0 && archivedCount > 0 && !showArchived
                      ? "All memories are archived."
                      : "No saved memories yet."}
                  </p>
                  <p className="max-w-[260px] text-micro text-muted-foreground-3">
                    Decisions, conventions, preferences, and learnings saved here load automatically
                    in every turn.
                  </p>
                  {canEdit && !adding && (
                    <Button
                      variant="outline"
                      size="xs"
                      onClick={() => setAdding(true)}
                      className="mt-1 gap-1"
                    >
                      <Plus className="size-3" aria-hidden="true" />
                      <span>Add first memory</span>
                    </Button>
                  )}
                </>
              )}
            </div>
          )}
        </div>
      </PanelScrollArea>
    </div>
  );
}
