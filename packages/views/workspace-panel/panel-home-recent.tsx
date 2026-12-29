import * as React from "react";
import { FileDiff, HardDrive } from "lucide-react";
import { useThreads, type Thread } from "@ton618/core";
import { Pressable, Skeleton } from "@ton618/ui";
import { formatRelativeTime } from "../common/format";
import { useOpenThread } from "../entities/open-thread-beside";
import { ThreadGlyph } from "../entities/thread-glyph";
import { TreeItemIcon } from "../files/tree-item-icon";
import { parentOf } from "../files/tree-rows-model";
import { SIDEBAR_ALL_THREADS_PARAMS } from "../shell/sidebar-params";
import { DOCUMENT_PLACE, documentName, parseDocumentTabId, type DocumentKind, type DocumentTabId } from "./document-tab-ids";
import { PanelHomeSection } from "./panel-home-section";

const FILES = 4;
const THREADS = 4;

const ROW = "flex h-8 w-full min-w-0 items-center gap-2 rounded-md px-2 text-left text-[12.5px] font-normal text-foreground transition-colors duration-100 hover:bg-secondary focus-visible:outline-ring-inset";
const END = "shrink-0 text-[11.5px] text-muted-foreground-3 tabular-nums";

/** The threads touched last, without the one of the page and what it holds as crew. */
export function recentThreads(threads: readonly Thread[], pageThreadId: string): Thread[] {
  return threads
    .filter((t) => t.id !== pageThreadId && !t.archived && !t.isCaptain)
    .sort((a, b) => (b.lastActivityAt ?? b.updatedAt).localeCompare(a.lastActivityAt ?? a.updatedAt))
    .slice(0, THREADS);
}

/** What was opened lately in this panel, and the threads that moved last. */
export function PanelHomeRecent({ threadId, documents, onOpenDocument }: {
  threadId: string;
  documents: readonly DocumentTabId[];
  onOpenDocument: (kind: DocumentKind, path: string) => void;
}): React.JSX.Element | null {
  const list = useThreads(SIDEBAR_ALL_THREADS_PARAMS, { staleTime: 30_000 });
  const openThread = useOpenThread();
  const files = documents.slice(0, FILES).flatMap((tab) => parseDocumentTabId(tab) ?? []);
  const threads = recentThreads(list.data ?? [], threadId);
  if (files.length === 0 && threads.length === 0 && !list.isLoading) return null;
  return (
    <PanelHomeSection data-slot="panel-home-recent" label="Recent" empty={false}>
      {files.map(({ kind, path }) => (
        <Pressable key={`${kind}:${path}`} data-pane-row="" title={path} onClick={() => onOpenDocument(kind, path)} className={ROW}>
          <span className="grid size-4 shrink-0 place-items-center">
            {kind === "diff" ? <FileDiff aria-hidden="true" strokeWidth={1.6} className="size-[15px] text-muted-foreground-2" /> : <TreeItemIcon name={documentName(path)} className="size-[15px]" />}
          </span>
          <span className="min-w-0 shrink-0 max-w-[65%] truncate">{documentName(path)}</span>
          <span className="min-w-0 flex-1 truncate text-[11.5px] text-muted-foreground-3">{parentOf(path)}</span>
          {kind !== "file" && <span className={END}>{kind === "drive" ? <HardDrive role="img" aria-label="Drive" strokeWidth={1.6} className="size-3" /> : DOCUMENT_PLACE[kind]}</span>}
        </Pressable>
      ))}
      {threads.map((thread) => (
        <Pressable key={thread.id} data-pane-row="" title={thread.title} onClick={() => openThread(thread)} className={ROW}>
          <span className="grid size-4 shrink-0 place-items-center"><ThreadGlyph threadId={thread.id} status={thread.status} /></span>
          <span className="min-w-0 flex-1 truncate">{thread.title || "Untitled thread"}</span>
          <span className={END}>{formatRelativeTime(thread.lastActivityAt ?? thread.updatedAt)}</span>
        </Pressable>
      ))}
      {threads.length === 0 && list.isLoading && [0, 1, 2].map((i) => (
        <div key={i} aria-hidden="true" className="flex h-8 items-center gap-2 px-2"><Skeleton className="size-4 rounded-[4px]" /><Skeleton className="h-3 w-40 rounded-[4px]" /></div>
      ))}
    </PanelHomeSection>
  );
}
