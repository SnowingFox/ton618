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
 * The chat room for a captain's conversation (TON-228), or null for the transcript look:
 * - a workstream: its members (from GET /api/workstreams/{id}) and the captain;
 * - a personal captain with `botConfig.chatLayout = "chat"`: its owner and the captain.
 * Everything else (threads, crew, personal captains on the default layout) keeps the transcript.
 */
export function useWorkstreamChatRoom(thread: Thread | undefined): WorkstreamChatRoom | null {
  const me = useAuthMe({ staleTime: 60_000 });
  const viewerId = me.data?.userId;
  const team = isWorkstream(thread);
  const chatLayout = Boolean(thread?.isCaptain && (team || thread?.botConfig?.chatLayout === "chat"));
  const ws = useWorkstream(team ? thread?.id : undefined, { enabled: team });
  // A personal captain in chat layout: its owner is the only person in the room.
  const ownerMembers = useWorkspaceMembers(chatLayout && !team ? thread?.workspaceId : undefined, {
    staleTime: 60_000,
  });

  return React.useMemo(() => {
    if (!thread || !chatLayout) return null;
    let members: WorkstreamMember[] = [];
    if (team) {
      members = ws.data?.members ?? [];
    } else {
      const owner = ownerMembers.data?.find((m) => m.userId === thread.createdByUserId);
      members = owner
        ? [{ userId: owner.userId, name: owner.name, avatarUrl: owner.avatarUrl, owner: true }]
        : viewerId
          ? [{ userId: viewerId, name: me.data?.name || "You", avatarUrl: me.data?.avatarUrl, owner: true }]
          : [];
    }
    return {
      members,
      viewerId,
      captain: { id: thread.id, name: thread.title || "Captain", avatar: thread.captainAvatar },
      canModerate: Boolean(team && ws.data?.canManageMembers),
    };
  }, [thread, chatLayout, team, ws.data, ownerMembers.data, viewerId, me.data?.name, me.data?.avatarUrl]);
}
