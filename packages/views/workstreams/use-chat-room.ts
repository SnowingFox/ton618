import * as React from "react";
import {
  useAuthMe,
  useWorkspaceMembers,
  useWorkstream,
  type WorkstreamCard,
  type WorkstreamMember,
} from "@ton618/core";
import type { ThreadLayoutShape } from "../thread/thread-layout-shape";
import { threadRoutePath } from "../navigation/thread-route";
import type { ChatRoom } from "./chat-presentation";

/** The chat room of a thread drawn as a chat, with whether the viewer may moderate its queue. */
export type WorkstreamChatRoom = ChatRoom & { canModerate: boolean };

/**
 * The chat room for a captain's conversation (TON-228, TON-314), or null for the transcript look:
 * - every captain, whether a workstream or a personal captain, uses chat presentation;
 * - traditional non-captain / worktree / crew threads keep the inline trace transcript.
 *
 * The layout is decided by `shape` from the first frame (TON-345): the route or a cached record
 * says "captain" before the thread detail and the member list arrive. Members filling in later
 * never change the layout; until they do, people other than the viewer draw as same-size
 * placeholders (`membersPending`).
 */
export function useWorkstreamChatRoom(shape: ThreadLayoutShape): WorkstreamChatRoom | null {
  const me = useAuthMe({ staleTime: 60_000 });
  const viewerId = me.data?.userId;
  const { threadId, chat, workstream: team, confirmed, known } = shape;
  // The member list is a workstream-only request: wait for this session to confirm the kind.
  const teamChat = chat && team && confirmed;
  const ws = useWorkstream(teamChat ? threadId : undefined, { enabled: teamChat });
  // Personal captains load workspace members so owner + any shared editors resolve names/avatars.
  const ownerMembers = useWorkspaceMembers(chat && !team ? known?.workspaceId : undefined, {
    staleTime: 60_000,
  });
  // A workstream card from the lists already carries its members.
  const cardMembers = (known as Partial<WorkstreamCard> | undefined)?.members;

  return React.useMemo(() => {
    if (!threadId || !chat) return null;
    let members: WorkstreamMember[] = [];
    let membersPending = false;
    if (team) {
      members = ws.data?.members ?? (Array.isArray(cardMembers) ? cardMembers : []);
      membersPending = !ws.data && !Array.isArray(cardMembers);
    } else {
      const participantIds = new Set<string>();
      if (known?.createdByUserId) participantIds.add(known.createdByUserId);
      for (const editorId of known?.editorUserIds ?? []) {
        if (editorId) participantIds.add(editorId);
      }
      const matched = (ownerMembers.data ?? [])
        .filter((m) => participantIds.has(m.userId))
        .map((m) => ({
          userId: m.userId,
          name: m.name,
          avatarUrl: m.avatarUrl,
          owner: m.userId === known?.createdByUserId,
        }));
      members =
        matched.length > 0
          ? matched
          : viewerId
            ? [{ userId: viewerId, name: me.data?.name || "You", avatarUrl: me.data?.avatarUrl, owner: true }]
            : [];
      membersPending = !ownerMembers.data;
    }
    return {
      members,
      membersPending,
      viewerId,
      captain: { id: threadId, name: known?.title || "Captain", avatar: known?.captainAvatar },
      threadPath: threadRoutePath(known ?? { id: threadId, isCaptain: true, captainKind: team ? "workstream" : undefined }),
      defaultSenderUserId: !team ? known?.createdByUserId || viewerId : undefined,
      canModerate: Boolean(team && ws.data?.canManageMembers),
    };
  }, [threadId, chat, team, known, cardMembers, ws.data, ownerMembers.data, viewerId, me.data?.name, me.data?.avatarUrl]);
}
