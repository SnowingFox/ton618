import { useQuery, useQueryClient, type Query, type QueryClient } from "@tanstack/react-query";
import { Ton618ApiError } from "../api/client-transport";
import { useApi } from "../platform/context";
import type { TurnAttachment } from "../protocol/targets";
import type { ChatMessage, SharedDriveFile } from "../protocol/thread-chat";
import { useAuthMe } from "./github";
import { isSharedFrom, SHARED_REFS_ROOT } from "./shared-refs-keys";

/**
 * What a message hands over from another chat or a Drive (TON-428). The message holds only where it is; this reads it
 * from there with the viewer's rights now. Never written to disk, read again when a card comes back into view, and
 * dropped at once when somebody's access to a thread changes, or the server refuses its source's thread or Drive.
 */
export type SharedRef =
  | { kind: "quote"; threadId: string; messageRef: string }
  | { kind: "drive"; captainId: string; entryId: string; version: number };

export type SharedContent =
  | { kind: "quote"; threadCode?: string; isCaptain: boolean; message: ChatMessage }
  | { kind: "drive"; file: SharedDriveFile };

/** Reads an attachment's `ref`; null for anything else. */
export function parseSharedRef(att: Pick<TurnAttachment, "kind" | "ref">): SharedRef | null {
  const ref = att.ref ?? "";
  if (att.kind === "quote") {
    const m = /^([\w-]+):([\w-]+(?:\/[\w.-]+)?)$/.exec(ref);
    return m ? { kind: "quote", threadId: m[1]!, messageRef: m[2]! } : null;
  }
  if (att.kind === "drive") {
    const m = /^([\w-]+):([\w-]+):(\d+)$/.exec(ref);
    return m ? { kind: "drive", captainId: m[1]!, entryId: m[2]!, version: Number(m[3]) } : null;
  }
  return null;
}

/** The server says that this viewer may not read it, or that it is gone. It never says which. */
export function isClosedToMe(error: unknown): boolean {
  return error instanceof Ton618ApiError && (error.status === 404 || error.status === 403);
}

const sourceOf = (ref: SharedRef) => (ref.kind === "quote" ? ref.threadId : ref.captainId);
const itemOf = (ref: SharedRef) => (ref.kind === "quote" ? ref.messageRef : `${ref.entryId}:${ref.version}`);

const generations = new WeakMap<QueryClient, { n: number }>();
function generation(client: QueryClient): { n: number } {
  let g = generations.get(client);
  if (!g) generations.set(client, (g = { n: 0 }));
  return g;
}

export function useSharedContent(ref: SharedRef) {
  const api = useApi();
  const client = useQueryClient();
  const me = useAuthMe({ staleTime: 60_000 });
  const viewer = me.data?.userId ?? me.data?.kind ?? "";
  return useQuery({
    queryKey: [...SHARED_REFS_ROOT, viewer, sourceOf(ref), ref.kind, itemOf(ref)] as const,
    queryFn: async ({ signal }): Promise<SharedContent> => {
      const before = generation(client).n;
      let content: SharedContent;
      if (ref.kind === "drive") {
        const file = await api.getSharedDriveFile(ref.captainId, ref.entryId, ref.version, signal);
        content = { kind: "drive", file };
      } else {
        const chat = await api.getThreadChat(ref.threadId, { ref: ref.messageRef, preview: true }, signal);
        const message = chat.messages[0];
        if (!message) throw new Error("The message is gone.");
        content = { kind: "quote", threadCode: chat.threadCode, isCaptain: Boolean(chat.isCaptain), message };
      }
      // An answer from before a change of access is not shown.
      if (generation(client).n !== before) throw new Error("Access changed while reading.");
      return content;
    },
    enabled: Boolean(viewer),
    staleTime: 0,
    gcTime: 0,
    retry: (failures, error) => !isClosedToMe(error) && failures < 2,
  });
}

/** Drops what was read from `threadId` (everything without one). Cards on screen read again. */
export function resetSharedRefs(client: QueryClient, threadId?: string): void {
  generation(client).n += 1;
  const filters = { queryKey: SHARED_REFS_ROOT, predicate: (q: Query) => !threadId || isSharedFrom(q, threadId) };
  void client.cancelQueries(filters);
  void client.resetQueries(filters);
}
