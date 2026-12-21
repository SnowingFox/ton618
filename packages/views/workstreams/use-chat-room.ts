import * as React from "react";
import {
  isWorkstream,
  useAuthMe,
  useWorkspaceMembers,
  useWorkstream,
  type Thread,
  type WorkstreamMember,
} from "@ton618/core";
import type { ChatRoom } from "./chat-presentation";

/** The chat room of a thread drawn as a chat, with whether the viewer may moderate its queue. */
export type WorkstreamChatRoom = ChatRoom & { canModerate: boolean };

/**
 * The chat room for a captain's conversation (TON-228, TON-314), or null for the transcript look:
 * - every captain (`thread.isCaptain`), whether a workstream or a personal captain, uses chat
 *   presentation;
 * - traditional non-captain / worktree / crew threads keep the inline trace transcript.
 */
export function useWorkstreamChatRoom(thread: Thread | undefined): WorkstreamChatRoom | null {
  const me = useAuthMe({ staleTime: 60_000 });
  const viewerId = me.data?.userId;
  const team = isWorkstream(thread);
  const chatLayout = Boolean(thread?.isCaptain);
  const ws = useWorkstream(team ? thread?.id : undefined, { enabled: team });
  // Personal captains load workspace members so owner + any shared editors resolve names/avatars.
  const ownerMembers = useWorkspaceMembers(chatLayout && !team ? thread?.workspaceId : undefined, {
    staleTime: 60_000,
  });

  return React.useMemo(() => {
    if (!thread || !chatLayout) return null;
    let members: WorkstreamMember[] = [];
    if (team) {
      members = ws.data?.members ?? [];
    } else {
      const participantIds = new Set<string>();
      if (thread.createdByUserId) participantIds.add(thread.createdByUserId);
      for (const editorId of thread.editorUserIds ?? []) {
        if (editorId) participantIds.add(editorId);
      }
      const matched = (ownerMembers.data ?? [])
        .filter((m) => participantIds.has(m.userId))
        .map((m) => ({
          userId: m.userId,
          name: m.name,
          avatarUrl: m.avatarUrl,
          owner: m.userId === thread.createdByUserId,
        }));
      members =
        matched.length > 0
          ? matched
          : viewerId
            ? [{ userId: viewerId, name: me.data?.name || "You", avatarUrl: me.data?.avatarUrl, owner: true }]
            : [];
    }
    return {
      members,
      viewerId,
      captain: { id: thread.id, name: thread.title || "Captain", avatar: thread.captainAvatar },
      defaultSenderUserId: !team ? thread.createdByUserId || viewerId : undefined,
      canModerate: Boolean(team && ws.data?.canManageMembers),
    };
  }, [thread, chatLayout, team, ws.data, ownerMembers.data, viewerId, me.data?.name, me.data?.avatarUrl]);
}
